// Cumulative app download statistics API backed by Cloudflare D1.
//
// Read routes (mounted under Fluxgate-routed prefixes):
//   GET /docs/_api/app-stats[?app=<id>]
//   GET /blogs/_api/app-stats[?app=<id>]
//   GET /ebooks/_api/app-stats[?app=<id>]

import {
  pageStatsCorsHeaders,
  type PageStatsD1Database,
  type PageStatsDeps,
  type PageStatsEnv,
  type WaitUntilContext,
} from "./page-stats.ts";

export interface AppDownloadBreakdown {
  cfDirect: number;
  cnDirect: number;
  githubReleases: number;
  appStore: number;
  testFlight?: number;
  googlePlay: number;
  msStore: number;
}

export interface AppDownloadStatsItem {
  appId: string;
  total: number;
  direct: number;
  store: number;
  breakdown: AppDownloadBreakdown;
  since: string;
  updatedAt: string;
}

interface AppDownloadsTotalsRow {
  app_id?: string | null;
  total?: number | string | null;
  direct_total?: number | string | null;
  store_total?: number | string | null;
  breakdown_json?: string | null;
  since_date?: string | null;
  updated_at?: string | null;
}

const APP_CACHE_CONTROL = "public, max-age=300, s-maxage=900, stale-while-revalidate=3600";
const SELECT_ALL_APP_STATS_SQL =
  "SELECT app_id, total, direct_total, store_total, breakdown_json, since_date, updated_at FROM app_downloads_totals ORDER BY app_id ASC";
const SELECT_ONE_APP_STATS_SQL =
  "SELECT app_id, total, direct_total, store_total, breakdown_json, since_date, updated_at FROM app_downloads_totals WHERE app_id = ?";

function toNonNegInt(value: unknown): number {
  const num = typeof value === "number" ? value : typeof value === "string" ? Number(value) : 0;
  if (!Number.isFinite(num) || num <= 0) return 0;
  return Math.floor(num);
}

export function normalizeAppId(raw: string | null | undefined): string {
  const s = (raw ?? "").trim().toLowerCase();
  if (!s) return "";
  if (s === "xconnect-app") return "xconnect";
  if (s === "xworkmate-app") return "xworkmate";
  if (!/^[a-z0-9][a-z0-9_-]{0,63}$/.test(s)) return "";
  return s;
}

function emptyBreakdown(): AppDownloadBreakdown {
  return {
    cfDirect: 0,
    cnDirect: 0,
    githubReleases: 0,
    appStore: 0,
    googlePlay: 0,
    msStore: 0,
  };
}

function parseBreakdown(raw: unknown): AppDownloadBreakdown {
  if (typeof raw !== "string" || !raw.trim()) return emptyBreakdown();
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const out: AppDownloadBreakdown = {
      cfDirect: toNonNegInt(parsed.cfDirect),
      cnDirect: toNonNegInt(parsed.cnDirect),
      githubReleases: toNonNegInt(parsed.githubReleases),
      appStore: toNonNegInt(parsed.appStore),
      googlePlay: toNonNegInt(parsed.googlePlay),
      msStore: toNonNegInt(parsed.msStore),
    };
    const tf = toNonNegInt(parsed.testFlight);
    if (tf > 0) out.testFlight = tf;
    return out;
  } catch {
    return emptyBreakdown();
  }
}

function rowToItem(row: AppDownloadsTotalsRow): AppDownloadStatsItem {
  const breakdown = parseBreakdown(row.breakdown_json);
  const direct = toNonNegInt(row.direct_total);
  const store = toNonNegInt(row.store_total);
  const total = Math.max(toNonNegInt(row.total), direct + store);
  return {
    appId: typeof row.app_id === "string" ? row.app_id : "",
    total,
    direct,
    store,
    breakdown,
    since: typeof row.since_date === "string" ? row.since_date : "",
    updatedAt: typeof row.updated_at === "string" ? row.updated_at : "",
  };
}

function getDefaultEdgeCache(): Cache | null {
  try {
    const cacheStorage = (globalThis as unknown as { caches?: { default?: Cache } }).caches;
    return cacheStorage?.default ?? null;
  } catch {
    return null;
  }
}

function jsonResponse(payload: unknown, status: number, extraHeaders: Record<string, string> = {}): Response {
  const headers = pageStatsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "X-Content-Edge": "cf-worker-app-stats",
    ...extraHeaders,
  });
  return new Response(JSON.stringify(payload), { status, headers });
}

export async function handleAppStatsRequest(
  request: Request,
  env: PageStatsEnv | undefined,
  ctx?: WaitUntilContext,
  deps: PageStatsDeps = {},
): Promise<Response> {
  if (request.method === "OPTIONS") {
    return new Response(null, { status: 204, headers: pageStatsCorsHeaders() });
  }

  const reqUrl = new URL(request.url);
  const rawApp = reqUrl.searchParams.get("app");
  const hasAppFilter = rawApp !== null && rawApp.trim() !== "";
  const appId = hasAppFilter ? normalizeAppId(rawApp) : "";

  if (hasAppFilter && !appId) {
    return jsonResponse({ error: "invalid app id" }, 400, { "Cache-Control": "no-store" });
  }

  const db: PageStatsD1Database | undefined = env?.CONTENT_STATS_DB;
  if (!db) {
    return jsonResponse(
      hasAppFilter ? { available: false, app: null } : { available: false, apps: {} },
      200,
      { "Cache-Control": "no-store" },
    );
  }

  const head = request.method === "HEAD";
  const cache = deps.cache === undefined ? getDefaultEdgeCache() : deps.cache;
  const cacheUrl = new URL(`${reqUrl.origin}${reqUrl.pathname}`);
  if (appId) cacheUrl.searchParams.set("app", appId);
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
      // Fall through cleanly to D1.
    }
  }

  let payload: unknown;
  try {
    if (appId) {
      const row = await db.prepare(SELECT_ONE_APP_STATS_SQL).bind(appId).first<AppDownloadsTotalsRow>();
      const item: AppDownloadStatsItem = row
        ? rowToItem(row)
        : {
            appId,
            total: 0,
            direct: 0,
            store: 0,
            breakdown: emptyBreakdown(),
            since: "",
            updatedAt: "",
          };
      payload = { available: true, app: item };
    } else {
      const stmt = db.prepare(SELECT_ALL_APP_STATS_SQL);
      if (typeof stmt.all !== "function") {
        return jsonResponse({ available: false, apps: {} }, 200, { "Cache-Control": "no-store" });
      }
      const res = await stmt.all<AppDownloadsTotalsRow>();
      const rows = Array.isArray(res?.results) ? res.results : [];
      const apps: Record<string, AppDownloadStatsItem> = {};
      for (const row of rows) {
        const item = rowToItem(row);
        if (item.appId) apps[item.appId] = item;
      }
      payload = { available: true, apps };
    }
  } catch {
    return jsonResponse(
      hasAppFilter ? { available: false, app: null } : { available: false, apps: {} },
      200,
      { "Cache-Control": "no-store" },
    );
  }

  const body = JSON.stringify(payload);
  const headers = pageStatsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": APP_CACHE_CONTROL,
    "X-Content-Edge": "cf-worker-app-stats",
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
