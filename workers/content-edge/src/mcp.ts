import { resolveLegacyDocRedirect } from "./redirects.ts";

export const MCP_PROTOCOL_VERSION = "2025-03-26";
export const MCP_SERVER_NAME = "xworktech-content-edge-mcp";
export const MCP_SERVER_VERSION = "1.0.0";

const DEFAULT_ORIGIN_TIMEOUT_MS = 8000;
const EDGE_FETCH_TIMEOUT_MS = 4000;

export interface EdgeMcpEnv {
  CONTENT_PAGES_ORIGIN?: string;
  CANONICAL_ORIGIN?: string;
  MCP_ORIGIN_URL?: string;
  MCP_ORIGIN_TIMEOUT_MS?: string;
}

export interface EdgeMcpDeps {
  fetchFn: typeof fetch;
  pagesOrigin: string;
  canonicalOrigin: string;
  originUrl?: string;
  originTimeoutMs?: number;
  onArticleRead?: (canonicalPath: string) => void;
}

interface RPCRequest {
  jsonrpc?: string;
  id?: string | number | null;
  method?: string;
  params?: Record<string, unknown>;
}

interface ToolDef {
  name: string;
  description: string;
  inputSchema: Record<string, unknown>;
  annotations: {
    readOnlyHint: boolean;
    destructiveHint: boolean;
    idempotentHint?: boolean;
    openWorldHint: boolean;
  };
}

export interface LlmsEntry {
  title: string;
  url: string;
  path: string;
  description: string;
  section: string;
}

const KNOWN_WRITE_TOOLS = new Set([
  "create_article",
  "update_article",
  "update_metadata",
  "move_article",
  "update_navigation",
  "add_redirects",
  "update_ignore_rules",
  "git_prepare_change",
]);

const EDGE_READONLY_TOOL_NAMES = new Set([
  "list_content_sections",
  "get_navigation",
  "list_articles",
  "search_content",
  "read_article",
  "resolve_redirect",
]);

export const EDGE_READONLY_TOOLS: ToolDef[] = [
  {
    name: "list_content_sections",
    description:
      "List public XWorkTech content sections (/docs/, /blogs/, /ebooks/) and their machine-readable discovery endpoints (llms.txt, navigation.json, sitemap.xml).",
    inputSchema: { type: "object", properties: {} },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: "get_navigation",
    description:
      "Fetch the published navigation tree (navigation.json) for docs, blogs, or ebooks directly from Cloudflare Pages edge.",
    inputSchema: {
      type: "object",
      properties: {
        section: { type: "string", enum: ["docs", "blogs", "ebooks"], default: "docs" },
        lang: { type: "string", enum: ["zh", "en"], default: "zh" },
      },
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: "list_articles",
    description:
      "List published articles from /{section}/llms.txt at the edge with titles, canonical URLs, paths, and descriptions.",
    inputSchema: {
      type: "object",
      properties: {
        section: { type: "string", enum: ["all", "docs", "blogs", "ebooks"], default: "docs" },
        lang: { type: "string", enum: ["zh", "en"], default: "zh" },
        prefix: { type: "string", description: "Optional URL path prefix filter (e.g. /docs/xworkmate/)" },
        limit: { type: "integer", default: 50 },
      },
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: "search_content",
    description:
      "Search published docs, blogs, and ebooks at the edge by keyword across titles, URLs, and summaries from llms.txt.",
    inputSchema: {
      type: "object",
      required: ["query"],
      properties: {
        query: { type: "string", description: "Keyword or phrase to search" },
        section: { type: "string", enum: ["all", "docs", "blogs", "ebooks"], default: "all" },
        lang: { type: "string", enum: ["zh", "en"], default: "zh" },
        limit: { type: "integer", default: 20 },
      },
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: "read_article",
    description:
      "Read a published doc, blog post, or ebook page as clean Markdown directly from Cloudflare Pages edge ({path}/index.md).",
    inputSchema: {
      type: "object",
      required: ["path"],
      properties: {
        path: {
          type: "string",
          description: "Public URL path or full URL under /docs/, /blogs/, or /ebooks/ (e.g. /docs/xworkmate/overview/)",
        },
      },
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: "resolve_redirect",
    description:
      "Check whether a legacy /docs/*, /blogs/*, or /ebooks/* path has a 301 redirect to a canonical URL at the edge.",
    inputSchema: {
      type: "object",
      required: ["path"],
      properties: {
        path: { type: "string", description: "Legacy URL path to check" },
      },
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
];

export function mcpCorsHeaders(extra: Record<string, string> = {}): Headers {
  return new Headers({
    "Access-Control-Allow-Origin": "*",
    "Access-Control-Allow-Methods": "GET, POST, OPTIONS",
    "Access-Control-Allow-Headers": "Content-Type, Accept, Authorization, Mcp-Session-Id, MCP-Protocol-Version",
    "MCP-Protocol-Version": MCP_PROTOCOL_VERSION,
    ...extra,
  });
}

function jsonResponse(payload: unknown, status = 200, extraHeaders: Record<string, string> = {}): Response {
  const headers = mcpCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
    ...extraHeaders,
  });
  return new Response(JSON.stringify(payload), { status, headers });
}

function rpcError(
  id: string | number | null | undefined,
  code: number,
  message: string,
  status = 200,
  extraHeaders: Record<string, string> = {},
): Response {
  return jsonResponse(
    {
      jsonrpc: "2.0",
      id: id ?? null,
      error: { code, message },
    },
    status,
    extraHeaders,
  );
}

function rpcToolSuccess(
  id: string | number | null | undefined,
  data: unknown,
  dispatch = "edge-readonly",
): Response {
  return jsonResponse(
    {
      jsonrpc: "2.0",
      id: id ?? null,
      result: {
        content: [{ type: "text", text: JSON.stringify(data, null, 2) }],
        structuredContent: data,
      },
    },
    200,
    { "X-MCP-Dispatch": dispatch },
  );
}

function rpcToolError(
  id: string | number | null | undefined,
  message: string,
  dispatch = "edge-readonly",
): Response {
  return jsonResponse(
    {
      jsonrpc: "2.0",
      id: id ?? null,
      result: {
        content: [{ type: "text", text: message }],
        isError: true,
      },
    },
    200,
    { "X-MCP-Dispatch": dispatch },
  );
}

export function getMcpMode(env?: EdgeMcpEnv): "edge-readonly" | "hybrid" {
  const origin = env?.MCP_ORIGIN_URL?.trim();
  return origin && origin.length > 0 ? "hybrid" : "edge-readonly";
}

export function buildMcpServerCard(canonicalOrigin: string, env?: EdgeMcpEnv): Record<string, unknown> {
  const mode = getMcpMode(env);
  const origin = canonicalOrigin.replace(/\/+$/, "");
  return {
    serverInfo: {
      name: MCP_SERVER_NAME,
      version: MCP_SERVER_VERSION,
    },
    protocolVersion: MCP_PROTOCOL_VERSION,
    transport: "streamable-http",
    endpoint: origin + "/mcp",
    mode,
    authentication: {
      read: "none",
      write: mode === "hybrid" ? "bearer-forwarded-to-origin" : "disabled",
    },
    capabilities: {
      tools: { listChanged: false },
    },
    tools: EDGE_READONLY_TOOLS.map((t) => t.name),
  };
}

export function parseLlmsTxt(markdown: string, section: string, canonicalOrigin: string): LlmsEntry[] {
  const entries: LlmsEntry[] = [];
  const originClean = canonicalOrigin.replace(/\/+$/, "");
  const lineRe = /^\s*[-*]\s+\[([^\]]+)\]\(([^)]+)\)(?:\s*[:\-–—]\s*(.*))?$/;

  for (const rawLine of markdown.split(/\r?\n/)) {
    const match = lineRe.exec(rawLine.trim());
    if (!match) {
      continue;
    }
    const title = match[1].trim();
    const rawHref = match[2].trim();
    const description = (match[3] ?? "").trim();

    let url = rawHref;
    let pathname = rawHref;
    try {
      const parsed = new URL(rawHref, originClean);
      url = parsed.toString();
      pathname = parsed.pathname;
    } catch {
      if (!pathname.startsWith("/")) {
        pathname = "/" + pathname;
      }
      url = originClean + pathname;
    }
    entries.push({ title, url, path: pathname, description, section });
  }
  return entries;
}

function normalizePublicContentPath(input: string, canonicalOrigin: string): string | null {
  let raw = input.trim();
  if (!raw) {
    return null;
  }
  if (/^https?:\/\//i.test(raw)) {
    try {
      raw = new URL(raw).pathname;
    } catch {
      return null;
    }
  } else if (raw.startsWith(canonicalOrigin)) {
    raw = raw.slice(canonicalOrigin.length);
  }

  let decoded = raw;
  try {
    decoded = decodeURIComponent(raw);
  } catch {
    return null;
  }
  if (decoded.includes("\\") || decoded.includes("\0") || decoded.split("/").includes("..")) {
    return null;
  }
  const normalized = decoded.replace(/\/+/g, "/");
  if (!/^\/(?:docs|blogs|ebooks)(?:\/|$)/.test(normalized)) {
    return null;
  }
  return normalized;
}

async function fetchEdgeText(
  fetchFn: typeof fetch,
  url: string,
): Promise<{ ok: boolean; status: number; text: string; contentType: string }> {
  const res = await fetchFn(url, {
    redirect: "follow",
    headers: { Accept: "text/markdown, text/plain, application/json, */*;q=0.1" },
    signal: AbortSignal.timeout(EDGE_FETCH_TIMEOUT_MS),
  });
  const contentType = res.headers.get("Content-Type") ?? "";
  const text = await res.text();
  return { ok: res.ok, status: res.status, text, contentType };
}

async function fetchSectionEntries(deps: EdgeMcpDeps, section: string, lang: string): Promise<LlmsEntry[]> {
  const sections = section === "all" ? ["docs", "blogs", "ebooks"] : [section];
  const langPrefix = lang === "en" ? "/en" : "";

  const results = await Promise.all(
    sections.map(async (sec) => {
      const target = deps.pagesOrigin + "/" + sec + langPrefix + "/llms.txt";
      try {
        const res = await fetchEdgeText(deps.fetchFn, target);
        if (!res.ok) {
          return [];
        }
        return parseLlmsTxt(res.text, sec, deps.canonicalOrigin);
      } catch {
        return [];
      }
    }),
  );
  return results.flat();
}

async function executeEdgeReadTool(
  deps: EdgeMcpDeps,
  name: string,
  args: Record<string, unknown>,
): Promise<{ ok: true; data: unknown } | { ok: false; error: string }> {
  switch (name) {
    case "list_content_sections": {
      const base = deps.canonicalOrigin.replace(/\/+$/, "");
      return {
        ok: true,
        data: {
          mode: deps.originUrl ? "hybrid" : "edge-readonly",
          canonical_origin: base,
          mcp_endpoint: base + "/mcp",
          sections: [
            {
              section: "docs",
              url: base + "/docs/",
              llms_txt: base + "/docs/llms.txt",
              navigation_json: base + "/docs/navigation.json",
              sitemap_xml: base + "/docs/sitemap.xml",
            },
            {
              section: "blogs",
              url: base + "/blogs/",
              llms_txt: base + "/blogs/llms.txt",
              navigation_json: base + "/blogs/navigation.json",
              sitemap_xml: base + "/blogs/sitemap.xml",
            },
            {
              section: "ebooks",
              url: base + "/ebooks/",
              llms_txt: base + "/ebooks/llms.txt",
              navigation_json: base + "/ebooks/navigation.json",
              sitemap_xml: base + "/ebooks/sitemap.xml",
            },
          ],
        },
      };
    }

    case "get_navigation": {
      const section =
        typeof args.section === "string" && ["docs", "blogs", "ebooks"].includes(args.section)
          ? args.section
          : "docs";
      const lang = args.lang === "en" ? "en" : "zh";
      const langPrefix = lang === "en" ? "/en" : "";
      const target = deps.pagesOrigin + "/" + section + langPrefix + "/navigation.json";
      try {
        const res = await fetchEdgeText(deps.fetchFn, target);
        if (!res.ok) {
          return {
            ok: false,
            error: "navigation.json not available for /" + section + langPrefix + "/ (HTTP " + res.status + ")",
          };
        }
        return {
          ok: true,
          data: {
            section,
            lang,
            source: deps.canonicalOrigin + "/" + section + langPrefix + "/navigation.json",
            navigation: JSON.parse(res.text),
          },
        };
      } catch (err) {
        return {
          ok: false,
          error: "failed to fetch navigation.json: " + (err instanceof Error ? err.message : String(err)),
        };
      }
    }

    case "list_articles": {
      const section =
        typeof args.section === "string" && ["all", "docs", "blogs", "ebooks"].includes(args.section)
          ? args.section
          : "docs";
      const lang = args.lang === "en" ? "en" : "zh";
      const prefix = typeof args.prefix === "string" ? args.prefix.trim() : "";
      const rawLimit = typeof args.limit === "number" ? args.limit : 50;
      const limit = Math.max(1, Math.min(200, Math.floor(rawLimit)));

      let entries = await fetchSectionEntries(deps, section, lang);
      if (prefix) {
        entries = entries.filter((e) => e.path.startsWith(prefix));
      }
      const total = entries.length;
      const sliced = entries.slice(0, limit);
      return {
        ok: true,
        data: {
          section,
          lang,
          total,
          returned: sliced.length,
          truncated: total > sliced.length,
          articles: sliced,
        },
      };
    }

    case "search_content": {
      const query = typeof args.query === "string" ? args.query.trim() : "";
      if (!query) {
        return { ok: false, error: "query is required" };
      }
      const section =
        typeof args.section === "string" && ["all", "docs", "blogs", "ebooks"].includes(args.section)
          ? args.section
          : "all";
      const lang = args.lang === "en" ? "en" : "zh";
      const rawLimit = typeof args.limit === "number" ? args.limit : 20;
      const limit = Math.max(1, Math.min(100, Math.floor(rawLimit)));

      const entries = await fetchSectionEntries(deps, section, lang);
      const q = query.toLowerCase();
      const scored = entries
        .map((entry) => {
          let score = 0;
          if (entry.title.toLowerCase().includes(q)) score += 10;
          if (entry.description.toLowerCase().includes(q)) score += 6;
          if (entry.path.toLowerCase().includes(q)) score += 4;
          return { ...entry, score };
        })
        .filter((e) => e.score > 0)
        .sort((a, b) => b.score - a.score || a.path.localeCompare(b.path));

      return {
        ok: true,
        data: {
          query,
          section,
          lang,
          total: scored.length,
          returned: Math.min(scored.length, limit),
          hits: scored.slice(0, limit),
        },
      };
    }

    case "read_article": {
      const rawPath = typeof args.path === "string" ? args.path : "";
      const cleanPath = normalizePublicContentPath(rawPath, deps.canonicalOrigin);
      if (!cleanPath) {
        return { ok: false, error: "invalid path: must be a safe URL path under /docs/, /blogs/, or /ebooks/" };
      }
      const redirected = resolveLegacyDocRedirect(cleanPath);
      const effectivePath = redirected ?? cleanPath;
      const basePath = effectivePath.replace(/\/+$/, "");
      const mdTarget = deps.pagesOrigin + basePath + "/index.md";
      try {
        const res = await fetchEdgeText(deps.fetchFn, mdTarget);
        const isHtml = /^(?:text\/html|application\/xhtml\+xml)(?:\s*;|$)/i.test(res.contentType);
        if (!res.ok || isHtml) {
          return { ok: false, error: "markdown not found for " + effectivePath + " (HTTP " + res.status + ")" };
        }
        const byteLength = new TextEncoder().encode(res.text).byteLength;
        const normalizedOut = effectivePath.endsWith("/") ? effectivePath : effectivePath + "/";
        try {
          deps.onArticleRead?.(normalizedOut);
        } catch {
          // Never let analytics hooks affect MCP responses.
        }
        return {
          ok: true,
          data: {
            path: normalizedOut,
            canonical_url: deps.canonicalOrigin.replace(/\/+$/, "") + normalizedOut,
            redirected_from: redirected ? cleanPath : undefined,
            estimated_tokens: Math.max(1, Math.ceil(byteLength / 4)),
            markdown: res.text,
          },
        };
      } catch (err) {
        return {
          ok: false,
          error: "failed to fetch article markdown: " + (err instanceof Error ? err.message : String(err)),
        };
      }
    }

    case "resolve_redirect": {
      const rawPath = typeof args.path === "string" ? args.path.trim() : "";
      if (!rawPath) {
        return { ok: false, error: "path is required" };
      }
      const target = resolveLegacyDocRedirect(rawPath);
      return {
        ok: true,
        data: {
          path: rawPath,
          redirected: target !== null,
          target,
        },
      };
    }

    default:
      return { ok: false, error: "unknown edge tool " + name };
  }
}

async function forwardToOrigin(deps: EdgeMcpDeps, rawBody: string, authHeader: string): Promise<Response | null> {
  if (!deps.originUrl) {
    return null;
  }
  const timeout = deps.originTimeoutMs ?? DEFAULT_ORIGIN_TIMEOUT_MS;
  try {
    const upstream = await deps.fetchFn(deps.originUrl, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json",
        Authorization: authHeader,
        "MCP-Protocol-Version": MCP_PROTOCOL_VERSION,
      },
      body: rawBody,
      signal: AbortSignal.timeout(timeout),
    });
    const body = await upstream.text();
    const headers = mcpCorsHeaders({
      "Content-Type": upstream.headers.get("Content-Type") ?? "application/json; charset=utf-8",
      "Cache-Control": "no-store",
      "X-MCP-Dispatch": "origin-hybrid",
    });
    return new Response(body, { status: upstream.status, headers });
  } catch {
    return null;
  }
}

function shouldDispatchToOrigin(toolName: string, args: Record<string, unknown>): boolean {
  if (!EDGE_READONLY_TOOL_NAMES.has(toolName)) {
    return true;
  }
  if (
    toolName === "read_article" &&
    typeof args.path === "string" &&
    !args.path.trim().startsWith("/") &&
    !/^https?:\/\//i.test(args.path.trim())
  ) {
    return true;
  }
  return false;
}

export async function handleMcpRequest(request: Request, deps: EdgeMcpDeps): Promise<Response> {
  if (request.method === "OPTIONS") {
    return new Response(null, { status: 204, headers: mcpCorsHeaders() });
  }

  const mode = deps.originUrl ? "hybrid" : "edge-readonly";

  if (request.method === "GET") {
    return jsonResponse(
      buildMcpServerCard(deps.canonicalOrigin, {
        CONTENT_PAGES_ORIGIN: deps.pagesOrigin,
        CANONICAL_ORIGIN: deps.canonicalOrigin,
        MCP_ORIGIN_URL: deps.originUrl,
      }),
      200,
      { "X-MCP-Dispatch": mode },
    );
  }

  if (request.method !== "POST") {
    return rpcError(null, -32600, "method not allowed; use POST /mcp", 405);
  }

  let rawBody: string;
  let rpc: RPCRequest;
  try {
    rawBody = await request.text();
    rpc = JSON.parse(rawBody) as RPCRequest;
  } catch {
    return rpcError(null, -32700, "parse error: invalid JSON payload", 400);
  }

  if (rpc.jsonrpc && rpc.jsonrpc !== "2.0") {
    return rpcError(rpc.id, -32600, "jsonrpc must be 2.0", 400);
  }
  const method = typeof rpc.method === "string" ? rpc.method.trim() : "";
  if (!method) {
    return rpcError(rpc.id, -32600, "method is required", 400);
  }

  if ((rpc.id === undefined || rpc.id === null) && method.startsWith("notifications/")) {
    return new Response(null, { status: 202, headers: mcpCorsHeaders({ "X-MCP-Dispatch": mode }) });
  }

  const authHeader = request.headers.get("Authorization")?.trim() ?? "";
  const hasBearer = /^Bearer\s+\S+/i.test(authHeader);

  switch (method) {
    case "initialize": {
      return jsonResponse(
        {
          jsonrpc: "2.0",
          id: rpc.id ?? null,
          result: {
            protocolVersion: MCP_PROTOCOL_VERSION,
            capabilities: { tools: { listChanged: false } },
            serverInfo: {
              name: MCP_SERVER_NAME,
              version: MCP_SERVER_VERSION,
            },
            instructions:
              mode === "hybrid"
                ? "XWorkTech Content Edge MCP (mode=hybrid). Public read-only tools execute at Cloudflare edge with zero auth; authenticated requests with Bearer token dispatch write/planning tools to the control-plane origin."
                : "XWorkTech Content Edge MCP (mode=edge-readonly). Public read-only access to published docs, blogs, ebooks, navigation, and redirects.",
          },
        },
        200,
        { "X-MCP-Dispatch": mode },
      );
    }

    case "ping": {
      return jsonResponse({ jsonrpc: "2.0", id: rpc.id ?? null, result: {} }, 200, { "X-MCP-Dispatch": "edge-readonly" });
    }

    case "tools/list": {
      if (mode === "hybrid" && hasBearer) {
        const proxied = await forwardToOrigin(deps, rawBody, authHeader);
        if (proxied && proxied.status < 500) {
          return proxied;
        }
        return jsonResponse(
          { jsonrpc: "2.0", id: rpc.id ?? null, result: { tools: EDGE_READONLY_TOOLS } },
          200,
          { "X-MCP-Dispatch": "edge-fallback" },
        );
      }
      return jsonResponse(
        { jsonrpc: "2.0", id: rpc.id ?? null, result: { tools: EDGE_READONLY_TOOLS } },
        200,
        { "X-MCP-Dispatch": "edge-readonly" },
      );
    }

    case "tools/call": {
      const params = rpc.params ?? {};
      const toolName = typeof params.name === "string" ? params.name.trim() : "";
      const args = (params.arguments && typeof params.arguments === "object" ? params.arguments : {}) as Record<string, unknown>;
      if (!toolName) {
        return rpcError(rpc.id, -32602, "tool name is required", 400);
      }

      if (EDGE_READONLY_TOOL_NAMES.has(toolName) && !(mode === "hybrid" && hasBearer && shouldDispatchToOrigin(toolName, args))) {
        const res = await executeEdgeReadTool(deps, toolName, args);
        return res.ok ? rpcToolSuccess(rpc.id, res.data, "edge-readonly") : rpcToolError(rpc.id, res.error, "edge-readonly");
      }

      if (mode === "hybrid" && hasBearer) {
        const proxied = await forwardToOrigin(deps, rawBody, authHeader);
        if (proxied) {
          return proxied;
        }
        return rpcError(
          rpc.id,
          -32002,
          "MCP control-plane origin is unavailable; edge read-only tools remain available",
          502,
          { "X-MCP-Dispatch": "edge-fallback" },
        );
      }

      if (KNOWN_WRITE_TOOLS.has(toolName)) {
        const msg =
          mode === "hybrid"
            ? 'write tool "' + toolName + '" requires Bearer authentication'
            : 'write tool "' + toolName + '" is not available on the public edge-readonly MCP endpoint';
        return rpcError(rpc.id, -32003, msg, 403, { "X-MCP-Dispatch": "edge-readonly" });
      }

      return rpcError(rpc.id, -32601, 'unknown tool "' + toolName + '"', 404, { "X-MCP-Dispatch": "edge-readonly" });
    }

    default:
      return rpcError(rpc.id, -32601, 'unsupported method "' + method + '"', 404);
  }
}
