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
  all?<T = Record<string, unknown>>(): Promise<{ results?: T[] }>;
  run(): Promise<unknown>;
}

export interface PageStatsD1Database {
  prepare(query: string): PageStatsD1Statement;
  batch?(statements: PageStatsD1Statement[]): Promise<unknown[]>;
}

export interface PageStatsEnv {
  CONTENT_STATS_DB?: PageStatsD1Database;
  CONTENT_PAGES_ORIGIN?: string;
  CANONICAL_ORIGIN?: string;
}

export interface WaitUntilContext {
  waitUntil(promise: Promise<unknown>): void;
}

export interface PageStatsDeps {
  cache?: Cache | null;
  now?: () => Date;
  fetchFn?: typeof fetch;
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

export type TopStatsSort = "total" | "human";

export interface TopPageStatsItem {
  path: string;
  title: string;
  human: number;
  aiAndCrawlers: number;
  total: number;
}

export interface TopPageStatsResponse {
  available: true;
  section: "docs" | "blogs" | "ebooks";
  lang: "zh" | "en";
  sort: TopStatsSort;
  items: TopPageStatsItem[];
}

interface PageStatsTotalsWithPathRow extends PageStatsTotalsRow {
  path?: string | null;
}

const DEFAULT_PAGES_ORIGIN = "https://xworktech-content-pages.pages.dev";
const TOP_CACHE_CONTROL = "public, max-age=300, s-maxage=900, stale-while-revalidate=3600";
const LLMS_FETCH_TIMEOUT_MS = 4000;
const BLOG_COLUMN_PATHS = new Set([
  "/blogs/00-global/",
  "/blogs/01-id-security/",
  "/blogs/02-iac-devops/",
  "/blogs/03-observability/",
  "/blogs/04-infra-platform/",
  "/blogs/05-data-ai/",
  "/blogs/06-workshops/",
  "/blogs/07-product-updates/",
  "/blogs/en/00-global/",
  "/blogs/en/01-id-security/",
  "/blogs/en/02-iac-devops/",
  "/blogs/en/03-observability/",
  "/blogs/en/04-infra-platform/",
  "/blogs/en/05-data-ai/",
  "/blogs/en/06-workshops/",
  "/blogs/en/07-product-updates/",
]);

const SECTION_HOMES = new Set([
  "/docs/",
  "/docs/en/",
  "/blogs/",
  "/blogs/en/",
  "/ebooks/",
  "/ebooks/en/",
]);

const LLMS_LINK_RE = /^\s*-\s+\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/;

function parseSectionFromPathname(pathname: string): "docs" | "blogs" | "ebooks" | null {
  if (pathname === "/docs/_api/page-stats/top") return "docs";
  if (pathname === "/blogs/_api/page-stats/top") return "blogs";
  if (pathname === "/ebooks/_api/page-stats/top") return "ebooks";
  return null;
}

function parseLlmsTitles(markdown: string, section: "docs" | "blogs" | "ebooks", lang: "zh" | "en"): Map<string, string> {
  const titles = new Map<string, string>();
  const prefix = `/${section}/`;
  const enPrefix = `/${section}/en/`;

  for (const line of markdown.split(/\r?\n/)) {
    const match = LLMS_LINK_RE.exec(line);
    if (!match) continue;
    const rawTitle = match[1].replace(/\\([\[\]\\])/g, "$1").trim();
    if (!rawTitle) continue;
    let pathname: string;
    try {
      pathname = new URL(match[2]).pathname;
    } catch {
      continue;
    }
    if (pathname.endsWith("/index.md")) {
      pathname = `${pathname.slice(0, -"/index.md".length)}/`;
    } else if (STATIC_ASSET_RE.test(pathname)) {
      continue;
    }
    if (!pathname.endsWith("/")) {
      pathname = `${pathname}/`;
    }
    let decoded = pathname;
    try {
      decoded = decodeURIComponent(pathname);
    } catch {
      // Keep raw pathname if decoding fails.
    }
    const isEnBlogSuffix = section === "blogs" && /\.en\/$/i.test(decoded);
    if (lang === "en") {
      // English blog articles live at /blogs/<col>/.../<slug>.en/ rather than /blogs/en/...
      if (!decoded.startsWith(enPrefix) && !(decoded.startsWith(prefix) && isEnBlogSuffix)) continue;
    } else {
      if (!decoded.startsWith(prefix) || decoded.startsWith(enPrefix) || isEnBlogSuffix) continue;
    }
    if (SECTION_HOMES.has(decoded) || BLOG_COLUMN_PATHS.has(decoded)) continue;
    if (!titles.has(decoded)) {
      titles.set(decoded, rawTitle);
    }
  }
  return titles;
}

async function fetchSectionTitles(
  section: "docs" | "blogs" | "ebooks",
  lang: "zh" | "en",
  env: PageStatsEnv | undefined,
  fetchFn: typeof fetch,
  cache: Cache | null,
  ctx?: WaitUntilContext,
): Promise<Map<string, string>> {
  const pagesOrigin = (env?.CONTENT_PAGES_ORIGIN?.trim() || DEFAULT_PAGES_ORIGIN).replace(/\/+$/, "");
  const llmsPath = lang === "en" ? `/${section}/en/llms.txt` : `/${section}/llms.txt`;
  const llmsUrl = `${pagesOrigin}${llmsPath}`;
  const cacheKey = new Request(`${llmsUrl}?edge-cache=popular-titles-v1`, { method: "GET" });

  if (cache) {
    try {
      const cached = await cache.match(cacheKey);
      if (cached) {
        return parseLlmsTitles(await cached.text(), section, lang);
      }
    } catch {
      // Fall through to live fetch.
    }
  }

  const res = await fetchFn(llmsUrl, {
    headers: { Accept: "text/plain, text/markdown;q=0.9, */*;q=0.1" },
    signal: AbortSignal.timeout(LLMS_FETCH_TIMEOUT_MS),
  });
  if (!res.ok) {
    await res.body?.cancel();
    return new Map();
  }
  const text = await res.text();
  if (cache) {
    const toCache = new Response(text, {
      status: 200,
      headers: {
        "Content-Type": "text/plain; charset=utf-8",
        "Cache-Control": TOP_CACHE_CONTROL,
      },
    });
    const putPromise = cache.put(cacheKey, toCache).catch(() => {});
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
  return parseLlmsTitles(text, section, lang);
}

const SELECT_TOP_SQL: Record<"zh" | "en" | "zh_blogs" | "en_blogs", Record<TopStatsSort, string>> = {
  zh: {
    total:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND path NOT LIKE ? AND (human_total + bot_total) > 0 " +
      "ORDER BY (human_total + bot_total) DESC, human_total DESC LIMIT ?",
    human:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND path NOT LIKE ? AND human_total > 0 " +
      "ORDER BY human_total DESC, bot_total DESC LIMIT ?",
  },
  zh_blogs: {
    total:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND path NOT LIKE ? AND path NOT LIKE ? AND (human_total + bot_total) > 0 " +
      "ORDER BY (human_total + bot_total) DESC, human_total DESC LIMIT ?",
    human:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND path NOT LIKE ? AND path NOT LIKE ? AND human_total > 0 " +
      "ORDER BY human_total DESC, bot_total DESC LIMIT ?",
  },
  en: {
    total:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND (human_total + bot_total) > 0 " +
      "ORDER BY (human_total + bot_total) DESC, human_total DESC LIMIT ?",
    human:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE path LIKE ? AND human_total > 0 " +
      "ORDER BY human_total DESC, bot_total DESC LIMIT ?",
  },
  en_blogs: {
    total:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE (path LIKE ? OR path LIKE ?) AND (human_total + bot_total) > 0 " +
      "ORDER BY (human_total + bot_total) DESC, human_total DESC LIMIT ?",
    human:
      "SELECT path, human_total, bot_total, ai_bot_total, crawler_total FROM page_stats_totals " +
      "WHERE (path LIKE ? OR path LIKE ?) AND human_total > 0 " +
      "ORDER BY human_total DESC, bot_total DESC LIMIT ?",
  },
};

export async function handleTopPageStatsRequest(
  request: Request,
  env: PageStatsEnv | undefined,
  ctx?: WaitUntilContext,
  deps: PageStatsDeps = {},
): Promise<Response> {
  if (request.method === "OPTIONS") {
    return new Response(null, { status: 204, headers: pageStatsCorsHeaders() });
  }

  const reqUrl = new URL(request.url);
  const section = parseSectionFromPathname(reqUrl.pathname);
  if (!section) {
    return jsonResponse({ error: "invalid top stats endpoint" }, 400, { "Cache-Control": "no-store" });
  }

  const db = env?.CONTENT_STATS_DB;
  if (!db || typeof db.prepare !== "function") {
    return jsonResponse({ available: false, section, items: [] }, 200, { "Cache-Control": "no-store" });
  }

  const langParam = (reqUrl.searchParams.get("lang") || "zh").trim().toLowerCase();
  const lang: "zh" | "en" = langParam === "en" ? "en" : "zh";
  const sortParam = (reqUrl.searchParams.get("sort") || "total").trim().toLowerCase();
  const sort: TopStatsSort = sortParam === "human" ? "human" : "total";
  const rawLimit = Number(reqUrl.searchParams.get("limit") || "8");
  const limit = Number.isFinite(rawLimit) ? Math.min(20, Math.max(1, Math.floor(rawLimit))) : 8;
  const queryLimit = Math.min(200, Math.max(limit * 8, 60));

  const head = request.method === "HEAD";
  const cache = deps.cache === undefined ? getDefaultEdgeCache() : deps.cache;
  const cacheUrl = new URL(`${reqUrl.origin}${reqUrl.pathname}`);
  cacheUrl.searchParams.set("lang", lang);
  cacheUrl.searchParams.set("sort", sort);
  cacheUrl.searchParams.set("limit", String(limit));
  cacheUrl.searchParams.set("v", "2");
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
      // Fall through to D1 query.
    }
  }

  const fetchFn = deps.fetchFn ?? fetch;
  let rows: PageStatsTotalsWithPathRow[] = [];
  let titles: Map<string, string>;

  try {
    const stmt =
      section === "blogs"
        ? lang === "en"
          ? db.prepare(SELECT_TOP_SQL.en_blogs[sort]).bind("/blogs/en/%", "/blogs/%.en/", queryLimit)
          : db.prepare(SELECT_TOP_SQL.zh_blogs[sort]).bind("/blogs/%", "/blogs/en/%", "/blogs/%.en/", queryLimit)
        : lang === "en"
          ? db.prepare(SELECT_TOP_SQL.en[sort]).bind(`/${section}/en/%`, queryLimit)
          : db.prepare(SELECT_TOP_SQL.zh[sort]).bind(`/${section}/%`, `/${section}/en/%`, queryLimit);

    if (typeof stmt.all !== "function") {
      return jsonResponse({ available: false, section, items: [] }, 200, { "Cache-Control": "no-store" });
    }

    const [d1Result, titleMap] = await Promise.all([
      stmt.all<PageStatsTotalsWithPathRow>(),
      fetchSectionTitles(section, lang, env, fetchFn, cache, ctx).catch(() => new Map<string, string>()),
    ]);
    rows = Array.isArray(d1Result?.results) ? d1Result.results : [];
    titles = titleMap;
  } catch {
    return jsonResponse({ available: false, section, items: [] }, 200, { "Cache-Control": "no-store" });
  }

  const items: TopPageStatsItem[] = [];
  for (const row of rows) {
    if (items.length >= limit) break;
    const rawPath = typeof row.path === "string" ? row.path : "";
    if (!rawPath || SECTION_HOMES.has(rawPath) || BLOG_COLUMN_PATHS.has(rawPath)) continue;
    const title = titles.get(rawPath);
    if (!title) continue;
    const human = toNonNegInt(row.human_total);
    const aiBot = toNonNegInt(row.ai_bot_total);
    const crawler = toNonNegInt(row.crawler_total);
    const botTotal = toNonNegInt(row.bot_total);
    const aiAndCrawlers = Math.max(botTotal, aiBot + crawler);
    items.push({
      path: rawPath,
      title,
      human,
      aiAndCrawlers,
      total: human + aiAndCrawlers,
    });
  }

  const payload: TopPageStatsResponse = {
    available: true,
    section,
    lang,
    sort,
    items,
  };
  const body = JSON.stringify(payload);
  const headers = pageStatsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": items.length > 0 ? TOP_CACHE_CONTROL : EMPTY_CACHE_CONTROL,
    "X-Content-Edge": "cf-worker-page-stats",
    "X-Cache-Status": "MISS",
  });

  if (cache && request.method === "GET") {
    const toCache = new Response(body, { status: 200, headers: new Headers(headers) });
    const putPromise = cache.put(cacheKey, toCache).catch(() => {});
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

// Compile-time guard: ensure real Cloudflare Workers D1Database satisfies PageStatsD1Database.
type _AssertD1Compat = D1Database extends PageStatsD1Database ? true : never;
const _d1CompatCheck: _AssertD1Compat = true;
void _d1CompatCheck;
