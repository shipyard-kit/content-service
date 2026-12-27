# XWorkTech Content MCP Server（边缘只读 + 本机认证编辑 + 混合调度）

`shipyard-kit/content-service` 提供标准的 **Model Context Protocol (MCP, `2025-03-26`)** 支持，采用**读写分离 + 边缘混合调度**架构，让任意外部 AI Bot、IDE Agent（Cursor / Claude Desktop / Codex / Grok Bot）按需接入：

1. **边缘公开只读模式（Cloudflare Worker `/mcp`，`edge-readonly`）**：
   - 面向所有外部 AI Bot 零鉴权开放，CORS 友好，直接读取 Cloudflare Pages 边缘静态产出的 `llms.txt`、`navigation.json`、`{path}/index.md` 及 301 重定向表，零冷启动。
   - 同时提供标准发现卡片 `GET /.well-known/mcp/server-card.json`。
   - **绝不暴露任何写工具**，所有写调用在边缘层直接返回 `403 (-32003)`。
2. **本机认证编辑管理模式（Go `cmd/content-mcp`，`stdio` 或 Streamable HTTP）**：
   - 可直接部署在本机，挂载本地 `shipyard-kit/knowledge`（及可选 `shipyard-kit/content-service`）工作区。
   - 提供完整的**规划、新建/更新文章、批量改标题/元数据、移动文章+自动追加 301 重定向、调整导航 YAML、维护 `IGNORE.md` 规则、本地 Git 分支/提交**能力。
   - 所有写工具均支持 `dry_run: true` diff 预览，内置路径防穿越、`IGNORE.md` 边界与 `CONTENT_SCHEMA.md` 校验。
3. **混合调度模式（Cloudflare Worker `hybrid`）**：
   - 在 Worker 侧配置 `MCP_ORIGIN_URL`（例如指向通过 HTTPS / Cloudflare Tunnel 暴露的本机或控制面 `content-mcp` 服务）即可自动切换为 `hybrid` 模式。
   - **未携带 `Authorization` 的请求**：全部在 Cloudflare 边缘执行只读工具，不触达源站。
   - **携带 `Authorization: Bearer <token>` 的请求**：公开只读工具继续走边缘（零延迟），规划/写工具透传 `Authorization` 转发至源站 `content-mcp`；若源站不可达，边缘优雅降级为 `edge-fallback` 只读服务。

---

## 一、边缘公开只读接入（外部 AI Bot 直接可用）

- **Endpoint**: `https://xworktech.com/mcp`（Streamable HTTP, JSON-RPC 2.0）
- **Discovery Card**: `https://xworktech.com/.well-known/mcp/server-card.json`
- **鉴权**: 无需鉴权（公开只读）

### 边缘只读工具清单（6 个）

| Tool | 说明 | 主要参数 |
| --- | --- | --- |
| `list_content_sections` | 列出 `/docs/`、`/blogs/`、`/ebooks/` 入口与 `llms.txt` / `navigation.json` / `sitemap.xml` | 无 |
| `get_navigation` | 从边缘读取发布的 `navigation.json` 目录树 | `section` (`docs\|blogs\|ebooks`), `lang` (`zh\|en`) |
| `list_articles` | 解析 `/{section}/llms.txt` 列出已发布文章及规范 URL | `section`, `lang`, `prefix`, `limit` |
| `search_content` | 在边缘按关键词检索标题、路径与摘要 | `query` (必填), `section`, `lang`, `limit` |
| `read_article` | 读取任意发布页面的纯 Markdown（`{path}/index.md`）与估算 Token 数 | `path` (必填，限 `/docs/*`、`/blogs/*`、`/ebooks/*`) |
| `resolve_redirect` | 查询旧路径是否存在 301 规范重定向 | `path` (必填) |

### 快速验证（curl）

```bash
curl -sS https://xworktech.com/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

---

## 二、本机部署：认证编辑管理模式（Go `cmd/content-mcp`）

### 1. 本机一键启动（Streamable HTTP + Bearer Token）

```bash
# 方式 A：使用 Makefile 一键启动（默认监听 127.0.0.1:8788）
export MCP_KNOWLEDGE_DIR=/path/to/knowledge
export MCP_CONTENT_SERVICE_DIR=/path/to/content-service
export MCP_WRITE_TOKEN="replace-with-strong-random-token"
make run-mcp-http

# 方式 B：直接运行二进制 / go run
go run ./cmd/content-mcp \
  --transport http \
  --listen 127.0.0.1:8788 \
  --knowledge-dir /path/to/knowledge \
  --content-service-dir /path/to/content-service \
  --write-token "$MCP_WRITE_TOKEN" \
  --enable-git
```

健康检查与发现卡片：
- `GET http://127.0.0.1:8788/healthz`
- `GET http://127.0.0.1:8788/.well-known/mcp/server-card.json`
- `POST http://127.0.0.1:8788/mcp`（写操作需携带 `Authorization: Bearer $MCP_WRITE_TOKEN`）

### 2. 本机 `stdio` 模式（Cursor / Claude Desktop / Codex 直接拉起）

先编译二进制（或直接使用 `go run`）：

```bash
make build-mcp
# 产出 ./bin/content-mcp
```

#### Cursor / Claude Desktop / Codex 配置示例（`stdio`）

```json
{
  "mcpServers": {
    "xworktech-content-local": {
      "command": "/path/to/content-service/bin/content-mcp",
      "args": [
        "--transport", "stdio",
        "--knowledge-dir", "/path/to/knowledge",
        "--content-service-dir", "/path/to/content-service",
        "--enable-git"
      ]
    }
  }
}
```

#### 任意外部 Agent 配置示例（Streamable HTTP：边缘公开只读 + 本机认证管理）

```json
{
  "mcpServers": {
    "xworktech-content-edge-readonly": {
      "type": "streamable-http",
      "url": "https://xworktech.com/mcp"
    },
    "xworktech-content-local-admin": {
      "type": "streamable-http",
      "url": "http://127.0.0.1:8788/mcp",
      "headers": {
        "Authorization": "Bearer ${MCP_WRITE_TOKEN}"
      }
    }
  }
}
```

---

## 三、混合调度配置（Cloudflare Worker + 本机/控制面源站）

将本机 `content-mcp` 通过 Cloudflare Tunnel（如 `cloudflared tunnel --url http://127.0.0.1:8788`）或内网 HTTPS 网关暴露为 `https://mcp-origin.example.com/mcp` 后，在 Worker 环境变量中设置：

```toml
# workers/content-edge/wrangler.toml 或 Cloudflare Dashboard Secret/Vars
MCP_ORIGIN_URL = "https://mcp-origin.example.com/mcp"
MCP_ORIGIN_TIMEOUT_MS = "8000"
```

调度行为：
- 无 `Authorization`：`X-MCP-Dispatch: edge-readonly`（仅暴露 6 个公开只读工具，写工具 403）
- 有 `Authorization: Bearer ...` 且调用边缘公开只读工具：`X-MCP-Dispatch: edge-readonly`（直接边缘返回）
- 有 `Authorization: Bearer ...` 且调用写工具 / 规划工具 / `tools/list`：`X-MCP-Dispatch: origin-hybrid`（透传鉴权到源站）
- 源站离线时：`tools/list` 自动降级为边缘只读工具（`X-MCP-Dispatch: edge-fallback`），写调用返回 `502 (-32002)`

---

## 四、环境变量与 CLI 参数对照

| CLI Flag | 环境变量（优先顺序） | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--transport` | `MCP_TRANSPORT` / `CONTENT_MCP_TRANSPORT` | `stdio` | `stdio` 或 `http` |
| `--listen` | `MCP_LISTEN_ADDR` / `CONTENT_MCP_LISTEN` | `127.0.0.1:8788` | HTTP 监听地址 |
| `--knowledge-dir` / `--repo` | `MCP_KNOWLEDGE_DIR` / `CONTENT_MCP_REPO` | 必填 | 本地 `knowledge` 仓库路径 |
| `--content-service-dir` | `MCP_CONTENT_SERVICE_DIR` | 空 | 可选，自动定位 `redirects-map.json` 与 `redirects.ts` |
| `--redirects-file` | `MCP_REDIRECTS_FILE` | 空 | 手动指定 `redirects-map.json` 路径 |
| `--redirects-ts-file` | `MCP_REDIRECTS_TS_FILE` | 空 | 手动指定同步的 `redirects.ts` 路径 |
| `--base-url` | `MCP_BASE_URL` | `https://xworktech.com` | 规范站点域名 |
| `--read-only` | `MCP_READ_ONLY` | `false` | 全局只读开关（开启后隐藏并拦截所有写工具） |
| `--read-token` | `MCP_READ_TOKEN` | 空 | 可选，HTTP 只读接口 Bearer Token（空=公开读） |
| `--write-token` | `MCP_WRITE_TOKEN` | 空 | HTTP 写操作必填 Bearer Token |
| `--allow-insecure-local-write` | `MCP_ALLOW_INSECURE_LOCAL_WRITE` | `false` | 仅本地开发调试时允许无 Token HTTP 写入 |
| `--enable-git` | `MCP_ENABLE_GIT` | `false` | 启用 `git_prepare_change` 本地建分支/提交工具 |

---

## 五、Go MCP Server 完整 Tool 清单（15 个）

### 规划与只读勘察（7 个）
1. `list_content_tree` — 树形列出 `docs/`、`content/`、`ebooks/` 文章、元数据、忽略状态与发布 URL。
2. `search_content` — 按关键词、`section`、`entity`、`doc_type`、`tag`、`lang` 全文检索并返回摘要。
3. `read_article` — 按仓库相对路径或发布 URL 读取原始 frontmatter、正文、标题 TOC、忽略状态与 schema 报告。
4. `plan_content_change` — 写入前规划校验：路径冲突、301 重定向冲突、`IGNORE.md` 命中、`CONTENT_SCHEMA.md` 合规性与推荐导航归属。
5. `get_navigation` — 读取 `docs/navigation.{zh,en}.yaml` 结构与条目统计。
6. `list_redirects` — 查询/过滤 `redirects-map.json` 中的 301 重定向规则。
7. `get_ignore_rules` — 读取 `IGNORE.md` 解析后的 `exclude` / `noindex` 规则与原文。

### 写入与编辑文章（2 个）
8. `create_article` — 新建文章（校验路径安全、`IGNORE.md`、frontmatter schema，支持 `dry_run`）。
9. `update_article` — 更新文章正文/元数据，支持 `replace_body`、`replace_all`、`patch_section`（按标题局部替换）、`append` 及 `frontmatter_patch`，支持 `dry_run` diff 预览。

### 调整标题与元数据（1 个）
10. `update_metadata` — 单篇或批量原子更新 `title`、`linkTitle`、`description`、`weight`、`tags`、`categories`、`draft`、`status` 等 frontmatter 字段（完全不改正文），支持 `dry_run`。

### 调整目录、导航、重定向与 Git（5 个）
11. `move_article` — 移动/重命名文章，自动更新 `docs/navigation.{zh,en}.yaml` 引用并追加 301 重定向（同步 `redirects-map.json` 与 `redirects.ts`），支持 `dry_run`。
12. `update_navigation` — 增删改查与重排 `docs/navigation.{zh,en}.yaml` 分组与节点（`set_navigation` / `upsert_section` / `remove_section` / `reorder_sections` / `upsert_item` / `remove_item` / `reorder_items`），支持 `dry_run`。
13. `add_redirects` — 批量新增 301 重定向（自环与循环检测、排序输出、可选同步 `redirects.ts`），支持 `dry_run`。
14. `update_ignore_rules` — 增删 `IGNORE.md` 中 `ignore-rules:exclude` / `ignore-rules:noindex` 代码块规则（保留说明文本），支持 `dry_run`。
15. `git_prepare_change` — 需显式开启 `--enable-git`：查看工作区状态、本地新建特性分支与提交（绝不自动 push）。
