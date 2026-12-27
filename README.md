# XWorkTech Content Service (Static Pages + Cloudflare Edge)

`shipyard-kit/content-service` is a **GitOps event-triggered static site builder and Cloudflare edge layer**. It renders Markdown and catalog files from [`shipyard-kit/knowledge`](https://github.com/shipyard-kit/knowledge) into static HTML/Markdown/RSS/sitemap bundles deployed to **Cloudflare Pages** (`xworktech-content-pages`) and served via a **Cloudflare Worker** (`content-service-edge`).

The legacy long-running Go HTTP server (`docs-svc`), Docker/Cloud Run pipelines, database probes, Datadog/OpenTelemetry instrumentation, and in-container Git sync have been retired.

## Public Surfaces

| Route | Source in `shipyard-kit/knowledge` | Builder |
| --- | --- | --- |
| `/docs/` & `/docs/*` | `docs/**` | `cmd/static-export` + `internal/pages` |
| `/blogs/` & `/blogs/*` | `content/**` | `cmd/oink-sync` + `sites/blogs-oink` (Hugo OINK v1.8.0) |
| `/ebooks/` | `ebooks/catalog.json` (+ optional `ebooks/index.md` / `README.md`) | `cmd/static-export` + `internal/pages` |

Legacy redirects:
- `/blog`, `/blog/*` → `301 /blogs/`, `/blogs/*`

## GitOps Event Flow

1. A commit lands on `shipyard-kit/knowledge` `main` touching `content/**`, `docs/**`, or `ebooks/**`.
2. `publish-content-release.yml` dispatches `repository_dispatch` (`event_type: content-updated`) to `shipyard-kit/content-service`.
3. `deploy-content-edge.yml` builds and validates the static bundle (`docs`, `blogs`, `ebooks`), deploys `content-service-edge` Worker, publishes `xworktech-content-pages`, and runs `.github/scripts/smoke-content-edge.sh`.
4. Fluxgate routes `/docs*`, `/blogs*`, `/blog*`, and `/ebooks*` on `xworktech.com` (primary entry) and `console.svc.plus` to `content-service-edge` Worker (weight 100) with direct `xworktech-content-pages.pages.dev` fallback (weight 0).

## MCP Server (Edge Read-Only + Local Authenticated Editing + Hybrid Dispatch)

- **Edge Read-Only MCP (Cloudflare Worker)**: `POST /mcp` & `GET /.well-known/mcp/server-card.json` — public, CORS-friendly, zero-auth read-only access to published docs, blogs, ebooks, navigation, and redirects. Optionally set `MCP_ORIGIN_URL` to enable hybrid dispatch for authenticated write/planning calls.
- **Local Authenticated MCP Server (Go `cmd/content-mcp`)**: supports both `stdio` and Streamable HTTP (`127.0.0.1:8788`) with Bearer token auth for content planning, creating/updating articles, batch title/metadata updates, moving articles with automatic 301 redirects, and editing `navigation.{zh,en}.yaml` / `IGNORE.md`.
- Full documentation & Agent setup examples: [`docs/MCP_SERVER.md`](docs/MCP_SERVER.md)

## Local Commands

```bash
make test         # go vet + go test -race
make test-worker  # Worker typecheck + Node unit tests
make build-pages KNOWLEDGE_REPO=../knowledge PAGES_OUT=./dist-pages
```

## License

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](https://github.com/the-shop/mitnc/blob/main/LICENSE)

- **Primary License**: [Apache-2.0](LICENSE)
- **Supplemental Addendum**: [NO CLAUDE License (`MITNC-1.0`)](LICENSE-MITNC-1.0) (upstream reference: <https://github.com/the-shop/mitnc>)
- **SPDX Expression**: `Apache-2.0 AND LicenseRef-MITNC-1.0`

The supplemental `MITNC-1.0` addendum applies to Shipyard original works and modifications only. It is a source-available addendum (not OSI-approved open source); existing upstream and third-party license notices remain intact.
