import assert from "node:assert/strict";
import test from "node:test";
import { createApp } from "../src/index.ts";

test("GET /healthz and /readyz return worker metadata", async () => {
  const app = createApp({ cache: null });

  const healthRes = await app.request("https://content-service-edge.example/healthz");
  assert.equal(healthRes.status, 200);
  const healthBody = (await healthRes.json()) as { status: string; runtime: string; mode: string; pagesOrigin: string };
  assert.equal(healthBody.status, "ok");
  assert.equal(healthBody.runtime, "cloudflare-worker");
  assert.equal(healthBody.mode, "static-pages-only");
  assert.equal(healthBody.pagesOrigin, "https://xworktech-content-pages.pages.dev");

  const readyRes = await app.request("https://content-service-edge.example/readyz");
  assert.equal(readyRes.status, 200);
});

test("GET /blog and /blog/* return 301 redirects to /blogs/ and /blogs/*", async () => {
  const app = createApp({ cache: null });

  const rootRedirect = await app.request("https://xworktech.com/blog?utm_source=test");
  assert.equal(rootRedirect.status, 301);
  assert.equal(rootRedirect.headers.get("location"), "/blogs/?utm_source=test");

  const slugRedirect = await app.request("https://xworktech.com/blog/hello-world/?lang=zh");
  assert.equal(slugRedirect.status, 301);
  assert.equal(slugRedirect.headers.get("location"), "/blogs/hello-world/?lang=zh");
});

test("GET /docs/ebooks and /docs/ebooks/* return 301 redirects to /ebooks/", async () => {
  const app = createApp({ cache: null });

  const rootRedirect = await app.request("https://console.svc.plus/docs/ebooks");
  assert.equal(rootRedirect.status, 301);
  assert.equal(rootRedirect.headers.get("location"), "/ebooks/");
  assert.equal(rootRedirect.headers.get("x-content-edge"), "cf-worker-redirect");

  const subRedirect = await app.request("https://xworktech.com/docs/ebooks/foo?ref=1");
  assert.equal(subRedirect.status, 301);
  assert.equal(subRedirect.headers.get("location"), "/ebooks/?ref=1");
});

test("GET /docs/*, /blogs/*, and /ebooks/* serve static HTML from Cloudflare Pages", async () => {
  const seenUrls: string[] = [];
  const app = createApp({
    cache: null,
    fetchFn: async (input) => {
      const url = typeof input === "string" ? input : input.toString();
      seenUrls.push(url);
      return new Response("<!doctype html><html><body><h1>Edge Page</h1></body></html>", {
        status: 200,
        headers: { "content-type": "text/html; charset=utf-8" },
      });
    },
  });

  const docRes = await app.request("https://xworktech.com/docs/03-rag-server/usage/cli/", {
    headers: { "X-Forwarded-Host": "xworktech.com" },
  });
  assert.equal(docRes.status, 200);
  assert.equal(docRes.headers.get("x-content-edge"), "cf-worker-pages");
  assert.ok(docRes.headers.get("cache-control")?.includes("s-maxage=300"));
  assert.match(await docRes.text(), /Edge Page/);

  const blogRes = await app.request("https://xworktech.com/blogs/launch-edge");
  assert.equal(blogRes.status, 200);
  assert.equal(blogRes.headers.get("x-content-edge"), "cf-worker-pages");

  const ebooksRes = await app.request("https://xworktech.com/ebooks/");
  assert.equal(ebooksRes.status, 200);
  assert.equal(ebooksRes.headers.get("x-content-edge"), "cf-worker-pages");

  const ebooksNoSlash = await app.request("https://console.svc.plus/ebooks");
  assert.equal(ebooksNoSlash.status, 200);

  assert.deepEqual(seenUrls, [
    "https://xworktech-content-pages.pages.dev/docs/03-rag-server/usage/cli",
    "https://xworktech-content-pages.pages.dev/blogs/launch-edge",
    "https://xworktech-content-pages.pages.dev/ebooks",
    "https://xworktech-content-pages.pages.dev/ebooks",
  ]);
});

test("HEAD /docs returns 200 with empty body", async () => {
  const app = createApp({
    cache: null,
    fetchFn: async () =>
      new Response("<html><body>Docs</body></html>", {
        status: 200,
        headers: { "content-type": "text/html; charset=utf-8" },
      }),
  });

  const res = await app.request("https://xworktech.com/docs", { method: "HEAD" });
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("x-content-edge"), "cf-worker-pages");
  assert.equal(await res.text(), "");
});

test("Pages 404 returns static 404 HTML and fetch failure returns 504 with no Go fallback header", async () => {
  const app404 = createApp({
    cache: null,
    fetchFn: async () => new Response("Not found", { status: 404, headers: { "content-type": "text/html" } }),
  });

  const missRes = await app404.request("https://xworktech.com/docs/new-unbuilt-page");
  assert.equal(missRes.status, 404);
  assert.equal(missRes.headers.get("x-content-edge"), "cf-worker-pages");
  assert.equal(missRes.headers.get("x-content-fallback"), null);
  assert.match(await missRes.text(), /404 — Page not found/);

  const appErr = createApp({
    cache: null,
    fetchFn: async () => {
      throw new Error("network timeout");
    },
  });

  const errRes = await appErr.request("https://xworktech.com/blogs/some-post");
  assert.equal(errRes.status, 504);
  assert.equal(errRes.headers.get("x-content-edge"), "cf-worker-error");
  assert.equal(errRes.headers.get("x-content-fallback"), null);
});

test("assets keep Pages MIME type without fallback header", async () => {
  const assets = [
    ["/blogs/css/site.0123456789abcdef.css", "text/css; charset=utf-8", "max-age=86400"],
    ["/blogs/js/search.0123456789abcdef.mjs", "application/javascript", "max-age=86400"],
    ["/blogs/offline-search-index.zh.0123456789abcdef.json", "application/json", "max-age=86400"],
    ["/blogs/llms.txt", "text/plain", "max-age=60,"],
    ["/blogs/a/index.md", "text/markdown; charset=utf-8", "max-age=60,"],
    ["/ebooks/index.md", "text/markdown; charset=utf-8", "max-age=60,"],
    ["/blogs/index.xml", "application/xml", "max-age=60,"],
    ["/blogs/media/diagram.png", "image/png", "max-age=60,"],
    ["/docs/media/logo.svg", "image/svg+xml", "max-age=60,"],
    ["/docs/css/site.css", "text/css", "max-age=60,"],
    ["/blogs/webfonts/regular.woff2", "font/woff2", "max-age=60,"],
  ] as const;

  for (const [path, mime, maxAge] of assets) {
    const app = createApp({
      cache: null,
      fetchFn: async (input, options) => {
        assert.equal(new URL(String(input)).pathname, path);
        assert.equal(new Headers(options?.headers).get("accept"), "*/*");
        return new Response("asset body", { headers: { "Content-Type": mime } });
      },
    });
    for (const method of ["GET", "HEAD"]) {
      const response = await app.request(`https://xworktech.com${path}`, { method });
      assert.equal(response.status, 200);
      assert.equal(response.headers.get("Content-Type"), mime);
      assert.equal(response.headers.get("X-Content-Edge"), "cf-worker-pages");
      assert.equal(response.headers.get("X-Content-Fallback"), null);
      assert.ok(response.headers.get("Cache-Control")?.includes(maxAge));
      assert.equal(await response.text(), method === "HEAD" ? "" : "asset body");
    }
  }
});

test("asset failures preserve status without fallback header", async () => {
  for (const status of [404, 429, 503]) {
    const app = createApp({ cache: null, fetchFn: async () => new Response("Unavailable", { status }) });
    const response = await app.request("https://console.svc.plus/blogs/search/index.json");
    assert.equal(response.status, status);
    assert.equal(response.headers.get("X-Content-Fallback"), null);
  }
  const app = createApp({ cache: null, fetchFn: async () => { throw new Error("aborted"); } });
  const response = await app.request("https://console.svc.plus/docs/image.png");
  assert.equal(response.status, 504);
  assert.equal(response.headers.get("X-Content-Fallback"), null);
});

test("Pages HTML 5xx returns 502 error for Fluxgate direct-Pages failover", async () => {
  for (const status of [403, 429, 500, 503]) {
    const app = createApp({ cache: null, fetchFn: async () => new Response("Unavailable", { status }) });
    const response = await app.request("https://console.svc.plus/blogs/post");
    assert.equal(response.status, status >= 500 ? 502 : status);
    assert.equal(response.headers.get("X-Content-Edge"), "cf-worker-error");
    assert.equal(response.headers.get("X-Content-Fallback"), null);
  }
});

test("Pages legacy redirects stay on the reader's host and keep the query", async () => {
  const app = createApp({
    cache: null,
    fetchFn: async () => new Response(null, {
      status: 301,
      headers: { Location: "https://xworktech-content-pages.pages.dev/blogs/en/launch/" },
    }),
  });
  const response = await app.request("https://xworktech.com/blogs/launch.en?ref=archive");
  assert.equal(response.status, 301);
  assert.equal(response.headers.get("Location"), "/blogs/en/launch/?ref=archive");
});

test("ordinary Pages directory redirects preserve the 200 on slashless links", async () => {
  const app = createApp({
    cache: null,
    fetchFn: async (input) => String(input).endsWith("/docs")
      ? new Response(null, { status: 308, headers: { Location: "/docs/" } })
      : new Response("<h1>Docs</h1>", { headers: { "Content-Type": "text/html" } }),
  });
  const response = await app.request("https://xworktech.com/docs");
  assert.equal(response.status, 200);
  assert.equal(await response.text(), "<h1>Docs</h1>");
});

test("unmatched paths return clean 404 without Go origin fallback", async () => {
  const app = createApp({ cache: null });
  const res = await app.request("https://xworktech.com/unknown/path");
  assert.equal(res.status, 404);
  assert.equal(res.headers.get("X-Content-Edge"), "cf-worker-not-found");
  assert.equal(res.headers.get("X-Content-Fallback"), null);
});
