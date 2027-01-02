import { Hono, type Context } from "hono";
import { resolveLegacyDocRedirect } from "./redirects.ts";
import { buildMcpServerCard, getMcpMode, handleMcpRequest, mcpCorsHeaders } from "./mcp.ts";
import { handleEbookPdf, matchEbookPdfPath, type EbookPdfBucket } from "./ebook-pdf.ts";
import { handleAppStatsRequest } from "./app-stats.ts";
import {
  handlePageStatsRequest,
  handleTopPageStatsRequest,
  recordEdgeAiRead,
  type PageStatsD1Database,
  type WaitUntilContext,
} from "./page-stats.ts";
import {
  handleAdsConfigRequest,
  handleAdTierClearRequest,
  handleAdTierSyncRequest,
} from "./ads.ts";

export interface ContentEdgeEnv {
  CONTENT_PAGES_ORIGIN?: string;
  CANONICAL_ORIGIN?: string;
  MCP_ORIGIN_URL?: string;
  MCP_ORIGIN_TIMEOUT_MS?: string;
  /** Optional R2 bucket holding e-book PDFs at ebooks/pdf/<slug>.pdf or <slug>.pdf. */
  EBOOKS_PDF_BUCKET?: EbookPdfBucket;
  /** Optional public R2 (or S3-compatible) base URL holding e-book PDFs. */
  EBOOKS_PDF_R2_BASE_URL?: string;
  /** Optional Cloudflare D1 database for cumulative page view statistics. */
  CONTENT_STATS_DB?: PageStatsD1Database;
  /** Optional upstream origin URL for public Ads Provider configuration. */
  ADS_CONFIG_ORIGIN?: string;
  /** Optional HMAC-SHA256 secret shared with portal for verifying zero-PII ad-tier handoff tokens. */
  AD_TIER_SIGNING_SECRET?: string;
}

export interface ContentEdgeDeps {
  fetchFn?: typeof fetch;
  cache?: Cache | null;
  now?: () => Date;
}

const DEFAULT_PAGES_ORIGIN = "https://xworktech-content-pages.pages.dev";
const PUBLIC_CACHE_CONTROL = "public, max-age=60, s-maxage=300, stale-while-revalidate=86400";
const UPSTREAM_TIMEOUT_MS = 4000;
const CONTENT_SIGNAL = "search=yes, ai-train=no, ai-input=yes";
const AGENT_DISCOVERY_LINK = [
  '</.well-known/api-catalog>; rel="api-catalog"',
  '</llms.txt>; rel="describedby"; type="text/plain"',
  '</auth.md>; rel="authenticate"; type="text/markdown"',
  '</.well-known/agent.json>; rel="service-meta"',
  '</.well-known/mcp/server-card.json>; rel="mcp-server"',
].join(", ");

const STATIC_ASSET = /\.(?:css|m?js|json|xml|rss|txt|md|svg|avif|gif|png|jpe?g|webp|ico|woff2?|ttf|otf|map|wasm|bcmap|pdf|mp[34]|webm|ogg)$/i;
const FINGERPRINT = /\.[a-f0-9]{16,}\.[a-z0-9]+$/i;
const FINGERPRINT_CACHE_CONTROL = "public, max-age=86400, s-maxage=86400";

function parseAcceptQValue(params: string[]): number {
  for (const param of params) {
    const match = /^q\s*=\s*(.+)$/i.exec(param.trim());
    if (!match) {
      continue;
    }
    const rawValue = match[1].trim();
    if (!rawValue) {
      return 0;
    }
    const parsed = Number(rawValue);
    return Number.isFinite(parsed) && parsed >= 0 && parsed <= 1 ? parsed : 0;
  }
  return 1;
}

/**
 * Returns true only when `Accept` explicitly includes `text/markdown` with
 * `q > 0` and no HTML media type (`text/html`, `application/xhtml+xml`) has a
 * higher `q` value.
 */
export function prefersMarkdown(acceptHeader: string | null | undefined): boolean {
  if (!acceptHeader || !acceptHeader.trim()) {
    return false;
  }

  let hasMarkdown = false;
  let markdownQ = 0;
  let htmlQ = 0;

  for (const entry of acceptHeader.split(",")) {
    const segments = entry
      .split(";")
      .map((segment) => segment.trim())
      .filter(Boolean);
    if (segments.length === 0) {
      continue;
    }

    const mediaType = segments[0].toLowerCase();
    const q = parseAcceptQValue(segments.slice(1));

    if (mediaType === "text/markdown") {
      hasMarkdown = true;
      if (q > markdownQ) {
        markdownQ = q;
      }
    } else if (mediaType === "text/html" || mediaType === "application/xhtml+xml") {
      if (q > htmlQ) {
        htmlQ = q;
      }
    }
  }

  return hasMarkdown && markdownQ > 0 && markdownQ >= htmlQ;
}

export function estimateMarkdownTokens(byteLength: number): number {
  return Math.max(1, Math.ceil(byteLength / 4));
}

function normalizeContentPath(pathname: string): string | null {
  try {
    const decoded = decodeURIComponent(pathname);
    if (decoded.includes("\\") || decoded.includes("\0") || decoded.split("/").includes("..")) {
      return null;
    }
  } catch {
    return null;
  }
  return pathname.replace(/\/+/g, "/");
}

function redirect(path: string, status = 301): Response {
  return new Response(null, {
    status,
    headers: {
      Location: path,
      "Cache-Control": PUBLIC_CACHE_CONTROL,
      "X-Content-Edge": "cf-worker-redirect",
    },
  });
}

function unavailable(reason: string, status: number, edgeHeader = "cf-worker-error"): Response {
  return new Response(reason, {
    status,
    headers: {
      "Cache-Control": "no-store",
      "X-Content-Edge": edgeHeader,
    },
  });
}

function notFoundHTML(): Response {
  const body = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>Not Found | XWorkTech</title>
  </head>
  <body style="font-family: ui-sans-serif, system-ui, sans-serif; max-width: 42rem; margin: 4rem auto; padding: 0 1.25rem; color: #14211a;">
    <h1>404 — Page not found</h1>
    <p>This static page does not exist in the current published bundle.</p>
    <p><a href="/docs/">Docs</a> · <a href="/blogs/">Blog</a> · <a href="/ebooks/">E-books</a></p>
  </body>
</html>`;
  return new Response(body, {
    status: 404,
    headers: {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "no-store",
      "X-Content-Edge": "cf-worker-pages",
      Vary: "Accept, Accept-Encoding",
    },
  });
}

function pagesRedirect(response: Response, origin: URL): URL | null {
  if (![301, 302, 303, 307, 308].includes(response.status)) {
    return null;
  }
  const location = response.headers.get("Location");
  if (!location) {
    return null;
  }
  try {
    const target = new URL(location, origin);
    return target.origin === origin.origin && /^\/(?:docs|blogs|ebooks)(?:\/|$)/.test(target.pathname) ? target : null;
  } catch {
    return null;
  }
}

function getPagesOrigin(env?: ContentEdgeEnv): string {
  const configured = env?.CONTENT_PAGES_ORIGIN?.trim();
  return (configured && configured.length > 0 ? configured : DEFAULT_PAGES_ORIGIN).replace(/\/+$/, "");
}

function getDefaultEdgeCache(): Cache | null {
  try {
    const cacheStorage = (globalThis as unknown as { caches?: { default?: Cache } }).caches;
    return cacheStorage?.default ?? null;
  } catch {
    return null;
  }
}

function getExecutionCtx(c: Context<{ Bindings: ContentEdgeEnv }>): WaitUntilContext | undefined {
  try {
    return c.executionCtx;
  } catch {
    return undefined;
  }
}

export function createApp(deps: ContentEdgeDeps = {}) {
  const app = new Hono<{ Bindings: ContentEdgeEnv }>();
  const fetchFn = deps.fetchFn ?? fetch;
  const nowFn = deps.now ?? (() => new Date());

  app.get("/healthz", (c) =>
    c.json({
      status: "ok",
      runtime: "cloudflare-worker",
      service: "content-service-edge",
      mode: "static-pages-only",
      pagesOrigin: getPagesOrigin(c.env),
      mcp: {
        endpoint: "/mcp",
        mode: getMcpMode(c.env),
      },
    }),
  );

  app.get("/readyz", (c) =>
    c.json({
      status: "ready",
      runtime: "cloudflare-worker",
      service: "content-service-edge",
      mode: "static-pages-only",
      pagesOrigin: getPagesOrigin(c.env),
      mcp: {
        endpoint: "/mcp",
        mode: getMcpMode(c.env),
      },
    }),
  );

  const getCanonicalOrigin = (env?: ContentEdgeEnv): string => {
    const configured = env?.CANONICAL_ORIGIN?.trim();
    return (configured && configured.length > 0 ? configured : "https://xworktech.com").replace(/\/+$/, "");
  };

  app.on(["GET", "OPTIONS"], "/.well-known/mcp/server-card.json", (c) => {
    if (c.req.method === "OPTIONS") {
      return new Response(null, { status: 204, headers: mcpCorsHeaders() });
    }
    const headers = mcpCorsHeaders({
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": PUBLIC_CACHE_CONTROL,
    });
    return new Response(JSON.stringify(buildMcpServerCard(getCanonicalOrigin(c.env), c.env), null, 2), {
      status: 200,
      headers,
    });
  });

  app.on(["GET", "POST", "OPTIONS"], "/mcp", (c) => {
    const rawTimeout = c.env?.MCP_ORIGIN_TIMEOUT_MS ? Number(c.env.MCP_ORIGIN_TIMEOUT_MS) : undefined;
    return handleMcpRequest(c.req.raw, {
      fetchFn,
      pagesOrigin: getPagesOrigin(c.env),
      canonicalOrigin: getCanonicalOrigin(c.env),
      originUrl: c.env?.MCP_ORIGIN_URL?.trim() || undefined,
      originTimeoutMs: rawTimeout && Number.isFinite(rawTimeout) && rawTimeout > 0 ? rawTimeout : undefined,
      onArticleRead: (articlePath) => recordEdgeAiRead(c.env, getExecutionCtx(c), articlePath, "edge_mcp", nowFn),
    });
  });

  const handleBlogRedirect = (c: Context<{ Bindings: ContentEdgeEnv }>) => {
    const reqUrl = new URL(c.req.url);
    const suffix = reqUrl.pathname.replace(/^\/blog(?=\/|$)/, "/blogs");
    const cleanPath = normalizeContentPath(suffix);
    if (!cleanPath) {
      return unavailable("Invalid redirect path", 400);
    }
    return redirect(`${cleanPath === "/blogs" ? "/blogs/" : cleanPath}${reqUrl.search}`);
  };

  app.on(["GET", "HEAD"], "/blog", (c) => handleBlogRedirect(c));
  app.on(["GET", "HEAD"], "/blog/", (c) => handleBlogRedirect(c));
  app.on(["GET", "HEAD"], "/blog/*", (c) => handleBlogRedirect(c));

  const serveStaticFromPages = async (c: Context<{ Bindings: ContentEdgeEnv }>) => {
    const reqUrl = new URL(c.req.url);
    const cleanPath = normalizeContentPath(reqUrl.pathname);
    if (!cleanPath) {
      return new Response("Bad Request", { status: 400 });
    }

    const asset = STATIC_ASSET.test(cleanPath);
    const pageBasePath = cleanPath.replace(/\/$/, "");
    // Pages uses directory URLs for index.html. Retain /docs, /blogs, and /ebooks
    // 200 behavior while preserving Pages redirects for old slugs.
    const target = new URL(`${getPagesOrigin(c.env)}${pageBasePath}`);
    const negotiatedFormat: "md" | "html" = !asset && prefersMarkdown(c.req.header("accept")) ? "md" : "html";
    const wantsMarkdown = negotiatedFormat === "md";
    const cache = deps.cache === undefined ? getDefaultEdgeCache() : deps.cache;
    const cacheUrl = new URL(target);
    cacheUrl.searchParams.set("edge-cache", "oink-v19");
    if (!asset) {
      cacheUrl.searchParams.set("edge-format", negotiatedFormat);
    }
    const cacheKey = new Request(cacheUrl, { method: "GET" });
    const head = c.req.method === "HEAD";

    if (cache) {
      try {
        const cached = await cache.match(cacheKey);
        if (cached) {
          const hitHeaders = new Headers(cached.headers);
          hitHeaders.set("X-Cache-Status", "HIT");
          if (
            wantsMarkdown &&
            !head &&
            cached.status === 200 &&
            /^text\/markdown/i.test(cached.headers.get("Content-Type") ?? "")
          ) {
            recordEdgeAiRead(c.env, getExecutionCtx(c), cleanPath, "edge_ai_md", nowFn);
          }
          return new Response(head ? null : cached.body, { status: cached.status, headers: hitHeaders });
        }
      } catch {
        // Cache lookup failure leaves the Pages origin available.
      }
    }

    const writeCache = async (response: Response) => {
      if (!cache || c.req.method !== "GET") {
        return;
      }
      const toCache = response.clone();
      try {
        c.executionCtx.waitUntil(cache.put(cacheKey, toCache));
      } catch {
        try {
          await cache.put(cacheKey, toCache);
        } catch {
          // Cache write failures should never break a live response.
        }
      }
    };

    let allowFallbackCache = true;
    if (wantsMarkdown) {
      const mdTarget = new URL(`${getPagesOrigin(c.env)}${pageBasePath}/index.md`);
      try {
        const mdUpstream = await fetchFn(mdTarget.toString(), {
          redirect: "manual",
          headers: { Accept: "text/markdown, text/plain;q=0.9, */*;q=0.1" },
          signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
        });
        const mdContentType = mdUpstream.headers.get("Content-Type") ?? "";
        const mdIsHTML = /^(?:text\/html|application\/xhtml\+xml)(?:\s*;|$)/i.test(mdContentType);
        if (mdUpstream.status === 200 && mdContentType && !mdIsHTML) {
          const mdBytes = await mdUpstream.arrayBuffer();
          const mdHeaders = new Headers({
            "Content-Type": "text/markdown; charset=utf-8",
            "Cache-Control": PUBLIC_CACHE_CONTROL,
            "X-Content-Edge": "cf-worker-pages",
            "X-Cache-Status": "MISS",
            "X-Content-Type-Options": "nosniff",
            Vary: "Accept, Accept-Encoding",
            Link: AGENT_DISCOVERY_LINK,
            "Content-Signal": CONTENT_SIGNAL,
            "x-markdown-tokens": String(estimateMarkdownTokens(mdBytes.byteLength)),
          });
          const mdResponse = new Response(head ? null : mdBytes, { status: 200, headers: mdHeaders });
          if (!head) {
            recordEdgeAiRead(c.env, getExecutionCtx(c), cleanPath, "edge_ai_md", nowFn);
          }
          await writeCache(mdResponse);
          return mdResponse;
        }
        if (mdUpstream.status >= 500) {
          allowFallbackCache = false;
        }
        await mdUpstream.body?.cancel();
      } catch {
        allowFallbackCache = false;
      }
    }

    const signal = AbortSignal.timeout(UPSTREAM_TIMEOUT_MS);
    const headersForPages = { Accept: asset ? "*/*" : "text/html,application/xhtml+xml" };
    let upstream: Response;
    try {
      upstream = await fetchFn(target.toString(), { redirect: "manual", headers: headersForPages, signal });
      const location = pagesRedirect(upstream, target);
      if (location) {
        await upstream.body?.cancel();
        if (location.pathname === `${target.pathname}/` && !location.search && !location.hash) {
          upstream = await fetchFn(location.toString(), { redirect: "manual", headers: headersForPages, signal });
        } else {
          return redirect(`${location.pathname}${location.search || reqUrl.search}${location.hash}`, upstream.status);
        }
      }
    } catch {
      return unavailable(asset ? "Pages asset unavailable" : "Pages origin timeout", 504, "cf-worker-error");
    }

    const contentType = upstream.headers.get("Content-Type") ?? "";
    const isHTML = /^(?:text\/html|application\/xhtml\+xml)(?:\s*;|$)/i.test(contentType);
    if (upstream.status !== 200) {
      await upstream.body?.cancel();
      if (!asset && upstream.status === 404) {
        return head ? new Response(null, { status: 404, headers: { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store", "X-Content-Edge": "cf-worker-pages", Vary: "Accept, Accept-Encoding" } }) : notFoundHTML();
      }
      if (!asset && upstream.status >= 500) {
        return unavailable("Pages upstream error", 502, "cf-worker-error");
      }
      const status = upstream.status >= 400 ? upstream.status : 424;
      return unavailable("Pages response unavailable", status, "cf-worker-error");
    }
    if (isHTML === asset || !contentType) {
      await upstream.body?.cancel();
      return unavailable("Unexpected Pages content type", asset ? 404 : 415, "cf-worker-error");
    }

    const headers = new Headers({
      "Content-Type": contentType,
      "Cache-Control": asset && FINGERPRINT.test(cleanPath) ? FINGERPRINT_CACHE_CONTROL : PUBLIC_CACHE_CONTROL,
      "X-Content-Edge": "cf-worker-pages",
      "X-Cache-Status": "MISS",
      "X-Content-Type-Options": "nosniff",
      Vary: asset ? "Accept-Encoding" : "Accept, Accept-Encoding",
    });
    if (!asset) {
      headers.set("Link", AGENT_DISCOVERY_LINK);
      headers.set("Content-Signal", CONTENT_SIGNAL);
    }
    if (contentType.toLowerCase().startsWith("image/svg+xml")) {
      headers.set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'");
    }
    if (head) {
      await upstream.body?.cancel();
    }
    const response = new Response(head ? null : upstream.body, { status: 200, headers });

    if (!wantsMarkdown || allowFallbackCache) {
      await writeCache(response);
    }

    return response;
  };

  // Cumulative page view stats API mounted under Fluxgate-routed prefixes.
  // Registered before static Pages handlers and legacy redirects.
  app.on(
    ["GET", "HEAD", "OPTIONS"],
    ["/docs/_api/page-stats", "/blogs/_api/page-stats", "/ebooks/_api/page-stats"],
    (c) => handlePageStatsRequest(c.req.raw, c.env, getExecutionCtx(c), { cache: deps.cache, now: nowFn }),
  );
  app.on(
    ["GET", "HEAD", "OPTIONS"],
    ["/docs/_api/page-stats/top", "/blogs/_api/page-stats/top", "/ebooks/_api/page-stats/top"],
    (c) => handleTopPageStatsRequest(c.req.raw, c.env, getExecutionCtx(c), { cache: deps.cache, now: nowFn, fetchFn }),
  );
  app.on(
    ["GET", "HEAD", "OPTIONS"],
    ["/docs/_api/app-stats", "/blogs/_api/app-stats", "/ebooks/_api/app-stats"],
    (c) => handleAppStatsRequest(c.req.raw, c.env, getExecutionCtx(c), { cache: deps.cache, now: nowFn }),
  );

  // Public Ads Provider config cache: strictly /blogs/_api/* & /ebooks/_api/* — NEVER /docs/_api/*.
  app.on(
    ["GET", "HEAD", "OPTIONS"],
    ["/blogs/_api/ads-config", "/ebooks/_api/ads-config"],
    (c) => handleAdsConfigRequest(c.req.raw, c.env, getExecutionCtx(c), { cache: deps.cache, fetchFn }),
  );
  app.all("/docs/_api/ads-config", () => unavailable("Not Found", 404, "cf-worker-not-found"));

  // Zero-PII first-party account tier cookie bridge shared across /docs/, /blogs/, and /ebooks/.
  app.on(
    ["GET"],
    ["/docs/_api/ad-tier/sync", "/blogs/_api/ad-tier/sync", "/ebooks/_api/ad-tier/sync"],
    (c) => handleAdTierSyncRequest(c.req.raw, c.env, { now: nowFn }),
  );
  app.on(
    ["GET"],
    ["/docs/_api/ad-tier/clear", "/blogs/_api/ad-tier/clear", "/ebooks/_api/ad-tier/clear"],
    (c) => handleAdTierClearRequest(c.req.raw),
  );

  // Canonical trailing-slash redirects for the three content homes, and legacy
  // /<site>/zh(/) language roots (Chinese is the default language served at the
  // site root). Only these exact paths redirect; /<site>/zh/sitemap.xml and all
  // other assets keep being served.
  const canonicalHomeRedirects: Record<string, string> = {
    "/docs": "/docs/",
    "/blogs": "/blogs/",
    "/ebooks": "/ebooks/",
    "/docs/zh": "/docs/",
    "/docs/zh/": "/docs/",
    "/blogs/zh": "/blogs/",
    "/blogs/zh/": "/blogs/",
    "/ebooks/zh": "/ebooks/",
    "/ebooks/zh/": "/ebooks/",
    "/docs/ebooks": "/ebooks/",
    "/docs/ebooks/": "/ebooks/",
    "/docs/docs/icons/logo.svg": "/docs/icons/logo.svg",
    "/ebooks/ebooks/icons/logo.svg": "/ebooks/icons/logo.svg",
    "/blogs/blogs/icons/logo.svg": "/blogs/icons/logo.svg",
  };
  app.on(["GET", "HEAD"], Object.keys(canonicalHomeRedirects), (c, next) => {
    const reqUrl = new URL(c.req.url);
    const target = canonicalHomeRedirects[reqUrl.pathname];
    if (!target) {
      return next();
    }
    return redirect(`${target}${reqUrl.search}`, 301);
  });

  // Redirect legacy Hugo print views (/_print/*) to their canonical HTML pages
  // to eliminate duplicate content and AI crawler 4xx noise.
  const handlePrintRedirect = (c: Context<{ Bindings: ContentEdgeEnv }>) => {
    const reqUrl = new URL(c.req.url);
    const legacyTarget = resolveLegacyDocRedirect(reqUrl.pathname);
    if (legacyTarget) {
      return redirect(legacyTarget + reqUrl.search, 301);
    }
    const rewritten = reqUrl.pathname.replace(/^\/docs\/_print(?=\/|$)/, "/docs");
    const cleanPath = normalizeContentPath(rewritten);
    if (!cleanPath) {
      return unavailable("Invalid redirect path", 400);
    }
    const target = cleanPath.endsWith("/") ? cleanPath : `${cleanPath}/`;
    return redirect(`${target}${reqUrl.search}`, 301);
  };
  app.on(["GET", "HEAD"], ["/docs/_print", "/docs/_print/", "/docs/_print/*"], handlePrintRedirect);

  app.on(["GET", "HEAD"], "/docs", (c) => serveStaticFromPages(c));
  app.on(["GET", "HEAD"], "/docs/*", (c) => {
    const reqUrl = new URL(c.req.url);
    const legacyTarget = resolveLegacyDocRedirect(reqUrl.pathname);
    if (legacyTarget) {
      return redirect(legacyTarget + reqUrl.search, 301);
    }
    return serveStaticFromPages(c);
  });
  app.on(["GET", "HEAD"], "/blogs", (c) => serveStaticFromPages(c));
  app.on(["GET", "HEAD"], "/blogs/*", (c) => {
    const reqUrl = new URL(c.req.url);
    const legacyTarget = resolveLegacyDocRedirect(reqUrl.pathname);
    if (legacyTarget) {
      return redirect(legacyTarget + reqUrl.search, 301);
    }
    return serveStaticFromPages(c);
  });
  app.on(["GET", "HEAD"], "/ebooks", (c) => serveStaticFromPages(c));
  // E-book PDFs: R2 (Range/206) -> Pages static -> Release ZIP streaming fallback.
  app.on(["GET", "HEAD"], "/ebooks/pdf/:file", async (c, next) => {
    const reqUrl = new URL(c.req.url);
    const slug = matchEbookPdfPath(reqUrl.pathname);
    if (!slug) {
      return next();
    }
    return handleEbookPdf(c.req.raw, c.env, slug, { fetchFn });
  });

  app.on(["GET", "HEAD"], "/ebooks/*", (c) => {
    const reqUrl = new URL(c.req.url);
    const legacyTarget = resolveLegacyDocRedirect(reqUrl.pathname);
    if (legacyTarget) {
      return redirect(legacyTarget + reqUrl.search, 301);
    }
    return serveStaticFromPages(c);
  });

  app.all("*", () => unavailable("Not Found", 404, "cf-worker-not-found"));

  return app;
}

const app = createApp();
export default app;
