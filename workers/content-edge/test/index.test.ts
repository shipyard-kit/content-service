import assert from "node:assert/strict";
import test from "node:test";
import { createApp, estimateMarkdownTokens, prefersMarkdown } from "../src/index.ts";

function createMemoryCache(): { cache: Cache; keys: string[] } {
  const store = new Map<string, { status: number; headers: [string, string][]; body: ArrayBuffer }>();
  const keys: string[] = [];
  const cache = {
    async match(request: RequestInfo | URL): Promise<Response | undefined> {
      const key = request instanceof Request ? request.url : String(request);
      const entry = store.get(key);
      if (!entry) {
        return undefined;
      }
      return new Response(entry.body.slice(0), {
        status: entry.status,
        headers: entry.headers,
      });
    },
    async put(request: RequestInfo | URL, response: Response): Promise<void> {
      const key = request instanceof Request ? request.url : String(request);
      keys.push(key);
      const body = await response.arrayBuffer();
      store.set(key, {
        status: response.status,
        headers: [...response.headers.entries()],
        body,
      });
    },
    async delete(request: RequestInfo | URL): Promise<boolean> {
      const key = request instanceof Request ? request.url : String(request);
      return store.delete(key);
    },
  } as unknown as Cache;
  return { cache, keys };
}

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

  // Slashless content homes are canonicalized with a 301 before reaching Pages.
  const ebooksNoSlash = await app.request("https://console.svc.plus/ebooks");
  assert.equal(ebooksNoSlash.status, 301);
  assert.equal(ebooksNoSlash.headers.get("location"), "/ebooks/");

  assert.deepEqual(seenUrls, [
    "https://xworktech-content-pages.pages.dev/docs/03-rag-server/usage/cli",
    "https://xworktech-content-pages.pages.dev/blogs/launch-edge",
    "https://xworktech-content-pages.pages.dev/ebooks",
  ]);
});

test("HEAD /docs/ returns 200 with empty body", async () => {
  const app = createApp({
    cache: null,
    fetchFn: async () =>
      new Response("<html><body>Docs</body></html>", {
        status: 200,
        headers: { "content-type": "text/html; charset=utf-8" },
      }),
  });

  const res = await app.request("https://xworktech.com/docs/", { method: "HEAD" });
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
    fetchFn: async (input) => String(input).endsWith("/docs/03-rag-server")
      ? new Response(null, { status: 308, headers: { Location: "/docs/03-rag-server/" } })
      : new Response("<h1>Docs</h1>", { headers: { "Content-Type": "text/html" } }),
  });
  const response = await app.request("https://xworktech.com/docs/03-rag-server");
  assert.equal(response.status, 200);
  assert.equal(await response.text(), "<h1>Docs</h1>");
});

test("slashless content homes and legacy /zh language roots 301 to the canonical home and keep the query", async () => {
  const seenUrls: string[] = [];
  const app = createApp({
    cache: null,
    fetchFn: async (input) => {
      seenUrls.push(String(input));
      return new Response("<h1>Home</h1>", { headers: { "Content-Type": "text/html" } });
    },
  });
  const cases: Array<[string, string]> = [
    ["/docs", "/docs/"],
    ["/blogs", "/blogs/"],
    ["/ebooks", "/ebooks/"],
    ["/docs/zh", "/docs/"],
    ["/docs/zh/", "/docs/"],
    ["/blogs/zh", "/blogs/"],
    ["/blogs/zh/", "/blogs/"],
    ["/ebooks/zh", "/ebooks/"],
    ["/ebooks/zh/", "/ebooks/"],
  ];
  for (const [from, to] of cases) {
    for (const method of ["GET", "HEAD"]) {
      const plain = await app.request(`https://xworktech.com${from}`, { method });
      assert.equal(plain.status, 301, `${method} ${from}`);
      assert.equal(plain.headers.get("location"), to, `${method} ${from}`);
      assert.equal(plain.headers.get("x-content-edge"), "cf-worker-redirect");

      const withQuery = await app.request(`https://xworktech.com${from}?utm_source=test&lang=zh`, { method });
      assert.equal(withQuery.status, 301, `${method} ${from} with query`);
      assert.equal(withQuery.headers.get("location"), `${to}?utm_source=test&lang=zh`, `${method} ${from} with query`);
    }
  }
  // Redirects are answered by the Worker itself and never reach Pages.
  assert.deepEqual(seenUrls, []);

  // Canonical homes with a trailing slash are still served.
  for (const home of ["/docs/", "/blogs/", "/ebooks/"]) {
    const res = await app.request(`https://xworktech.com${home}`);
    assert.equal(res.status, 200, home);
  }
});

test("/docs/zh/sitemap.xml and other /zh assets are still served", async () => {
  const seenUrls: string[] = [];
  const app = createApp({
    cache: null,
    fetchFn: async (input) => {
      const url = String(input);
      seenUrls.push(url);
      if (url.endsWith("/sitemap.xml")) {
        return new Response("<urlset></urlset>", { headers: { "Content-Type": "application/xml" } });
      }
      return new Response("<h1>Page</h1>", { headers: { "Content-Type": "text/html" } });
    },
  });
  for (const path of ["/docs/zh/sitemap.xml", "/blogs/zh/sitemap.xml", "/ebooks/zh/sitemap.xml"]) {
    const res = await app.request(`https://xworktech.com${path}`);
    assert.equal(res.status, 200, path);
    assert.equal(res.headers.get("content-type"), "application/xml");
  }
  // Nested paths under /zh are not redirected either.
  const nested = await app.request("https://xworktech.com/docs/zh/some-page/");
  assert.notEqual(nested.status, 301);
  assert.deepEqual(seenUrls, [
    "https://xworktech-content-pages.pages.dev/docs/zh/sitemap.xml",
    "https://xworktech-content-pages.pages.dev/blogs/zh/sitemap.xml",
    "https://xworktech-content-pages.pages.dev/ebooks/zh/sitemap.xml",
    "https://xworktech-content-pages.pages.dev/docs/zh/some-page",
  ]);
});

test("unmatched paths return clean 404 without Go origin fallback", async () => {
  const app = createApp({ cache: null });
  const res = await app.request("https://xworktech.com/unknown/path");
  assert.equal(res.status, 404);
  assert.equal(res.headers.get("X-Content-Edge"), "cf-worker-not-found");
  assert.equal(res.headers.get("X-Content-Fallback"), null);
});

test("prefersMarkdown honors RFC 9110 q-values and explicit text/markdown preference", () => {
  assert.equal(prefersMarkdown("text/markdown"), true);
  assert.equal(prefersMarkdown("text/markdown, text/html;q=0.9"), true);
  assert.equal(prefersMarkdown("text/markdown, text/html"), true);
  assert.equal(prefersMarkdown("text/html;q=0.8, text/markdown;q=0.8"), true);
  assert.equal(prefersMarkdown("text/html, text/markdown;q=0.5"), false);
  assert.equal(prefersMarkdown("text/markdown;q=0"), false);
  assert.equal(prefersMarkdown("text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"), false);
  assert.equal(prefersMarkdown("*/*"), false);
  assert.equal(prefersMarkdown(null), false);
  assert.equal(prefersMarkdown(""), false);
});

test("Accept: text/markdown fetches .../index.md and emits Agent Readiness headers", async () => {
  const markdownBody = "# XWorkTech Docs\n\nAgent-native markdown documentation.\n";
  const seenUrls: string[] = [];
  const app = createApp({
    cache: null,
    fetchFn: async (input) => {
      const url = typeof input === "string" ? input : input.toString();
      seenUrls.push(url);
      if (url.endsWith("/index.md")) {
        return new Response(markdownBody, {
          status: 200,
          headers: { "Content-Type": "text/markdown; charset=utf-8" },
        });
      }
      return new Response("<!doctype html><html><body>HTML</body></html>", {
        status: 200,
        headers: { "Content-Type": "text/html; charset=utf-8" },
      });
    },
  });

  const expectedTokens = String(estimateMarkdownTokens(new TextEncoder().encode(markdownBody).byteLength));

  const getRes = await app.request("https://xworktech.com/docs/03-rag-server/usage/cli/", {
    headers: { Accept: "text/markdown, text/html;q=0.8" },
  });
  assert.equal(getRes.status, 200);
  assert.equal(getRes.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(getRes.headers.get("vary"), "Accept, Accept-Encoding");
  assert.equal(getRes.headers.get("content-signal"), "search=yes, ai-train=no, ai-input=yes");
  assert.equal(getRes.headers.get("x-markdown-tokens"), expectedTokens);
  assert.ok(getRes.headers.get("link")?.includes('</.well-known/api-catalog>; rel="api-catalog"'));
  assert.ok(getRes.headers.get("link")?.includes('</llms.txt>; rel="describedby"; type="text/plain"'));
  assert.ok(getRes.headers.get("link")?.includes('</auth.md>; rel="authenticate"; type="text/markdown"'));
  assert.ok(getRes.headers.get("link")?.includes('</.well-known/agent.json>; rel="service-meta"'));
  assert.ok(getRes.headers.get("link")?.includes('</.well-known/mcp/server-card.json>; rel="mcp-server"'));
  assert.equal(await getRes.text(), markdownBody);

  const headRes = await app.request("https://xworktech.com/docs/", {
    method: "HEAD",
    headers: { Accept: "text/markdown" },
  });
  assert.equal(headRes.status, 200);
  assert.equal(headRes.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(headRes.headers.get("x-markdown-tokens"), expectedTokens);
  assert.equal(headRes.headers.get("vary"), "Accept, Accept-Encoding");
  assert.equal(await headRes.text(), "");

  const bilingualRes = await app.request(
    "https://xworktech.com/blogs/00-global/essays/2026-07-30-Why-I-Keep-Building-Xworkmate.zh/",
    { headers: { Accept: "text/markdown" } },
  );
  assert.equal(bilingualRes.status, 200);
  assert.equal(bilingualRes.headers.get("content-type"), "text/markdown; charset=utf-8");

  assert.deepEqual(seenUrls, [
    "https://xworktech-content-pages.pages.dev/docs/03-rag-server/usage/cli/index.md",
    "https://xworktech-content-pages.pages.dev/docs/index.md",
    "https://xworktech-content-pages.pages.dev/blogs/00-global/essays/2026-07-30-Why-I-Keep-Building-Xworkmate.zh/index.md",
  ]);
});

test("Accept: text/markdown falls back cleanly to HTML when .../index.md returns 404, 5xx, HTML, or throws", async () => {
  const cases: Array<{ name: string; mdHandler: () => Promise<Response> }> = [
    {
      name: "404 missing index.md",
      mdHandler: async () => new Response("Not Found", { status: 404, headers: { "Content-Type": "text/plain" } }),
    },
    {
      name: "503 transient md error",
      mdHandler: async () => new Response("Unavailable", { status: 503, headers: { "Content-Type": "text/plain" } }),
    },
    {
      name: "200 HTML SPA fallback on md path",
      mdHandler: async () => new Response("<html>not md</html>", { status: 200, headers: { "Content-Type": "text/html; charset=utf-8" } }),
    },
    {
      name: "md fetch timeout",
      mdHandler: async () => {
        throw new Error("md timeout");
      },
    },
  ];

  for (const tc of cases) {
    const app = createApp({
      cache: null,
      fetchFn: async (input) => {
        if (String(input).endsWith("/index.md")) {
          return tc.mdHandler();
        }
        return new Response("<!doctype html><html><body><h1>HTML Fallback</h1></body></html>", {
          status: 200,
          headers: { "Content-Type": "text/html; charset=utf-8" },
        });
      },
    });

    const res = await app.request("https://xworktech.com/docs/html-only/", {
      headers: { Accept: "text/markdown" },
    });
    assert.equal(res.status, 200, tc.name);
    assert.equal(res.headers.get("content-type"), "text/html; charset=utf-8", tc.name);
    assert.equal(res.headers.get("vary"), "Accept, Accept-Encoding", tc.name);
    assert.equal(res.headers.get("content-signal"), "search=yes, ai-train=no, ai-input=yes", tc.name);
    assert.ok(res.headers.get("link")?.includes('rel="api-catalog"'), tc.name);
    assert.equal(res.headers.get("x-markdown-tokens"), null, tc.name);
    assert.match(await res.text(), /HTML Fallback/, tc.name);
  }
});

test("Worker Cache API keys negotiated html and md separately with zero cache pollution", async () => {
  const { cache, keys } = createMemoryCache();
  let mdFetches = 0;
  let htmlFetches = 0;
  const mdBody = "# Cached Markdown\n\nZero cache pollution.";
  const htmlBody = "<!doctype html><html><body><h1>Cached HTML</h1></body></html>";

  const app = createApp({
    cache,
    fetchFn: async (input) => {
      const url = String(input);
      if (url.endsWith("/index.md")) {
        mdFetches += 1;
        return new Response(mdBody, {
          status: 200,
          headers: { "Content-Type": "text/markdown; charset=utf-8" },
        });
      }
      htmlFetches += 1;
      return new Response(htmlBody, {
        status: 200,
        headers: { "Content-Type": "text/html; charset=utf-8" },
      });
    },
  });

  // 1. MD MISS -> populates edge-format=md
  const r1 = await app.request("https://xworktech.com/docs/", { headers: { Accept: "text/markdown" } });
  assert.equal(r1.status, 200);
  assert.equal(r1.headers.get("x-cache-status"), "MISS");
  assert.equal(r1.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(r1.headers.get("vary"), "Accept, Accept-Encoding");
  assert.ok(Number(r1.headers.get("x-markdown-tokens")) > 0);
  assert.equal(await r1.text(), mdBody);

  // 2. HTML MISS -> must NOT be served cached MD; populates edge-format=html
  const r2 = await app.request("https://xworktech.com/docs/", { headers: { Accept: "text/html" } });
  assert.equal(r2.status, 200);
  assert.equal(r2.headers.get("x-cache-status"), "MISS");
  assert.equal(r2.headers.get("content-type"), "text/html; charset=utf-8");
  assert.equal(r2.headers.get("vary"), "Accept, Accept-Encoding");
  assert.equal(r2.headers.get("x-markdown-tokens"), null);
  assert.ok(r2.headers.get("link")?.includes('rel="api-catalog"'));
  assert.equal(await r2.text(), htmlBody);

  // 3. MD HIT -> serves cached MD without hitting Pages again
  const r3 = await app.request("https://xworktech.com/docs/", { headers: { Accept: "text/markdown" } });
  assert.equal(r3.status, 200);
  assert.equal(r3.headers.get("x-cache-status"), "HIT");
  assert.equal(r3.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(r3.headers.get("x-markdown-tokens"), r1.headers.get("x-markdown-tokens"));
  assert.equal(await r3.text(), mdBody);

  // 4. HTML HIT -> serves cached HTML without hitting Pages again
  const r4 = await app.request("https://xworktech.com/docs/", { headers: { Accept: "text/html" } });
  assert.equal(r4.status, 200);
  assert.equal(r4.headers.get("x-cache-status"), "HIT");
  assert.equal(r4.headers.get("content-type"), "text/html; charset=utf-8");
  assert.equal(r4.headers.get("x-markdown-tokens"), null);
  assert.equal(await r4.text(), htmlBody);

  // 5. HEAD MD HIT -> empty body with preserved x-markdown-tokens
  const r5 = await app.request("https://xworktech.com/docs/", {
    method: "HEAD",
    headers: { Accept: "text/markdown" },
  });
  assert.equal(r5.status, 200);
  assert.equal(r5.headers.get("x-cache-status"), "HIT");
  assert.equal(r5.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(r5.headers.get("x-markdown-tokens"), r1.headers.get("x-markdown-tokens"));
  assert.equal(await r5.text(), "");

  assert.equal(mdFetches, 1);
  assert.equal(htmlFetches, 1);
  assert.deepEqual(keys, [
    "https://xworktech-content-pages.pages.dev/docs?edge-cache=oink-v19&edge-format=md",
    "https://xworktech-content-pages.pages.dev/docs?edge-cache=oink-v19&edge-format=html",
  ]);
});

test("transient 5xx on index.md falls back to HTML without poisoning the md cache", async () => {
  const { cache } = createMemoryCache();
  let mdAttempts = 0;

  const app = createApp({
    cache,
    fetchFn: async (input) => {
      if (String(input).endsWith("/index.md")) {
        mdAttempts += 1;
        if (mdAttempts === 1) {
          return new Response("Upstream glitch", { status: 503, headers: { "Content-Type": "text/plain" } });
        }
        return new Response("# Recovered Markdown", {
          status: 200,
          headers: { "Content-Type": "text/markdown; charset=utf-8" },
        });
      }
      return new Response("<html><body>Temporary HTML</body></html>", {
        status: 200,
        headers: { "Content-Type": "text/html; charset=utf-8" },
      });
    },
  });

  const first = await app.request("https://xworktech.com/ebooks/", { headers: { Accept: "text/markdown" } });
  assert.equal(first.status, 200);
  assert.equal(first.headers.get("content-type"), "text/html; charset=utf-8");

  const second = await app.request("https://xworktech.com/ebooks/", { headers: { Accept: "text/markdown" } });
  assert.equal(second.status, 200);
  assert.equal(second.headers.get("content-type"), "text/markdown; charset=utf-8");
  assert.equal(await second.text(), "# Recovered Markdown");
  assert.equal(mdAttempts, 2);
});

test("static assets ignore Accept: text/markdown and do not probe .../index.md", async () => {
  const seenUrls: string[] = [];
  const app = createApp({
    cache: null,
    fetchFn: async (input) => {
      const url = String(input);
      seenUrls.push(url);
      return new Response("body { color: #000; }", {
        status: 200,
        headers: { "Content-Type": "text/css; charset=utf-8" },
      });
    },
  });

  const res = await app.request("https://xworktech.com/docs/css/site.css", {
    headers: { Accept: "text/markdown" },
  });
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("content-type"), "text/css; charset=utf-8");
  assert.equal(res.headers.get("vary"), "Accept-Encoding");
  assert.equal(res.headers.get("link"), null);
  assert.deepEqual(seenUrls, ["https://xworktech-content-pages.pages.dev/docs/css/site.css"]);
});

test("legacy reorganized /docs/* routes 301 redirect to canonical product and English-slug URLs", async () => {
  const app = createApp();
  const cases: Array<[string, string]> = [
    ["/docs/reference/xconnect-guides/?utm=test", "/docs/xconnect/guides/?utm=test"],
    ["/docs/reference/xconnect-zero-control-data-plane/", "/docs/xconnect-zero/"],
    ["/docs/reference/xworkmate-dsh-distro/", "/docs/xworkmate/dsh-distro/"],
    ["/docs/reference/cloud-neutral-saas-architecture-whitepaper/", "/docs/whitepapers/cloud-neutral-saas-architecture-whitepaper/"],
    ["/docs/reference/xconnect-first-subscription.zh", "/docs/xconnect/first-subscription/"],
    [
      "/docs/reference/platform-delivery/architecture/" + encodeURIComponent("多集群网络互联与全局CIDR规划架构规范白皮书"),
      "/docs/whitepapers/multi-cluster-network-global-cidr-whitepaper/",
    ],
  ];
  for (const [fromPath, expectedLocation] of cases) {
    const res = await app.request("https://xworktech.com" + fromPath, { method: "GET" });
    assert.equal(res.status, 301, "expected 301 for " + fromPath);
    assert.equal(res.headers.get("location"), expectedLocation, "unexpected target for " + fromPath);
  }
});

test("archived /blogs/* paths return 301 to canonical column or article", async () => {
  const app = createApp();
  const cases: Array<[string, string]> = [
    ["/blogs/00-global/news/Cloud-Neutral-Radar_Data-AI_PostgreSQL/", "/blogs/00-global/"],
    ["/blogs/03-observability/guance-data-ai/series-v3/index/?utm=1", "/blogs/03-observability/?utm=1"],
    ["/docs/reference/ai-workspace-agent-memory-whitepaper-plan/", "/docs/xworkmate/ai-workspace-agent-memory-whitepaper-plan/"],
  ];
  for (const [fromPath, expectedLocation] of cases) {
    const res = await app.request("https://xworktech.com" + fromPath, { method: "GET" });
    assert.equal(res.status, 301, "expected 301 for " + fromPath);
    assert.equal(res.headers.get("location"), expectedLocation, "unexpected target for " + fromPath);
  }
});

test("retired /ebooks/google-2026-70-tips paths 301 to the single-page solution and other e-books are untouched", async () => {
  const seen: string[] = [];
  const app = createApp({
    fetchFn: async (input) => {
      seen.push(String(input));
      return new Response("<html>ebook</html>", { status: 200, headers: { "Content-Type": "text/html; charset=utf-8" } });
    },
    cache: null,
  });
  const target = "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/";
  const retired = [
    "/ebooks/google-2026-70-tips/",
    "/ebooks/google-2026-70-tips",
    ...Array.from({ length: 9 }, (_, i) => `/ebooks/google-2026-70-tips/ch-0${i + 1}/`),
    "/ebooks/_print/google-2026-70-tips/",
    "/ebooks/en/google-2026-70-tips/",
  ];
  for (const fromPath of retired) {
    for (const method of ["GET", "HEAD"]) {
      const res = await app.request("https://xworktech.com" + fromPath, { method });
      assert.equal(res.status, 301, `expected 301 for ${method} ${fromPath}`);
      assert.equal(res.headers.get("location"), target, `unexpected target for ${fromPath}`);
    }
  }
  const withQuery = await app.request("https://xworktech.com/ebooks/google-2026-70-tips/ch-03/?utm=1");
  assert.equal(withQuery.status, 301);
  assert.equal(withQuery.headers.get("location"), target + "?utm=1");
  assert.equal(seen.length, 0, "retired e-book paths must not reach Pages");

  for (const keep of [
    "/ebooks/",
    "/ebooks/it-history/",
    "/ebooks/agent-teams-9grid/",
    "/ebooks/agent-teams-9grid/ch-01/",
    "/ebooks/_print/it-history/",
    "/ebooks/google-2026-70-tips-extra/",
  ]) {
    const res = await app.request("https://xworktech.com" + keep);
    assert.equal(res.status, 200, `expected 200 for ${keep}`);
  }
});

test("301 redirects double-prefix logo.svg, /docs/ebooks, /_print/*, and legacy blog paths", async () => {
  const app = createApp({ cache: null });

  const cases: [string, string][] = [
    ["https://xworktech.com/docs/docs/icons/logo.svg", "/docs/icons/logo.svg"],
    ["https://xworktech.com/ebooks/ebooks/icons/logo.svg", "/ebooks/icons/logo.svg"],
    ["https://xworktech.com/blogs/blogs/icons/logo.svg", "/blogs/icons/logo.svg"],
    ["https://xworktech.com/docs/ebooks", "/ebooks/"],
    ["https://xworktech.com/docs/ebooks/", "/ebooks/"],
    ["https://xworktech.com/docs/_print/", "/docs/"],
    ["https://xworktech.com/docs/_print/get-started/", "/docs/get-started/"],
    ["https://xworktech.com/blogs/04-infra-platform/apisix/README/", "/blogs/04-infra-platform/"],
    ["https://xworktech.com/blogs/tags/acceptance/", "/blogs/tags/"],
  ];

  for (const [url, expectedLocation] of cases) {
    const res = await app.request(url);
    assert.equal(res.status, 301, `Expected 301 for ${url}, got ${res.status}`);
    assert.equal(res.headers.get("location"), expectedLocation, `Unexpected location for ${url}`);
  }
});
