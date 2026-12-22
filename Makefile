SHELL := /usr/bin/env bash

KNOWLEDGE_REPO ?= ../knowledge
PAGES_OUT ?= ./dist-pages

.PHONY: test test-worker build-pages

test:
	go vet ./... && go test -race -count=1 ./...

test-worker:
	cd workers/content-edge && npm ci && npm run typecheck && npm test

build-pages:
	rm -rf "$(PAGES_OUT)"
	sites/blogs-oink/build-pages.sh "$(KNOWLEDGE_REPO)" "$(PAGES_OUT)" all
