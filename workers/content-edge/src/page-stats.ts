// Cumulative page view statistics API & edge AI/MCP read counters backed by Cloudflare D1.
//
// Read routes (mounted under Fluxgate-routed prefixes):
//   GET /docs/_api/page-stats?path=<pathname>
//   GET /blogs/_api/page-stats?path=<pathname>
//   GET /ebooks/_api/page-stats?path=<pathname>
//
// CN and EN pages are strictly independent by canonical URL path
// (e.g. /blogs/foo/ vs /blogs/en/foo/).

import { LEGACY_DOC_REDIRECTS, resolveLegacyDocRedirect } from "./redirects.ts";

export interface PageStatsD1Statement {
  bind(...values: unknown[]): PageStatsD1Statement;
  first<T = Record<string, unknown>>(colName?: string): Promise<T | null>;
  run(): Promise<unknown>;
}

export interface PageStatsD1Database {
  prepare(query: string): PageStatsD1Statement;
  batch?(statements: PageStatsD1Statement[]): Promise<unknown[]>;
}

export interface PageStatsEnv {
  CONTENT_STATS_DB?: PageStatsD1Database;
  CANONICAL_ORIGIN?: string;
}

export interface WaitUntilContext {
  waitUntil(promise: Promise<unknown>): void;
}

export interface PageStatsDeps {
  cache?: Cache | null;
  now?: () => Date;
}

export type EdgeAiReadSource = "edge_ai_md" | "edge_mcp";

interface PageStatsTotalsRow {
  human_total?: number | string | null;
  bot_total?: number | string | null;
  ai_bot_total?: number | string | null;
  crawler_total?: number | string | null;
  since_date?: string | null;
  updated_at?: string | null;
}

export interface PageStatsResponse {
  available: true;
  path: string;
  human: number;
  aiAndCrawlers: number;
  total: number;
  breakdown: {
    aiBot: number;
    crawler: number;
  };
  since: string;
  updatedAt: string;
}

const CONTENT_PREFIX_RE = /^\/(?:docs|blogs|ebooks)(?:\/|$)/;
const INTERNAL_API_RE = /^\/(?:docs|blogs|ebooks)\/_api(?:\/|$)/;
const STATIC_ASSET_RE =
  /\.(?:css|m?js|json|xml|rss|txt|md|svg|avif|gif|png|jpe?g|webp|ico|woff2?|ttf|otf|map|wasm|bcmap|pdf|mp[34]|webm|ogg)$/i;

const CANONICAL_HOME_REDIRECTS: Record<string, string> = {
  "/docs": "/docs/",
  "/blogs": "/blogs/",
  "/ebooks": "/ebooks/",
  "/docs/zh": "/docs/",
  "/docs/zh/": "/docs/",
  "/blogs/zh": "/blogs/",
  "/blogs/zh/": "/blogs/",
  "/ebooks/zh": "/ebooks/",
  "/ebooks/zh/": "/ebooks/",
};

const HIT_CACHE_CONTROL = "public, max-age=300, s-maxage=900, stale-while-revalidate=3600";
const EMPTY_CACHE_CONTROL = "public, max-age=60, s-maxage=120, stale-while-revalidate=300";
const MAX_REDIRECT_HOPS = 3;

const SELECT_TOTALS_SQL =
  "SELECT human_total, bot_total, ai_bot_total, crawler_total, since_date, updated_at FROM page_stats_totals WHERE path = ?";

const UPSERT_DAILY_SQL =
  "INSERT INTO page_stats_daily (path, day_utc, source, views, updated_at) VALUES (?, ?, ?, 1, ?) " +
  "ON CONFLICT(path, day_utc, source) DO UPDATE SET views = views + 1, updated_at = excluded.updated_at";

const UPSERT_TOTALS_AI_SQL =
  "INSERT INTO page_stats_totals (path, human_total, bot_total, ai_bot_total, crawler_total, breakdown_json, since_date, updated_at) " +
  "VALUES (?, 0, 1, 1, 0, '{}', ?, ?) " +
  "ON CONFLICT(path) DO UPDATE SET " +
  "bot_total = bot_total + 1, " +
  "ai_bot_total = ai_bot_total + 1, " +
  "since_date = CASE WHEN since_date = '' OR since_date > excluded.since_date THEN excluded.since_date ELSE since_date END, " +
  "updated_at = excluded.updated_at";

export function pageStatsCorsHeaders(extra: Record<string, string> = {}): Headers {
  return new Headers({
    "Access-Control-Allow-Origin": "*",
    "Access-Control-Allow-Methods": "GET, HEAD, OPTIONS",
    "Access-Control-Allow-Headers": "Content-Type, Accept",
    ...extra,
  });
}

function jsonResponse(payload: unknown, status: number, extraHeaders: Record<string, string> = {}): Response {
  const headers = pageStatsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "X-Content-Edge": "cf-worker-page-stats",
    ...extraHeaders,
  });
  return new Response(JSON.stringify(payload), { status, headers });
}

function unavailableResponse(): Response {
  return jsonResponse({ available: false }, 200, {
    "Cache-Control": "no-store",
  });
}

function toNonNegInt(value: unknown): number {
  const num = typeof value === "number" ? value : typeof value === "string" ? Number(value) : 0;
  if (!Number.isFinite(num) || num <= 0) {
    return 0;
  }
  return Math.floor(num);
}

function getDefaultEdgeCache(): Cache | null {
  try {
    const cacheStorage = (globalThis as unknown as { caches?: { default?: Cache } }).caches;
    return cacheStorage?.default ?? null;
  } catch {
    return null;
  }
}

function stripQueryAndHash(value: string): string {
  const hashIdx = value.indexOf("#");
  const noHash = hashIdx >= 0 ? value.slice(0, hashIdx) : value;
  const queryIdx = noHash.indexOf("?");
  return queryIdx >= 0 ? noHash.slice(0, queryIdx) : noHash;
}

function validateSingleStatsPath(raw: string, canonicalOrigin?: string): { rawPath: string; decodedPath: string } | null {
  let candidate = raw.trim();
  if (!candidate) {
    return null;
  }

  if (/^https?:\/\//i.test(candidate)) {
    try {
      const parsed = new URL(candidate);
      const allowedOrigin = (canonicalOrigin?.trim() || "https://xworktech.com").replace(/\/+$/, "");
      if (parsed.origin !== allowedOrigin) {
        return null;
      }
      candidate = parsed.pathname;
    } catch {
      return null;
    }
  } else {
    candidate = stripQueryAndHash(candidate);
  }

  if (!candidate.startsWith("/")) {
    return null;
  }

  let decoded: string;
  try {
    decoded = decodeURIComponent(candidate);
  } catch {
    return null;
  }

  // Block path traversal, backslashes, null bytes, and ASCII control chars.
  if (
    decoded.includes("\\") ||
    decoded.includes("\0") ||
    /[\u0000-\u001f\u007f]/.test(decoded) ||
    decoded.split("/").includes("..")
  ) {
    return null;
  }

  const collapsedRaw = candidate.replace(/\/+/g, "/").replace(/\/index\.html?$/i, "/");
  const collapsedDecoded = decoded.replace(/\/+/g, "/").replace(/\/index\.html?$/i, "/");

  if (!CONTENT_PREFIX_RE.test(collapsedDecoded)) {
    return null;
  }
  if (INTERNAL_API_RE.test(collapsedDecoded)) {
    return null;
  }
  if (STATIC_ASSET_RE.test(collapsedDecoded)) {
    return null;
  }

  const rawWithSlash = collapsedRaw.endsWith("/") ? collapsedRaw : `${collapsedRaw}/`;
  const decodedWithSlash = collapsedDecoded.endsWith("/") ? collapsedDecoded : `${collapsedDecoded}/`;

  return { rawPath: rawWithSlash, decodedPath: decodedWithSlash };
}

/**
 * Validates and normalizes a content page path for cumulative statistics.
 * - Rejects non-content paths, static assets, internal `_api` routes, traversal, and foreign origins.
 * - Strips query strings and fragments.
 * - Enforces a trailing `/` on HTML routes.
 * - Canonicalizes legacy `/<section>/zh/` roots and resolves legacy aliases via `resolveLegacyDocRedirect`.
 * - Keeps `/docs/en/...`, `/blogs/en/...`, and `/ebooks/en/...` strictly separate from default zh routes.
 */
export function normalizeStatsPath(rawPath: string | null | undefined, canonicalOrigin?: string): string | null {
  if (!rawPath) {
    return null;
  }

  const initial = validateSingleStatsPath(rawPath, canonicalOrigin);
  if (!initial) {
    return null;
  }

  let currentRaw = initial.rawPath;
  let currentDecoded = initial.decodedPath;

  for (let hop = 0; hop < MAX_REDIRECT_HOPS; hop++) {
    const homeTarget = CANONICAL_HOME_REDIRECTS[currentDecoded];
    if (homeTarget) {
      return homeTarget;
    }

    // Check raw encoded key and encodeURI(decoded) directly because resolveLegacyDocRedirect
    // decodes before lookup while LEGACY_DOC_REDIRECTS contains some percent-encoded UTF-8 keys.
    const legacyTarget =
      LEGACY_DOC_REDIRECTS[currentRaw] ??
      LEGACY_DOC_REDIRECTS[currentDecoded] ??
      LEGACY_DOC_REDIRECTS[encodeURI(currentDecoded)] ??
      resolveLegacyDocRedirect(currentRaw) ??
      resolveLegacyDocRedirect(currentDecoded);
    if (!legacyTarget) {
      break;
    }

    const next = validateSingleStatsPath(legacyTarget, canonicalOrigin);
    if (!next) {
      return null;
    }
    if (next.decodedPath === currentDecoded) {
      break;
    }
    currentRaw = next.rawPath;
    currentDecoded = next.decodedPath;
  }

  return CANONICAL_HOME_REDIRECTS[currentDecoded] ?? currentDecoded;
}

export async function handlePageStatsRequest(
  request: Request,
  env: PageStatsEnv | undefined,
  ctx?: WaitUntilContext,
  deps: PageStatsDeps = {},
): Promise<Response> {
  if (request.method === "OPTIONS") {
    return new Response(null, { status: 204, headers: pageStatsCorsHeaders() });
  }

  const reqUrl = new URL(request.url);
  const rawPath = reqUrl.searchParams.get("path");
  const canonicalPath = normalizeStatsPath(rawPath, env?.CANONICAL_ORIGIN);
  if (!canonicalPath) {
    return jsonResponse(
      { error: "invalid path: must be a content URL path under /docs/, /blogs/, or /ebooks/" },
      400,
      { "Cache-Control": "no-store" },
    );
  }

  const db = env?.CONTENT_STATS_DB;
  if (!db) {
    return unavailableResponse();
  }

  const head = request.method === "HEAD";
  const cache = deps.cache === undefined ? getDefaultEdgeCache() : deps.cache;
  const cacheUrl = new URL(`${reqUrl.origin}${reqUrl.pathname}`);
  cacheUrl.searchParams.set("path", canonicalPath);
  cacheUrl.searchParams.set("v", "1");
  const cacheKey = new Request(cacheUrl.toString(), { method: "GET" });

  if (cache) {
    try {
      const cached = await cache.match(cacheKey);
      if (cached) {
        const hitHeaders = new Headers(cached.headers);
        hitHeaders.set("X-Cache-Status", "HIT");
        return new Response(head ? null : cached.body, { status: cached.status, headers: hitHeaders });
      }
    } catch {
      // Cache read failure falls through cleanly to D1.
    }
  }

  let row: PageStatsTotalsRow | null;
  try {
    row = await db.prepare(SELECT_TOTALS_SQL).bind(canonicalPath).first<PageStatsTotalsRow>();
  } catch {
    return unavailableResponse();
  }

  let payload: PageStatsResponse;
  let cacheControl: string;

  if (!row) {
    payload = {
      available: true,
      path: canonicalPath,
      human: 0,
      aiAndCrawlers: 0,
      total: 0,
      breakdown: { aiBot: 0, crawler: 0 },
      since: "",
      updatedAt: "",
    };
    cacheControl = EMPTY_CACHE_CONTROL;
  } else {
    const human = toNonNegInt(row.human_total);
    const aiBot = toNonNegInt(row.ai_bot_total);
    const crawler = toNonNegInt(row.crawler_total);
    const botTotal = toNonNegInt(row.bot_total);
    const aiAndCrawlers = Math.max(botTotal, aiBot + crawler);
    payload = {
      available: true,
      path: canonicalPath,
      human,
      aiAndCrawlers,
      total: human + aiAndCrawlers,
      breakdown: { aiBot, crawler },
      since: typeof row.since_date === "string" ? row.since_date : "",
      updatedAt: typeof row.updated_at === "string" ? row.updated_at : "",
    };
    cacheControl = HIT_CACHE_CONTROL;
  }

  const body = JSON.stringify(payload);
  const headers = pageStatsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": cacheControl,
    "X-Content-Edge": "cf-worker-page-stats",
    "X-Cache-Status": "MISS",
  });

  if (cache && request.method === "GET") {
    const toCache = new Response(body, { status: 200, headers: new Headers(headers) });
    const putPromise = cache.put(cacheKey, toCache).catch(() => {
      // Cache write failure must never fail a live stats read.
    });
    if (ctx) {
      try {
        ctx.waitUntil(putPromise);
      } catch {
        void putPromise;
      }
    } else {
      void putPromise;
    }
  }

  return new Response(head ? null : body, { status: 200, headers });
}

async function writeEdgeAiRead(
  db: PageStatsD1Database,
  canonicalPath: string,
  source: EdgeAiReadSource,
  now: Date,
): Promise<void> {
  const updatedAt = now.toISOString();
  const dayUtc = updatedAt.slice(0, 10);

  const dailyStmt = db.prepare(UPSERT_DAILY_SQL).bind(canonicalPath, dayUtc, source, updatedAt);
  const totalsStmt = db.prepare(UPSERT_TOTALS_AI_SQL).bind(canonicalPath, dayUtc, updatedAt);

  if (typeof db.batch === "function") {
    await db.batch([dailyStmt, totalsStmt]);
    return;
  }

  await dailyStmt.run();
  await totalsStmt.run();
}

/**
 * Records a non-blocking AI Markdown (`edge_ai_md`) or MCP (`edge_mcp`) read in D1.
 * All errors are swallowed so live content serving is never impacted.
 */
export function recordEdgeAiRead(
  env: PageStatsEnv | undefined,
  ctx: WaitUntilContext | undefined,
  rawPath: string,
  source: EdgeAiReadSource,
  nowFn: () => Date = () => new Date(),
): void {
  const db = env?.CONTENT_STATS_DB;
  if (!db) {
    return;
  }

  const canonicalPath = normalizeStatsPath(rawPath, env?.CANONICAL_ORIGIN);
  if (!canonicalPath) {
    return;
  }

  let task: Promise<void>;
  try {
    task = writeEdgeAiRead(db, canonicalPath, source, nowFn()).catch(() => {
      // Intentionally swallow D1 write failures so live serving is unaffected.
    });
  } catch {
    return;
  }

  if (ctx) {
    try {
      ctx.waitUntil(task);
      return;
    } catch {
      // Fall through if executionCtx is unavailable (e.g. unit tests calling app.request()).
    }
  }
  void task;
}

// Compile-time guard: ensure real Cloudflare Workers D1Database satisfies PageStatsD1Database.
type _AssertD1Compat = D1Database extends PageStatsD1Database ? true : never;
const _d1CompatCheck: _AssertD1Compat = true;
void _d1CompatCheck;
