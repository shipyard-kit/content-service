import assert from "node:assert/strict";
import test from "node:test";
import { createApp } from "../src/index.ts";
import {
  normalizeStatsPath,
  recordEdgeAiRead,
  type PageStatsD1Database,
  type PageStatsD1Statement,
} from "../src/page-stats.ts";

interface DailyKeyRow {
  path: string;
  day_utc: string;
  source: string;
  views: number;
  updated_at: string;
}

interface TotalsRow {
  path: string;
  human_total: number;
  bot_total: number;
  ai_bot_total: number;
  crawler_total: number;
  breakdown_json: string;
  since_date: string;
  updated_at: string;
}

function createMockD1(options: { withBatch?: boolean; failSelect?: boolean; failWrite?: boolean; syncThrowWrite?: boolean } = {}) {
  const daily = new Map<string, DailyKeyRow>();
  const totals = new Map<string, TotalsRow>();
  const queries: Array<{ sql: string; args: unknown[] }> = [];
  let batchCalls = 0;

  const execStatement = async (sql: string, args: unknown[]) => {
    queries.push({ sql, args });
    if (sql.startsWith("INSERT INTO page_stats_daily")) {
      if (options.failWrite) {
        throw new Error("D1 daily write failed");
      }
      const [path, dayUtc, source, updatedAt] = args as [string, string, string, string];
      const key = `${path}|${dayUtc}|${source}`;
      const existing = daily.get(key);
      if (existing) {
        existing.views += 1;
        existing.updated_at = updatedAt;
      } else {
        daily.set(key, { path, day_utc: dayUtc, source, views: 1, updated_at: updatedAt });
      }
      return { success: true };
    }
    if (sql.startsWith("INSERT INTO page_stats_totals")) {
      if (options.failWrite) {
        throw new Error("D1 totals write failed");
      }
      const [path, dayUtc, updatedAt] = args as [string, string, string];
      const existing = totals.get(path);
      if (existing) {
        existing.bot_total += 1;
        existing.ai_bot_total += 1;
        if (!existing.since_date || existing.since_date > dayUtc) {
          existing.since_date = dayUtc;
        }
        existing.updated_at = updatedAt;
      } else {
        totals.set(path, {
          path,
          human_total: 0,
          bot_total: 1,
          ai_bot_total: 1,
          crawler_total: 0,
          breakdown_json: "{}",
          since_date: dayUtc,
          updated_at: updatedAt,
        });
      }
      return { success: true };
    }
    throw new Error(`Unexpected SQL run: ${sql}`);
  };

  const makeStmt = (sql: string, args: unknown[] = []): PageStatsD1Statement & { _sql: string; _args: unknown[] } => ({
    _sql: sql,
    _args: args,
    bind(...values: unknown[]) {
      if (options.syncThrowWrite && sql.startsWith("INSERT INTO")) {
        throw new Error("sync bind failure");
      }
      return makeStmt(sql, values);
    },
    async first<T = Record<string, unknown>>() {
      queries.push({ sql, args });
      if (options.failSelect) {
        throw new Error("D1 select failure");
      }
      if (sql.includes("FROM page_stats_totals WHERE path = ?")) {
        const [path] = args as [string];
        const row = totals.get(path);
        return (row ? { ...row } : null) as T | null;
      }
      throw new Error(`Unexpected SQL first: ${sql}`);
    },
    async run() {
      if (options.syncThrowWrite && sql.startsWith("INSERT INTO")) {
        throw new Error("sync run failure");
      }
      return execStatement(sql, args);
    },
  });

  const db: PageStatsD1Database = {
    prepare(sql: string) {
      return makeStmt(sql);
    },
  };

  if (options.withBatch !== false) {
    db.batch = async (stmts: PageStatsD1Statement[]) => {
      batchCalls += 1;
      const results = [];
      for (const s of stmts) {
        const typed = s as PageStatsD1Statement & { _sql: string; _args: unknown[] };
        results.push(await execStatement(typed._sql, typed._args));
      }
      return results;
    };
  }

  return {
    db,
    daily,
    totals,
    queries,
    getBatchCalls: () => batchCalls,
  };
}

function createMemoryCache() {
  const store = new Map<string, { status: number; headers: [string, string][]; body: ArrayBuffer }>();
  const cache = {
    async match(request: RequestInfo | URL): Promise<Response | undefined> {
      const key = request instanceof Request ? request.url : String(request);
      const entry = store.get(key);
      if (!entry) return undefined;
      return new Response(entry.body.slice(0), { status: entry.status, headers: entry.headers });
    },
    async put(request: RequestInfo | URL, response: Response): Promise<void> {
      const key = request instanceof Request ? request.url : String(request);
      const body = await response.arrayBuffer();
      store.set(key, { status: response.status, headers: [...response.headers.entries()], body });
    },
    async delete(request: RequestInfo | URL): Promise<boolean> {
      const key = request instanceof Request ? request.url : String(request);
      return store.delete(key);
    },
  } as unknown as Cache;
  return { cache, store };
}

function createWaitUntilCtx() {
  const pending: Promise<unknown>[] = [];
  const ctx = {
    waitUntil(p: Promise<unknown>) {
      pending.push(p);
    },
    passThroughOnException() {},
  } as unknown as ExecutionContext;
  return {
    ctx,
    flush: async () => {
      await Promise.all(pending);
    },
    count: () => pending.length,
  };
}

test("normalizeStatsPath enforces content rules, trailing slash, legacy redirects, and CN/EN separation", () => {
  // Trailing slash, index.html stripping, query/hash stripping, CN/EN independence
  assert.equal(normalizeStatsPath("/blogs/foo?utm=1#top"), "/blogs/foo/");
  assert.equal(normalizeStatsPath("/blogs/en/foo?utm=1#top"), "/blogs/en/foo/");
  assert.notEqual(normalizeStatsPath("/blogs/foo/"), normalizeStatsPath("/blogs/en/foo/"));
  assert.equal(normalizeStatsPath("/docs/xworkmate/overview"), "/docs/xworkmate/overview/");
  assert.equal(normalizeStatsPath("/docs/en/xworkmate/overview"), "/docs/en/xworkmate/overview/");
  assert.equal(normalizeStatsPath("/ebooks/ai-bot-handbook"), "/ebooks/ai-bot-handbook/");
  assert.equal(normalizeStatsPath("/ebooks/en/ai-bot-handbook"), "/ebooks/en/ai-bot-handbook/");
  assert.equal(normalizeStatsPath("/docs/foo/index.html"), "/docs/foo/");
  assert.equal(normalizeStatsPath("/blogs/en/foo/INDEX.HTM?utm=1#sec"), "/blogs/en/foo/");
  assert.equal(normalizeStatsPath("/docs/index.html"), "/docs/");
  assert.equal(normalizeStatsPath("/docs/zh/index.html"), "/docs/");

  // Canonical homes
  assert.equal(normalizeStatsPath("/docs"), "/docs/");
  assert.equal(normalizeStatsPath("/docs/zh"), "/docs/");
  assert.equal(normalizeStatsPath("/blogs/zh/"), "/blogs/");
  assert.equal(normalizeStatsPath("/ebooks/zh/"), "/ebooks/");

  // Same-origin full URL allowed; foreign origin rejected
  assert.equal(
    normalizeStatsPath("https://xworktech.com/docs/xworkmate/overview?lang=zh#intro", "https://xworktech.com"),
    "/docs/xworkmate/overview/",
  );
  assert.equal(normalizeStatsPath("https://evil.example/docs/xworkmate/overview/", "https://xworktech.com"), null);

  // Legacy redirect resolution (ASCII and percent-encoded UTF-8)
  assert.equal(
    normalizeStatsPath("/ebooks/google-2026-70-tips/"),
    "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
  );
  assert.equal(
    normalizeStatsPath("/ebooks/google-2026-70-tips"),
    "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
  );
  assert.equal(
    normalizeStatsPath(
      "/blogs/00-global/use-cases/case_01/XWorkmate_AI-Workspace_%E4%BD%BF%E7%94%A8%E6%A1%88%E4%BE%8B-01%EF%BC%9A%E4%B8%80%E9%94%AE%E8%BE%93%E5%87%BA%E8%87%AA%E5%AA%92%E4%BD%93%E7%9F%A9%E9%98%B5%E6%96%87%E6%A1%88_ZH/",
    ),
    "/blogs/00-global/essays/2026-08-12-XWorkmate-Use-Case-01-Social-Media-Matrix.zh/",
  );

  // Rejected paths
  assert.equal(normalizeStatsPath(""), null);
  assert.equal(normalizeStatsPath(null), null);
  assert.equal(normalizeStatsPath("/"), null);
  assert.equal(normalizeStatsPath("/about/"), null);
  assert.equal(normalizeStatsPath("/api/health"), null);
  assert.equal(normalizeStatsPath("/docs/_api/page-stats"), null);
  assert.equal(normalizeStatsPath("/blogs/_api/page-stats?path=/blogs/foo/"), null);
  assert.equal(normalizeStatsPath("/ebooks/_api/page-stats"), null);
  assert.equal(normalizeStatsPath("/docs/style.css"), null);
  assert.equal(normalizeStatsPath("/blogs/foo/index.md"), null);
  assert.equal(normalizeStatsPath("/ebooks/pdf/book.pdf"), null);
  assert.equal(normalizeStatsPath("/docs/llms.txt"), null);
  assert.equal(normalizeStatsPath("/docs/sitemap.xml"), null);
  assert.equal(normalizeStatsPath("/docs/../etc/passwd"), null);
  assert.equal(normalizeStatsPath("/docs/a\\b"), null);
  assert.equal(normalizeStatsPath("/docs/%E0%A4%A"), null);
  assert.equal(normalizeStatsPath("relative/path"), null);
});

test("GET /{docs|blogs|ebooks}/_api/page-stats returns independent CN/EN counts and caches hits", async () => {
  const mock = createMockD1();
  mock.totals.set("/blogs/hello/", {
    path: "/blogs/hello/",
    human_total: 120,
    bot_total: 45,
    ai_bot_total: 30,
    crawler_total: 15,
    breakdown_json: "{}",
    since_date: "2026-11-01",
    updated_at: "2026-12-31T02:00:00Z",
  });
  mock.totals.set("/blogs/en/hello/", {
    path: "/blogs/en/hello/",
    human_total: 18,
    bot_total: 9,
    ai_bot_total: 7,
    crawler_total: 2,
    breakdown_json: "{}",
    since_date: "2026-11-10",
    updated_at: "2026-12-31T02:00:00Z",
  });
  mock.totals.set("/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/", {
    path: "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
    human_total: 50,
    bot_total: 20,
    ai_bot_total: 12,
    crawler_total: 8,
    breakdown_json: "{}",
    since_date: "2026-10-01",
    updated_at: "2026-12-31T03:00:00Z",
  });

  const { cache } = createMemoryCache();
  const app = createApp({ cache });
  const env = { CONTENT_STATS_DB: mock.db };

  // CN page
  const zhCtx = createWaitUntilCtx();
  const zhRes = await app.request(
    "https://xworktech.com/blogs/_api/page-stats?path=/blogs/hello?ref=home",
    {},
    env,
    zhCtx.ctx,
  );
  await zhCtx.flush();
  assert.equal(zhRes.status, 200);
  assert.equal(zhRes.headers.get("access-control-allow-origin"), "*");
  assert.equal(zhRes.headers.get("cache-control"), "public, max-age=300, s-maxage=900, stale-while-revalidate=3600");
  assert.equal(zhRes.headers.get("x-cache-status"), "MISS");
  assert.deepEqual(await zhRes.json(), {
    available: true,
    path: "/blogs/hello/",
    human: 120,
    aiAndCrawlers: 45,
    total: 165,
    breakdown: { aiBot: 30, crawler: 15 },
    since: "2026-11-01",
    updatedAt: "2026-12-31T02:00:00Z",
  });

  // Second request hits Edge Cache without querying D1 again
  const queryCountBeforeHit = mock.queries.length;
  const zhCachedRes = await app.request(
    "https://xworktech.com/blogs/_api/page-stats?path=/blogs/hello/",
    {},
    env,
  );
  assert.equal(zhCachedRes.status, 200);
  assert.equal(zhCachedRes.headers.get("x-cache-status"), "HIT");
  assert.equal(mock.queries.length, queryCountBeforeHit);
  const zhCachedBody = (await zhCachedRes.json()) as { human: number; path: string };
  assert.equal(zhCachedBody.path, "/blogs/hello/");
  assert.equal(zhCachedBody.human, 120);

  // EN page is strictly independent
  const enRes = await app.request(
    "https://xworktech.com/blogs/_api/page-stats?path=/blogs/en/hello",
    {},
    env,
  );
  assert.equal(enRes.status, 200);
  assert.deepEqual(await enRes.json(), {
    available: true,
    path: "/blogs/en/hello/",
    human: 18,
    aiAndCrawlers: 9,
    total: 27,
    breakdown: { aiBot: 7, crawler: 2 },
    since: "2026-11-10",
    updatedAt: "2026-12-31T02:00:00Z",
  });

  // Legacy alias resolves via resolveLegacyDocRedirect under /ebooks/_api/page-stats
  const legacyRes = await app.request(
    "https://xworktech.com/ebooks/_api/page-stats?path=/ebooks/google-2026-70-tips",
    {},
    env,
  );
  assert.equal(legacyRes.status, 200);
  assert.deepEqual(await legacyRes.json(), {
    available: true,
    path: "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
    human: 50,
    aiAndCrawlers: 20,
    total: 70,
    breakdown: { aiBot: 12, crawler: 8 },
    since: "2026-10-01",
    updatedAt: "2026-12-31T03:00:00Z",
  });

  // Not found row returns zeros with short cache
  const emptyRes = await app.request(
    "https://xworktech.com/docs/_api/page-stats?path=/docs/never-seen/",
    {},
    env,
  );
  assert.equal(emptyRes.status, 200);
  assert.equal(emptyRes.headers.get("cache-control"), "public, max-age=60, s-maxage=120, stale-while-revalidate=300");
  assert.deepEqual(await emptyRes.json(), {
    available: true,
    path: "/docs/never-seen/",
    human: 0,
    aiAndCrawlers: 0,
    total: 0,
    breakdown: { aiBot: 0, crawler: 0 },
    since: "",
    updatedAt: "",
  });

  // HEAD returns 200 with empty body
  const headRes = await app.request(
    "https://xworktech.com/blogs/_api/page-stats?path=/blogs/hello/",
    { method: "HEAD" },
    env,
  );
  assert.equal(headRes.status, 200);
  assert.equal(await headRes.text(), "");

  // OPTIONS preflight returns 204
  const optRes = await app.request(
    "https://xworktech.com/docs/_api/page-stats",
    { method: "OPTIONS" },
    env,
  );
  assert.equal(optRes.status, 204);
  assert.equal(optRes.headers.get("access-control-allow-origin"), "*");
});

test("page-stats API returns 400 for invalid paths and 200 available:false when D1 unbound or failing", async () => {
  const { cache, store } = createMemoryCache();
  const app = createApp({ cache });

  const badPaths = [
    "",
    "?path=/",
    "?path=/pricing/",
    "?path=/docs/app.js",
    "?path=/docs/_api/page-stats",
    "?path=/docs/../secret",
    "?path=https://evil.example/docs/foo/",
  ];
  for (const qs of badPaths) {
    const res = await app.request(`https://xworktech.com/docs/_api/page-stats${qs}`, {}, {});
    assert.equal(res.status, 400, `expected 400 for ${qs}`);
    assert.equal(res.headers.get("cache-control"), "no-store");
  }

  // Unbound D1 -> 200 { available: false }, no-store, nothing cached
  const unboundRes = await app.request(
    "https://xworktech.com/docs/_api/page-stats?path=/docs/foo/",
    {},
    {},
  );
  assert.equal(unboundRes.status, 200);
  assert.equal(unboundRes.headers.get("cache-control"), "no-store");
  assert.deepEqual(await unboundRes.json(), { available: false });
  assert.equal(store.size, 0);

  // D1 throws -> 200 { available: false }, no-store, nothing cached
  const failing = createMockD1({ failSelect: true });
  const failRes = await app.request(
    "https://xworktech.com/docs/_api/page-stats?path=/docs/foo/",
    {},
    { CONTENT_STATS_DB: failing.db },
  );
  assert.equal(failRes.status, 200);
  assert.equal(failRes.headers.get("cache-control"), "no-store");
  assert.deepEqual(await failRes.json(), { available: false });
  assert.equal(store.size, 0);
});

test("recordEdgeAiRead increments daily and totals tables, supports batch and sequential fallback, and swallows errors", async () => {
  const fixedNow = () => new Date("2026-12-31T08:15:30.000Z");

  // With D1 batch
  const batched = createMockD1({ withBatch: true });
  batched.totals.set("/docs/a/", {
    path: "/docs/a/",
    human_total: 10,
    bot_total: 2,
    ai_bot_total: 1,
    crawler_total: 1,
    breakdown_json: "{}",
    since_date: "2026-10-01",
    updated_at: "2026-12-30T00:00:00Z",
  });
  const ctx1 = createWaitUntilCtx();
  recordEdgeAiRead({ CONTENT_STATS_DB: batched.db }, ctx1.ctx, "/docs/a", "edge_ai_md", fixedNow);
  recordEdgeAiRead({ CONTENT_STATS_DB: batched.db }, ctx1.ctx, "/docs/a/", "edge_ai_md", fixedNow);
  recordEdgeAiRead({ CONTENT_STATS_DB: batched.db }, ctx1.ctx, "/docs/en/a/", "edge_mcp", fixedNow);
  await ctx1.flush();

  assert.equal(batched.getBatchCalls(), 3);
  assert.equal(batched.daily.get("/docs/a/|2026-12-31|edge_ai_md")?.views, 2);
  assert.equal(batched.daily.get("/docs/en/a/|2026-12-31|edge_mcp")?.views, 1);

  const zhTotals = batched.totals.get("/docs/a/");
  assert.equal(zhTotals?.human_total, 10);
  assert.equal(zhTotals?.ai_bot_total, 3);
  assert.equal(zhTotals?.bot_total, 4);
  assert.equal(zhTotals?.crawler_total, 1);
  assert.equal(zhTotals?.since_date, "2026-10-01"); // earlier since_date preserved

  const enTotals = batched.totals.get("/docs/en/a/");
  assert.equal(enTotals?.human_total, 0);
  assert.equal(enTotals?.ai_bot_total, 1);
  assert.equal(enTotals?.bot_total, 1);
  assert.equal(enTotals?.since_date, "2026-12-31");

  // Without batch (sequential run fallback)
  const seq = createMockD1({ withBatch: false });
  const ctx2 = createWaitUntilCtx();
  recordEdgeAiRead({ CONTENT_STATS_DB: seq.db }, ctx2.ctx, "/blogs/post", "edge_mcp", fixedNow);
  await ctx2.flush();
  assert.equal(seq.daily.get("/blogs/post/|2026-12-31|edge_mcp")?.views, 1);
  assert.equal(seq.totals.get("/blogs/post/")?.ai_bot_total, 1);

  // Error swallowing (both async rejection and sync throw)
  const asyncFail = createMockD1({ failWrite: true });
  const ctx3 = createWaitUntilCtx();
  assert.doesNotThrow(() => recordEdgeAiRead({ CONTENT_STATS_DB: asyncFail.db }, ctx3.ctx, "/docs/a/", "edge_ai_md", fixedNow));
  await assert.doesNotReject(() => ctx3.flush());

  const syncFail = createMockD1({ withBatch: false, syncThrowWrite: true });
  const ctx4 = createWaitUntilCtx();
  assert.doesNotThrow(() => recordEdgeAiRead({ CONTENT_STATS_DB: syncFail.db }, ctx4.ctx, "/docs/a/", "edge_ai_md", fixedNow));
  await assert.doesNotReject(() => ctx4.flush());

  // Safe no-op when unbound or invalid path
  const ctx5 = createWaitUntilCtx();
  recordEdgeAiRead({}, ctx5.ctx, "/docs/a/", "edge_ai_md", fixedNow);
  recordEdgeAiRead({ CONTENT_STATS_DB: batched.db }, ctx5.ctx, "/about/", "edge_ai_md", fixedNow);
  assert.equal(ctx5.count(), 0);
});

test("markdown negotiation and MCP read_article record edge AI/MCP reads via waitUntil without blocking on D1 failure", async () => {
  const fixedNow = () => new Date("2026-12-31T09:00:00.000Z");
  const { cache } = createMemoryCache();
  const mock = createMockD1();
  const app = createApp({
    cache,
    now: fixedNow,
    fetchFn: async (input) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/docs/xworkmate/overview/index.md")) {
        return new Response("# Overview\n", {
          status: 200,
          headers: { "Content-Type": "text/markdown; charset=utf-8" },
        });
      }
      if (url.endsWith("/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/index.md")) {
        return new Response("# Google 70 Tips\n", {
          status: 200,
          headers: { "Content-Type": "text/markdown; charset=utf-8" },
        });
      }
      if (url.endsWith("/docs/html-only")) {
        return new Response("<html><body>HTML</body></html>", {
          status: 200,
          headers: { "Content-Type": "text/html; charset=utf-8" },
        });
      }
      return new Response("Not Found", { status: 404 });
    },
  });

  const env = { CONTENT_STATS_DB: mock.db };

  // 1) Markdown MISS records edge_ai_md
  const c1 = createWaitUntilCtx();
  const mdMiss = await app.request(
    "https://xworktech.com/docs/xworkmate/overview/",
    { headers: { Accept: "text/markdown" } },
    env,
    c1.ctx,
  );
  await c1.flush();
  assert.equal(mdMiss.status, 200);
  assert.equal(mdMiss.headers.get("x-cache-status"), "MISS");
  assert.equal(mock.daily.get("/docs/xworkmate/overview/|2026-12-31|edge_ai_md")?.views, 1);

  // 2) Markdown HIT also records edge_ai_md
  const c2 = createWaitUntilCtx();
  const mdHit = await app.request(
    "https://xworktech.com/docs/xworkmate/overview/",
    { headers: { Accept: "text/markdown" } },
    env,
    c2.ctx,
  );
  await c2.flush();
  assert.equal(mdHit.status, 200);
  assert.equal(mdHit.headers.get("x-cache-status"), "HIT");
  assert.equal(mock.daily.get("/docs/xworkmate/overview/|2026-12-31|edge_ai_md")?.views, 2);

  // 3) HEAD markdown does NOT record
  const c3 = createWaitUntilCtx();
  const mdHead = await app.request(
    "https://xworktech.com/docs/xworkmate/overview/",
    { method: "HEAD", headers: { Accept: "text/markdown" } },
    env,
    c3.ctx,
  );
  await c3.flush();
  assert.equal(mdHead.status, 200);
  assert.equal(mock.daily.get("/docs/xworkmate/overview/|2026-12-31|edge_ai_md")?.views, 2);

  // 4) Normal HTML request does NOT record
  const c4 = createWaitUntilCtx();
  const htmlRes = await app.request("https://xworktech.com/docs/html-only", {}, env, c4.ctx);
  await c4.flush();
  assert.equal(htmlRes.status, 200);
  assert.equal(mock.daily.get("/docs/html-only/|2026-12-31|edge_ai_md"), undefined);

  // 5) MCP read_article records edge_mcp (resolving legacy redirect to canonical path)
  const c5 = createWaitUntilCtx();
  const mcpRes = await app.request(
    "https://xworktech.com/mcp",
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "tools/call",
        params: { name: "read_article", arguments: { path: "/ebooks/google-2026-70-tips/" } },
      }),
    },
    env,
    c5.ctx,
  );
  await c5.flush();
  assert.equal(mcpRes.status, 200);
  assert.equal(
    mock.daily.get("/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/|2026-12-31|edge_mcp")?.views,
    1,
  );

  // 6) MCP read_article 404 does NOT record
  const c6 = createWaitUntilCtx();
  await app.request(
    "https://xworktech.com/mcp",
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 2,
        method: "tools/call",
        params: { name: "read_article", arguments: { path: "/docs/missing-article/" } },
      }),
    },
    env,
    c6.ctx,
  );
  await c6.flush();
  assert.equal(mock.daily.get("/docs/missing-article/|2026-12-31|edge_mcp"), undefined);

  // 7) Failing D1 write still serves 200 markdown and MCP responses cleanly
  const failingDb = createMockD1({ failWrite: true });
  const c7 = createWaitUntilCtx();
  const mdFailDb = await app.request(
    "https://xworktech.com/docs/xworkmate/overview/",
    { headers: { Accept: "text/markdown" } },
    { CONTENT_STATS_DB: failingDb.db },
    c7.ctx,
  );
  await c7.flush();
  assert.equal(mdFailDb.status, 200);
});
