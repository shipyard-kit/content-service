import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import test from "node:test";
import { createApp } from "../src/index.ts";
import {
  AD_TIER_COOKIE_MAX_AGE_SEC,
  AD_TIER_COOKIE_NAME,
  ADS_CONFIG_CACHE_CONTROL,
  DEFAULT_ADS_CONFIG_ORIGIN,
  sanitizeAdReturnTo,
  signAdTierToken,
  verifyAdTierToken,
  type AdsProviderConfig,
} from "../src/ads.ts";

function createMemoryCache(): Cache {
  const store = new Map<string, Response>();
  return {
    async match(req: RequestInfo | URL) {
      const key = typeof req === "string" ? req : req instanceof URL ? req.toString() : req.url;
      const found = store.get(key);
      return found ? found.clone() : undefined;
    },
    async put(req: RequestInfo | URL, res: Response) {
      const key = typeof req === "string" ? req : req instanceof URL ? req.toString() : req.url;
      store.set(key, res.clone());
    },
    async delete(req: RequestInfo | URL) {
      const key = typeof req === "string" ? req : req instanceof URL ? req.toString() : req.url;
      return store.delete(key);
    },
  } as unknown as Cache;
}

const SAMPLE_CONFIG: AdsProviderConfig = {
  provider: "house",
  killSwitch: false,
  holdoutPercent: 10,
  ethicalAds: {
    publisherId: "xworktech",
    adType: "image",
    keywords: ["ai", "devops", "cloud"],
  },
  carbonAds: {
    serveId: "",
    placement: "",
  },
  adsense: {
    clientId: "",
    slotId: "",
  },
  houseAds: [
    {
      id: "xworkmate-workspace",
      enabled: true,
      title: "XWorkmate",
      description: "Cross-platform AI workspace.",
      ctaText: "Explore XWorkmate",
      href: "https://xworktech.com/products/xworkmate",
      imageUrl: "/marketing/xworkmate/desktop-overview.webp",
      tags: ["ai", "agent"],
    },
  ],
  adFreeCta: {
    enabled: true,
    text: "Subscribe for ad-free reading →",
    textZh: "订阅会员，享无广告阅读 →",
    href: "https://console.svc.plus/panel/subscription",
  },
  version: 2,
  updatedAt: "2027-01-01T00:00:00Z",
};

test("GET /blogs/_api/ads-config and /ebooks/_api/ads-config cache upstream config and serve HIT", async () => {
  const cache = createMemoryCache();
  const fetchedUrls: string[] = [];
  const fetchFn: typeof fetch = async (input) => {
    fetchedUrls.push(typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url);
    return new Response(JSON.stringify(SAMPLE_CONFIG), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  const app = createApp({ cache, fetchFn });

  for (const prefix of ["blogs", "ebooks"]) {
    const first = await app.fetch(new Request(`https://xworktech.com/${prefix}/_api/ads-config`), {});
    assert.equal(first.status, 200);
    assert.equal(first.headers.get("X-Cache-Status"), "MISS");
    assert.equal(first.headers.get("Cache-Control"), ADS_CONFIG_CACHE_CONTROL);
    assert.deepEqual(await first.json(), SAMPLE_CONFIG);

    const second = await app.fetch(new Request(`https://xworktech.com/${prefix}/_api/ads-config`), {});
    assert.equal(second.status, 200);
    assert.equal(second.headers.get("X-Cache-Status"), "HIT");
    assert.deepEqual(await second.json(), SAMPLE_CONFIG);

    const headRes = await app.fetch(new Request(`https://xworktech.com/${prefix}/_api/ads-config`, { method: "HEAD" }), {});
    assert.equal(headRes.status, 200);
    assert.equal(headRes.headers.get("X-Cache-Status"), "HIT");
    assert.equal(await headRes.text(), "");

    const optRes = await app.fetch(new Request(`https://xworktech.com/${prefix}/_api/ads-config`, { method: "OPTIONS" }), {});
    assert.equal(optRes.status, 204);
    assert.equal(optRes.headers.get("Access-Control-Allow-Origin"), "*");
  }

  // Only 2 upstream fetches (1 per prefix), cached on subsequent hits.
  assert.deepEqual(fetchedUrls, [DEFAULT_ADS_CONFIG_ORIGIN, DEFAULT_ADS_CONFIG_ORIGIN]);
});

test("GET /blogs/_api/ads-config respects custom ADS_CONFIG_ORIGIN and normalizes killSwitch=true", async () => {
  const cache = createMemoryCache();
  let seenUrl = "";
  const fetchFn: typeof fetch = async (input) => {
    seenUrl = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    return new Response(JSON.stringify({ ...SAMPLE_CONFIG, provider: "ethicalads", killSwitch: true }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  const app = createApp({ cache, fetchFn });

  const res = await app.fetch(new Request("https://xworktech.com/blogs/_api/ads-config"), {
    ADS_CONFIG_ORIGIN: "https://accounts.internal.svc.plus/api/public/ads-config",
  });
  assert.equal(seenUrl, "https://accounts.internal.svc.plus/api/public/ads-config");
  assert.equal(res.status, 200);
  const body = (await res.json()) as AdsProviderConfig;
  assert.equal(body.provider, "off");
  assert.equal(body.killSwitch, true);
});

test("GET /blogs/_api/ads-config fails closed on upstream error or invalid JSON without caching", async () => {
  const cache = createMemoryCache();
  let calls = 0;
  const fetchFn: typeof fetch = async () => {
    calls += 1;
    if (calls === 1) {
      throw new Error("network unreachable");
    }
    if (calls === 2) {
      return new Response("not-json", { status: 200 });
    }
    if (calls === 3) {
      return new Response(JSON.stringify({ provider: "bogus", killSwitch: false }), { status: 200 });
    }
    return new Response("upstream error", { status: 502 });
  };
  const app = createApp({ cache, fetchFn });

  for (let i = 0; i < 4; i += 1) {
    const res = await app.fetch(new Request("https://xworktech.com/blogs/_api/ads-config"), {});
    assert.equal(res.status, 200);
    assert.equal(res.headers.get("Cache-Control"), "no-store");
    assert.deepEqual(await res.json(), { provider: "off", killSwitch: true, available: false });
  }
  assert.equal(calls, 4);
});

test("/docs/_api/ads-config ALWAYS returns 404 (never served on docs)", async () => {
  let upstreamCalls = 0;
  const fetchFn: typeof fetch = async () => {
    upstreamCalls += 1;
    return new Response(JSON.stringify(SAMPLE_CONFIG), { status: 200 });
  };
  const app = createApp({ cache: null, fetchFn });

  const res = await app.fetch(new Request("https://xworktech.com/docs/_api/ads-config"), {
    AD_TIER_SIGNING_SECRET: "test-secret",
  });
  assert.equal(res.status, 404);
  assert.equal(upstreamCalls, 0);
});

test("GET /docs/_api/ad-tier/sync and /docs/_api/ad-tier/clear bridge account tier on /docs/ safely", async () => {
  const secret = "test-tier-bridge-key";
  const nowSec = 1800000000;
  const app = createApp({ now: () => new Date(nowSec * 1000) });

  const paidToken = await signAdTierToken("paid", nowSec + 60, secret);
  const syncRes = await app.fetch(
    new Request(
      `https://xworktech.com/docs/_api/ad-tier/sync?token=${encodeURIComponent(paidToken)}&return_to=${encodeURIComponent("/docs/xworkmate/getting-started/?lang=en#install")}`,
    ),
    { AD_TIER_SIGNING_SECRET: secret },
  );
  assert.equal(syncRes.status, 302);
  assert.equal(syncRes.headers.get("Location"), "/docs/xworkmate/getting-started/?lang=en#install");
  assert.equal(syncRes.headers.get("Cache-Control"), "no-store");

  const setCookie = syncRes.headers.get("Set-Cookie") ?? "";
  assert.ok(setCookie.startsWith(`${AD_TIER_COOKIE_NAME}=`));
  assert.equal(setCookie.toLowerCase().includes("session"), false);
  const cookieVal = setCookie.slice(`${AD_TIER_COOKIE_NAME}=`.length).split(";")[0];
  assert.deepEqual(await verifyAdTierToken(cookieVal, secret, nowSec), {
    tier: "paid",
    exp: nowSec + AD_TIER_COOKIE_MAX_AGE_SEC,
  });

  // Fallback to /docs/ when return_to is omitted or invalid on /docs/_api/ad-tier/sync
  const badReturnRes = await app.fetch(
    new Request(
      `https://xworktech.com/docs/_api/ad-tier/sync?token=${encodeURIComponent(paidToken)}&return_to=${encodeURIComponent("https://evil.com/docs/")}`,
    ),
    { AD_TIER_SIGNING_SECRET: secret },
  );
  assert.equal(badReturnRes.status, 302);
  assert.equal(badReturnRes.headers.get("Location"), "/docs/");

  // Clear endpoint expires cookie and returns to /docs/ path
  const clearRes = await app.fetch(
    new Request("https://xworktech.com/docs/_api/ad-tier/clear?return_to=%2Fdocs%2Fxconnect%2F"),
    {},
  );
  assert.equal(clearRes.status, 302);
  assert.equal(clearRes.headers.get("Location"), "/docs/xconnect/");
  assert.ok((clearRes.headers.get("Set-Cookie") ?? "").startsWith("xw_ad_tier=;"));
  assert.ok((clearRes.headers.get("Set-Cookie") ?? "").includes("Max-Age=0"));
});

test("signAdTierToken matches Node crypto HMAC-SHA256 byte-for-byte", async () => {
  const secret = "shared-portal-worker-secret-2027";
  const exp = 1800000060;
  const token = await signAdTierToken("paid", exp, secret);
  const expectedSig = createHmac("sha256", secret).update(`paid.${exp}`).digest("hex");
  assert.equal(token, `paid.${exp}.${expectedSig}`);

  const verified = await verifyAdTierToken(token, secret, exp - 10);
  assert.deepEqual(verified, { tier: "paid", exp });
});

test("GET /{blogs,ebooks}/_api/ad-tier/sync verifies HMAC, sets xw_ad_tier cookie (no 'session'), and redirects", async () => {
  const secret = "super-secret-hmac-key";
  const nowSec = 1800000000;
  const app = createApp({ now: () => new Date(nowSec * 1000) });

  // Paid tier -> mints 24h xw_ad_tier cookie
  const paidToken = await signAdTierToken("paid", nowSec + 60, secret);
  const paidRes = await app.fetch(
    new Request(
      `https://xworktech.com/blogs/_api/ad-tier/sync?token=${encodeURIComponent(paidToken)}&return_to=${encodeURIComponent("/blogs/05-data-ai/demo/?ref=1#top")}`,
    ),
    { AD_TIER_SIGNING_SECRET: secret },
  );
  assert.equal(paidRes.status, 302);
  assert.equal(paidRes.headers.get("Location"), "/blogs/05-data-ai/demo/?ref=1#top");
  assert.equal(paidRes.headers.get("Cache-Control"), "no-store");

  const setCookie = paidRes.headers.get("Set-Cookie") ?? "";
  assert.ok(setCookie.startsWith(`${AD_TIER_COOKIE_NAME}=`), `expected cookie to start with ${AD_TIER_COOKIE_NAME}=`);
  assert.equal(AD_TIER_COOKIE_NAME.toLowerCase().includes("session"), false);
  assert.equal(setCookie.toLowerCase().includes("session"), false);
  assert.ok(setCookie.includes("Path=/"));
  assert.ok(setCookie.includes(`Max-Age=${AD_TIER_COOKIE_MAX_AGE_SEC}`));
  assert.ok(setCookie.includes("Secure"));
  assert.ok(setCookie.includes("SameSite=Lax"));
  // Must NOT be HttpOnly so client sidebar-ads.js can read document.cookie without extra network calls.
  assert.equal(setCookie.toLowerCase().includes("httponly"), false);

  const cookieVal = setCookie.slice(`${AD_TIER_COOKIE_NAME}=`.length).split(";")[0];
  const mintedVerified = await verifyAdTierToken(cookieVal, secret, nowSec);
  assert.deepEqual(mintedVerified, { tier: "paid", exp: nowSec + AD_TIER_COOKIE_MAX_AGE_SEC });

  // Free tier on /ebooks/_api/ad-tier/sync
  const freeToken = await signAdTierToken("free", nowSec + 60, secret);
  const freeRes = await app.fetch(
    new Request(
      `https://xworktech.com/ebooks/_api/ad-tier/sync?token=${encodeURIComponent(freeToken)}&return_to=${encodeURIComponent("/ebooks/it-history/ch-01/")}`,
    ),
    { AD_TIER_SIGNING_SECRET: secret },
  );
  assert.equal(freeRes.status, 302);
  assert.equal(freeRes.headers.get("Location"), "/ebooks/it-history/ch-01/");
  const freeCookieVal = (freeRes.headers.get("Set-Cookie") ?? "").slice(`${AD_TIER_COOKIE_NAME}=`.length).split(";")[0];
  assert.deepEqual(await verifyAdTierToken(freeCookieVal, secret, nowSec), {
    tier: "free",
    exp: nowSec + AD_TIER_COOKIE_MAX_AGE_SEC,
  });

  // Guest tier clears cookie
  const guestToken = await signAdTierToken("guest", nowSec + 60, secret);
  const guestRes = await app.fetch(
    new Request(
      `https://xworktech.com/blogs/_api/ad-tier/sync?token=${encodeURIComponent(guestToken)}&return_to=${encodeURIComponent("/blogs/05-data-ai/demo/")}`,
    ),
    { AD_TIER_SIGNING_SECRET: secret },
  );
  assert.equal(guestRes.status, 302);
  assert.ok((guestRes.headers.get("Set-Cookie") ?? "").includes("xw_ad_tier=;"));
  assert.ok((guestRes.headers.get("Set-Cookie") ?? "").includes("Max-Age=0"));
});

test("GET /blogs/_api/ad-tier/sync rejects invalid, tampered, expired, or unsigned tokens without setting cookie", async () => {
  const secret = "super-secret-hmac-key";
  const nowSec = 1800000000;
  const app = createApp({ now: () => new Date(nowSec * 1000) });

  const validPaid = await signAdTierToken("paid", nowSec + 60, secret);
  const expiredPaid = await signAdTierToken("paid", nowSec - 1, secret);
  const wrongSecret = await signAdTierToken("paid", nowSec + 60, "wrong-secret");
  const tamperedTier = validPaid.replace(/^paid\./, "free.");
  const upperHex = `${validPaid.slice(0, -64)}${validPaid.slice(-64).toUpperCase()}`;

  for (const [label, token, env] of [
    ["expired", expiredPaid, { AD_TIER_SIGNING_SECRET: secret }],
    ["wrong secret", wrongSecret, { AD_TIER_SIGNING_SECRET: secret }],
    ["tampered tier", tamperedTier, { AD_TIER_SIGNING_SECRET: secret }],
    ["uppercase hex", upperHex, { AD_TIER_SIGNING_SECRET: secret }],
    ["missing token", "", { AD_TIER_SIGNING_SECRET: secret }],
    ["missing secret", validPaid, {}],
  ] as const) {
    const res = await app.fetch(
      new Request(
        `https://xworktech.com/blogs/_api/ad-tier/sync?token=${encodeURIComponent(token)}&return_to=${encodeURIComponent("/blogs/post-1/")}`,
      ),
      env,
    );
    assert.equal(res.status, 302, label);
    assert.equal(res.headers.get("Location"), "/blogs/post-1/", label);
    assert.equal(res.headers.get("Set-Cookie"), null, `${label} must not set cookie`);
  }
});

test("ad-tier/sync and ad-tier/clear accept safe xworktech.com relative paths (/, /products/*, /docs/*, /blogs/*, /ebooks/*) and block open redirects", async () => {
  const secret = "test-tier-bridge-key";
  const nowSec = 1800000000;
  const app = createApp({ now: () => new Date(nowSec * 1000) });
  const token = await signAdTierToken("paid", nowSec + 60, secret);

  // Valid relative paths across full xworktech.com origin are allowed
  assert.equal(sanitizeAdReturnTo("/", "/docs/"), "/");
  assert.equal(sanitizeAdReturnTo("/products/xworkmate?tab=pricing#top", "/docs/"), "/products/xworkmate?tab=pricing#top");
  assert.equal(sanitizeAdReturnTo("/docs/getting-started/", "/blogs/"), "/docs/getting-started/");
  assert.equal(sanitizeAdReturnTo("/docs", "/docs/"), "/docs/");

  // Full-site sync via /docs/_api/ad-tier/sync redirects cleanly back to / and /products/xworkmate with Path=/ cookie
  for (const validTarget of ["/", "/products/xworkmate"]) {
    const syncOk = await app.fetch(
      new Request(
        `https://xworktech.com/docs/_api/ad-tier/sync?token=${encodeURIComponent(token)}&return_to=${encodeURIComponent(validTarget)}`,
      ),
      { AD_TIER_SIGNING_SECRET: secret },
    );
    assert.equal(syncOk.status, 302);
    assert.equal(syncOk.headers.get("Location"), validTarget);
    const cookie = syncOk.headers.get("Set-Cookie") ?? "";
    assert.ok(cookie.startsWith(`${AD_TIER_COOKIE_NAME}=`));
    assert.ok(cookie.includes("Path=/"));
    assert.ok(cookie.includes(`Max-Age=${AD_TIER_COOKIE_MAX_AGE_SEC}`));
    assert.ok(cookie.includes("Secure"));
    assert.ok(cookie.includes("SameSite=Lax"));

    const clearOk = await app.fetch(
      new Request(`https://xworktech.com/docs/_api/ad-tier/clear?return_to=${encodeURIComponent(validTarget)}`),
      {},
    );
    assert.equal(clearOk.status, 302);
    assert.equal(clearOk.headers.get("Location"), validTarget);
    assert.ok((clearOk.headers.get("Set-Cookie") ?? "").includes("Max-Age=0"));
  }

  const maliciousTargets = [
    "https://evil.com/blogs/phish",
    "https://evil.com",
    "http://xworktech.com/blogs/foo",
    "//evil.com",
    "//evil.com/blogs/foo",
    "/\\evil",
    "/\\evil.com/blogs/foo",
    "/blogs/../../panel/secret/",
    "/blogs/%2e%2e/%2e%2e/panel/secret/",
    "/docs/../../panel/secret/",
    "/%2e%2e/secret",
    "javascript:alert(1)",
    "/blogs/foo\r\nSet-Cookie: evil=1",
  ];

  for (const target of maliciousTargets) {
    assert.equal(sanitizeAdReturnTo(target, "/blogs/"), "/blogs/", `sanitizeAdReturnTo should block: ${target}`);

    const syncRes = await app.fetch(
      new Request(
        `https://xworktech.com/blogs/_api/ad-tier/sync?token=${encodeURIComponent(token)}&return_to=${encodeURIComponent(target)}`,
      ),
      { AD_TIER_SIGNING_SECRET: secret },
    );
    assert.equal(syncRes.status, 302);
    assert.equal(syncRes.headers.get("Location"), "/blogs/");

    const clearRes = await app.fetch(
      new Request(`https://xworktech.com/ebooks/_api/ad-tier/clear?return_to=${encodeURIComponent(target)}`),
      {},
    );
    assert.equal(clearRes.status, 302);
    assert.equal(clearRes.headers.get("Location"), "/ebooks/");
  }
});

test("GET /{blogs,ebooks}/_api/ad-tier/clear expires xw_ad_tier cookie and redirects safely", async () => {
  const app = createApp();
  const res = await app.fetch(
    new Request("https://xworktech.com/blogs/_api/ad-tier/clear?return_to=%2Fblogs%2F05-data-ai%2Fdemo%2F"),
    {},
  );
  assert.equal(res.status, 302);
  assert.equal(res.headers.get("Location"), "/blogs/05-data-ai/demo/");
  assert.equal(res.headers.get("Cache-Control"), "no-store");
  const cookie = res.headers.get("Set-Cookie") ?? "";
  assert.ok(cookie.startsWith("xw_ad_tier=;"));
  assert.ok(cookie.includes("Max-Age=0"));
  assert.ok(cookie.includes("Path=/"));
  assert.ok(cookie.includes("Secure"));
  assert.ok(cookie.includes("SameSite=Lax"));
});
