SHELL := /usr/bin/env bash

KNOWLEDGE_REPO ?= ../knowledge
EBOOKS_REPO ?=
PAGES_OUT ?= ./dist-pages

.PHONY: test test-worker build-pages build-mcp run-mcp-http

test:
	go vet ./... && go test -race -count=1 ./...

test-worker:
	cd workers/content-edge && npm ci && npm run typecheck && npm test

build-pages:
	rm -rf "$(PAGES_OUT)"
	sites/build-pages.sh "$(KNOWLEDGE_REPO)" "$(PAGES_OUT)" all "$(EBOOKS_REPO)"

build-mcp:
	mkdir -p ./bin
	go build -o ./bin/content-mcp ./cmd/content-mcp

run-mcp-http:
	go run ./cmd/content-mcp --transport http --listen "$${MCP_LISTEN_ADDR:-127.0.0.1:8788}" --knowledge-dir "$(KNOWLEDGE_REPO)" --content-service-dir "."
