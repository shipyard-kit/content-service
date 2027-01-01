import assert from "node:assert/strict";
import test from "node:test";
import { createApp } from "../src/index.ts";
import type { PageStatsD1Database, PageStatsD1Statement } from "../src/page-stats.ts";

function createAppStatsMockD1(fail = false) {
  const rows = [
    {
      app_id: "xconnect",
      total: 124,
      direct_total: 84,
      store_total: 40,
      breakdown_json: JSON.stringify({
        cfDirect: 32,
        cnDirect: 8,
        githubReleases: 44,
        appStore: 40,
        googlePlay: 0,
        msStore: 0,
      }),
      since_date: "2026-12-03",
      updated_at: "2027-01-01T00:00:00Z",
    },
    {
      app_id: "xworkmate",
      total: 320,
      direct_total: 320,
      store_total: 0,
      breakdown_json: JSON.stringify({
        cfDirect: 0,
        cnDirect: 0,
        githubReleases: 320,
        appStore: 0,
        googlePlay: 0,
        msStore: 0,
      }),
      since_date: "",
      updated_at: "2027-01-01T00:00:00Z",
    },
  ];

  const makeStmt = (sql: string, args: unknown[] = []): PageStatsD1Statement => ({
    bind(...values: unknown[]) {
      return makeStmt(sql, values);
    },
    async first<T = Record<string, unknown>>() {
      if (fail) throw new Error("D1 boom");
      const id = args[0] as string;
      const found = rows.find((r) => r.app_id === id) ?? null;
      return found as T | null;
    },
    async all<T = Record<string, unknown>>() {
      if (fail) throw new Error("D1 boom");
      return { results: rows as T[] };
    },
    async run() {
      return { success: true };
    },
  });

  const db: PageStatsD1Database = {
    prepare(sql: string) {
      return makeStmt(sql);
    },
  };
  return db;
}

test("GET /docs/_api/app-stats returns all apps, normalizes aliases, and degrades cleanly", async () => {
  const app = createApp({ cache: null });
  const env = { CONTENT_STATS_DB: createAppStatsMockD1() };

  const allRes = await app.request("https://xworktech.com/docs/_api/app-stats", {}, env);
  assert.equal(allRes.status, 200);
  assert.equal(allRes.headers.get("access-control-allow-origin"), "*");
  const allJson = (await allRes.json()) as {
    available: boolean;
    apps: Record<string, { total: number; direct: number; store: number; breakdown: { githubReleases: number } }>;
  };
  assert.equal(allJson.available, true);
  assert.equal(allJson.apps.xconnect.total, 124);
  assert.equal(allJson.apps.xconnect.direct, 84);
  assert.equal(allJson.apps.xconnect.store, 40);
  assert.equal(allJson.apps.xworkmate.breakdown.githubReleases, 320);

  // Alias normalization: xconnect-app -> xconnect
  const oneRes = await app.request("https://xworktech.com/blogs/_api/app-stats?app=xconnect-app", {}, env);
  assert.equal(oneRes.status, 200);
  const oneJson = (await oneRes.json()) as { available: boolean; app: { appId: string; total: number } };
  assert.equal(oneJson.available, true);
  assert.equal(oneJson.app.appId, "xconnect");
  assert.equal(oneJson.app.total, 124);

  // Unknown valid app returns zeros
  const missingRes = await app.request("https://xworktech.com/ebooks/_api/app-stats?app=xconnect-one", {}, env);
  assert.equal(missingRes.status, 200);
  const missingJson = (await missingRes.json()) as { available: boolean; app: { appId: string; total: number } };
  assert.equal(missingJson.available, true);
  assert.equal(missingJson.app.appId, "xconnect-one");
  assert.equal(missingJson.app.total, 0);

  // Invalid app id returns 400
  const badRes = await app.request("https://xworktech.com/docs/_api/app-stats?app=../evil", {}, env);
  assert.equal(badRes.status, 400);

  // Unbound D1 / failure returns available: false
  const unboundRes = await app.request("https://xworktech.com/docs/_api/app-stats", {}, {});
  assert.equal(unboundRes.status, 200);
  assert.deepEqual(await unboundRes.json(), { available: false, apps: {} });

  const failRes = await app.request("https://xworktech.com/docs/_api/app-stats", {}, {
    CONTENT_STATS_DB: createAppStatsMockD1(true),
  });
  assert.equal(failRes.status, 200);
  assert.deepEqual(await failRes.json(), { available: false, apps: {} });
});
