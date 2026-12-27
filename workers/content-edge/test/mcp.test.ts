import test from "node:test";
import assert from "node:assert/strict";
import { createApp } from "../src/index.ts";

const PAGES_ORIGIN = "https://pages.example.test";
const CANONICAL_ORIGIN = "https://xworktech.com";

function mockPagesFetch(): typeof fetch {
  return async (input, init) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;

    if (url === PAGES_ORIGIN + "/docs/llms.txt") {
      return new Response(
        [
          "# XWorkTech Docs",
          "- [XWorkmate 总览](https://xworktech.com/docs/xworkmate/overview/): XWorkmate 桌面端核心能力说明",
          "- [Fluxgate 架构白皮书](https://xworktech.com/docs/whitepapers/fluxgate/): 边缘调度与混合 MCP 架构",
        ].join("\n"),
        { status: 200, headers: { "Content-Type": "text/plain; charset=utf-8" } },
      );
    }

    if (url === PAGES_ORIGIN + "/blogs/llms.txt") {
      return new Response(
        "- [云中立内容服务发布](https://xworktech.com/blogs/00-global/launch/): 内容服务边缘架构发布说明\n",
        { status: 200, headers: { "Content-Type": "text/plain; charset=utf-8" } },
      );
    }

    if (url === PAGES_ORIGIN + "/ebooks/llms.txt") {
      return new Response(
        "- [开源自主 AI Bot 手册](https://xworktech.com/ebooks/ai-bot-handbook/): 自建 AI Bot 实战指南\n",
        { status: 200, headers: { "Content-Type": "text/plain; charset=utf-8" } },
      );
    }

    if (url === PAGES_ORIGIN + "/docs/navigation.json") {
      return new Response(
        JSON.stringify({ sections: [{ title: "XWorkmate", items: [{ title: "总览", href: "/docs/xworkmate/overview/" }] }] }),
        { status: 200, headers: { "Content-Type": "application/json; charset=utf-8" } },
      );
    }

    if (url === PAGES_ORIGIN + "/docs/xworkmate/overview/index.md") {
      return new Response("# XWorkmate 总览\n\n这是来自 Cloudflare Pages 边缘的 Markdown 正文。\n", {
        status: 200,
        headers: { "Content-Type": "text/markdown; charset=utf-8" },
      });
    }

    if (url === "https://origin-mcp.example.test/mcp") {
      const auth = new Headers(init?.headers).get("Authorization");
      const reqBody = JSON.parse(String(init?.body ?? "{}"));
      if (auth !== "Bearer valid-origin-token") {
        return new Response(
          JSON.stringify({ jsonrpc: "2.0", id: reqBody.id ?? null, error: { code: -32003, message: "forbidden" } }),
          { status: 403, headers: { "Content-Type": "application/json" } },
        );
      }
      if (reqBody.method === "tools/list") {
        return new Response(
          JSON.stringify({
            jsonrpc: "2.0",
            id: reqBody.id,
            result: { tools: [{ name: "create_article" }, { name: "move_article" }] },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({
          jsonrpc: "2.0",
          id: reqBody.id,
          result: {
            content: [{ type: "text", text: JSON.stringify({ proxied: true, tool: reqBody.params?.name }) }],
          },
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }

    if (url === "https://unreachable-origin.example.test/mcp") {
      throw new Error("ECONNREFUSED");
    }

    return new Response("Not Found", { status: 404 });
  };
}

async function postMcp(
  app: ReturnType<typeof createApp>,
  payload: unknown,
  env: Record<string, string>,
  auth?: string,
): Promise<Response> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  if (auth) headers.Authorization = auth;
  return app.request(
    "https://xworktech.com/mcp",
    { method: "POST", headers, body: JSON.stringify(payload) },
    env,
  );
}

test("GET /.well-known/mcp/server-card.json and OPTIONS /mcp expose CORS-friendly discovery", async () => {
  const app = createApp({ fetchFn: mockPagesFetch(), cache: null });
  const env = { CONTENT_PAGES_ORIGIN: PAGES_ORIGIN, CANONICAL_ORIGIN };

  const cardRes = await app.request("https://xworktech.com/.well-known/mcp/server-card.json", {}, env);
  assert.equal(cardRes.status, 200);
  assert.equal(cardRes.headers.get("Access-Control-Allow-Origin"), "*");
  const card = (await cardRes.json()) as Record<string, unknown>;
  assert.equal(card.mode, "edge-readonly");
  assert.equal(card.endpoint, "https://xworktech.com/mcp");
  assert.deepEqual(card.tools, [
    "list_content_sections",
    "get_navigation",
    "list_articles",
    "search_content",
    "read_article",
    "resolve_redirect",
  ]);

  const optRes = await app.request("https://xworktech.com/mcp", { method: "OPTIONS" }, env);
  assert.equal(optRes.status, 204);
  assert.equal(optRes.headers.get("Access-Control-Allow-Origin"), "*");
});

test("Edge read-only MCP executes initialize, tools/list, and all 6 read tools without auth", async () => {
  const app = createApp({ fetchFn: mockPagesFetch(), cache: null });
  const env = { CONTENT_PAGES_ORIGIN: PAGES_ORIGIN, CANONICAL_ORIGIN };

  const initRes = await postMcp(app, { jsonrpc: "2.0", id: 1, method: "initialize" }, env);
  assert.equal(initRes.status, 200);
  const initJson = (await initRes.json()) as { result: { protocolVersion: string } };
  assert.equal(initJson.result.protocolVersion, "2025-03-26");

  const listRes = await postMcp(app, { jsonrpc: "2.0", id: 2, method: "tools/list" }, env);
  assert.equal(listRes.headers.get("X-MCP-Dispatch"), "edge-readonly");
  const listJson = (await listRes.json()) as { result: { tools: { name: string }[] } };
  const toolNames = listJson.result.tools.map((t) => t.name);
  assert.ok(toolNames.includes("read_article"));
  assert.ok(!toolNames.includes("create_article"));

  const searchRes = await postMcp(
    app,
    { jsonrpc: "2.0", id: 3, method: "tools/call", params: { name: "search_content", arguments: { query: "MCP" } } },
    env,
  );
  const searchJson = (await searchRes.json()) as { result: { structuredContent: { total: number; hits: { path: string }[] } } };
  assert.equal(searchJson.result.structuredContent.total, 1);
  assert.equal(searchJson.result.structuredContent.hits[0].path, "/docs/whitepapers/fluxgate/");

  const navRes = await postMcp(
    app,
    { jsonrpc: "2.0", id: 4, method: "tools/call", params: { name: "get_navigation", arguments: { section: "docs" } } },
    env,
  );
  const navJson = (await navRes.json()) as { result: { structuredContent: { navigation: { sections: unknown[] } } } };
  assert.equal(navJson.result.structuredContent.navigation.sections.length, 1);

  const readRes = await postMcp(
    app,
    { jsonrpc: "2.0", id: 5, method: "tools/call", params: { name: "read_article", arguments: { path: "/docs/xworkmate/overview/" } } },
    env,
  );
  const readJson = (await readRes.json()) as { result: { structuredContent: { markdown: string; estimated_tokens: number } } };
  assert.ok(readJson.result.structuredContent.markdown.includes("Cloudflare Pages"));
  assert.ok(readJson.result.structuredContent.estimated_tokens > 0);

  const travRes = await postMcp(
    app,
    { jsonrpc: "2.0", id: 6, method: "tools/call", params: { name: "read_article", arguments: { path: "/docs/../etc/passwd" } } },
    env,
  );
  const travJson = (await travRes.json()) as { result: { isError: boolean } };
  assert.equal(travJson.result.isError, true);

  const redirRes = await postMcp(
    app,
    {
      jsonrpc: "2.0",
      id: 7,
      method: "tools/call",
      params: { name: "resolve_redirect", arguments: { path: "/ebooks/google-2026-70-tips/" } },
    },
    env,
  );
  const redirJson = (await redirRes.json()) as { result: { structuredContent: { redirected: boolean; target: string } } };
  assert.equal(redirJson.result.structuredContent.redirected, true);
  assert.equal(redirJson.result.structuredContent.target, "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/");
});

test("Public edge-readonly mode strictly rejects write tools with 403", async () => {
  const app = createApp({ fetchFn: mockPagesFetch(), cache: null });
  const env = { CONTENT_PAGES_ORIGIN: PAGES_ORIGIN, CANONICAL_ORIGIN };

  const res = await postMcp(
    app,
    { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "create_article", arguments: { path: "docs/a.md" } } },
    env,
  );
  assert.equal(res.status, 403);
  const body = (await res.json()) as { error: { code: number; message: string } };
  assert.equal(body.error.code, -32003);
  assert.ok(body.error.message.includes("edge-readonly"));
});

test("Hybrid dispatch serves public reads at edge, forwards authenticated writes to origin, and degrades gracefully", async () => {
  const app = createApp({ fetchFn: mockPagesFetch(), cache: null });
  const hybridEnv = {
    CONTENT_PAGES_ORIGIN: PAGES_ORIGIN,
    CANONICAL_ORIGIN,
    MCP_ORIGIN_URL: "https://origin-mcp.example.test/mcp",
  };

  const unauthWrite = await postMcp(
    app,
    { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "create_article", arguments: {} } },
    hybridEnv,
  );
  assert.equal(unauthWrite.status, 403);

  const authWrite = await postMcp(
    app,
    { jsonrpc: "2.0", id: 2, method: "tools/call", params: { name: "create_article", arguments: { path: "docs/x.md" } } },
    hybridEnv,
    "Bearer valid-origin-token",
  );
  assert.equal(authWrite.status, 200);
  assert.equal(authWrite.headers.get("X-MCP-Dispatch"), "origin-hybrid");
  const authWriteJson = (await authWrite.json()) as { result: { content: { text: string }[] } };
  assert.ok(authWriteJson.result.content[0].text.includes('"proxied":true'));

  const authList = await postMcp(app, { jsonrpc: "2.0", id: 3, method: "tools/list" }, hybridEnv, "Bearer valid-origin-token");
  assert.equal(authList.status, 200);
  assert.equal(authList.headers.get("X-MCP-Dispatch"), "origin-hybrid");

  const authRead = await postMcp(
    app,
    { jsonrpc: "2.0", id: 4, method: "tools/call", params: { name: "read_article", arguments: { path: "/docs/xworkmate/overview/" } } },
    hybridEnv,
    "Bearer valid-origin-token",
  );
  assert.equal(authRead.status, 200);
  assert.equal(authRead.headers.get("X-MCP-Dispatch"), "edge-readonly");

  const downEnv = {
    CONTENT_PAGES_ORIGIN: PAGES_ORIGIN,
    CANONICAL_ORIGIN,
    MCP_ORIGIN_URL: "https://unreachable-origin.example.test/mcp",
  };
  const fallbackList = await postMcp(app, { jsonrpc: "2.0", id: 5, method: "tools/list" }, downEnv, "Bearer valid-origin-token");
  assert.equal(fallbackList.status, 200);
  assert.equal(fallbackList.headers.get("X-MCP-Dispatch"), "edge-fallback");

  const downWrite = await postMcp(
    app,
    { jsonrpc: "2.0", id: 6, method: "tools/call", params: { name: "create_article", arguments: {} } },
    downEnv,
    "Bearer valid-origin-token",
  );
  assert.equal(downWrite.status, 502);
  assert.equal(downWrite.headers.get("X-MCP-Dispatch"), "edge-fallback");
});
