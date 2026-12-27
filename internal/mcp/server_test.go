package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"docs.svc.plus/internal/mcp"
)

func setupFixtureWorkspace(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	knowledge := filepath.Join(root, "knowledge")
	redirectsFile := filepath.Join(root, "redirects-map.json")
	redirectsTS := filepath.Join(root, "redirects.ts")

	mustWrite := func(rel, content string) {
		p := filepath.Join(knowledge, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("IGNORE.md", "# IGNORE\n\n\x60\x60\x60ignore-rules:exclude\ninternal/**\n**/*-draft.md\n\x60\x60\x60\n\n\x60\x60\x60ignore-rules:noindex\n**/AGENTS.md\n\x60\x60\x60\n")

	mustWrite("docs/navigation.zh.yaml", `title: XWorkTech 文档
description: 产品与架构文档
sections:
  - title: XWorkmate
    items:
      - title: XWorkmate 总览
        href: /docs/xworkmate/overview
  - title: 架构白皮书
    items:
      - title: 平台白皮书
        href: /docs/whitepapers/platform
`)

	mustWrite("docs/xworkmate/overview.zh.md", `---
title: XWorkmate 桌面工作台总览
description: XWorkmate 桌面端核心能力说明。
entity: xworkmate
doc_type: guide
lang: zh
status: published
weight: 10
tags:
  - xworkmate
  - desktop
---

# XWorkmate 桌面工作台总览

介绍段落。

## 核心架构

旧架构说明。

## 快速开始

安装步骤。
`)

	mustWrite("content/00-global/launch.zh.md", `---
title: XWorkTech 平台发布公告
description: 面向开发者的云中立内容服务发布。
entity: open-platform
doc_type: blog
lang: zh
status: published
tags:
  - release
---

# XWorkTech 平台发布公告

这是一篇测试博客文章，包含 MCP 关键词。
`)

	mustWrite("internal/secret.md", "# Internal Secret\n")

	if err := os.WriteFile(redirectsFile, []byte("{\n  \"/docs/old-page/\": \"/docs/xworkmate/overview/\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	return knowledge, redirectsFile, redirectsTS
}

func callHTTP(t *testing.T, handler http.Handler, token string, req mcp.RPCRequest) (*httptest.ResponseRecorder, mcp.RPCResponse) {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	if token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httpReq)

	var resp mcp.RPCResponse
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response (status=%d, body=%s): %v", rec.Code, rec.Body.String(), err)
		}
	}
	return rec, resp
}

func callToolJSON(t *testing.T, handler http.Handler, token, name string, args map[string]any) (int, mcp.RPCResponse, map[string]any) {
	t.Helper()
	rawArgs, _ := json.Marshal(args)
	params, _ := json.Marshal(map[string]any{
		"name":      name,
		"arguments": json.RawMessage(rawArgs),
	})
	rec, resp := callHTTP(t, handler, token, mcp.RPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/call",
		Params:  params,
	})
	if resp.Error != nil {
		return rec.Code, resp, nil
	}
	resBytes, _ := json.Marshal(resp.Result)
	var toolRes mcp.CallToolResult
	if err := json.Unmarshal(resBytes, &toolRes); err != nil {
		t.Fatalf("unmarshal CallToolResult: %v", err)
	}
	if toolRes.IsError {
		return rec.Code, resp, map[string]any{"_isError": true, "_text": toolRes.Content[0].Text}
	}
	var structured map[string]any
	if len(toolRes.Content) > 0 {
		_ = json.Unmarshal([]byte(toolRes.Content[0].Text), &structured)
	}
	return rec.Code, resp, structured
}

func TestProtocolInitializeListAuthAndReadOnly(t *testing.T) {
	knowledge, redirectsFile, redirectsTS := setupFixtureWorkspace(t)
	srv, err := mcp.NewServer(mcp.Config{
		KnowledgeDir:    knowledge,
		RedirectsFile:   redirectsFile,
		RedirectsTSFile: redirectsTS,
		WriteToken:      "top-secret-write",
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.HTTPHandler()

	// 1. Server card discovery
	cardRec := httptest.NewRecorder()
	h.ServeHTTP(cardRec, httptest.NewRequest(http.MethodGet, "/.well-known/mcp/server-card.json", nil))
	if cardRec.Code != http.StatusOK || !strings.Contains(cardRec.Body.String(), "streamable-http") {
		t.Fatalf("unexpected server card: code=%d body=%s", cardRec.Code, cardRec.Body.String())
	}

	// 2. Unauthenticated initialize + tools/list -> only read-only tools visible
	rec, initResp := callHTTP(t, h, "", mcp.RPCRequest{JSONRPC: "2.0", ID: 1, Method: "initialize"})
	if rec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: code=%d err=%+v", rec.Code, initResp.Error)
	}
	_, listUnauth := callHTTP(t, h, "", mcp.RPCRequest{JSONRPC: "2.0", ID: 2, Method: "tools/list"})
	listBytes, _ := json.Marshal(listUnauth.Result)
	if strings.Contains(string(listBytes), "create_article") {
		t.Fatalf("unauthenticated tools/list must not expose write tools: %s", string(listBytes))
	}
	if !strings.Contains(string(listBytes), "list_content_tree") {
		t.Fatalf("unauthenticated tools/list missing read tools: %s", string(listBytes))
	}

	// 3. Unauthenticated write call is rejected with 403
	code, resp, _ := callToolJSON(t, h, "", "create_article", map[string]any{
		"path":  "docs/xworkmate/new.zh.md",
		"title": "New Doc",
		"body":  "# New Doc\n",
	})
	if code != http.StatusForbidden || resp.Error == nil || resp.Error.Code != mcp.ErrCodeForbidden {
		t.Fatalf("expected 403 forbidden for unauthenticated write, got code=%d resp=%+v", code, resp)
	}

	// 4. Wrong token rejected
	code, resp, _ = callToolJSON(t, h, "wrong-token", "create_article", map[string]any{
		"path":  "docs/xworkmate/new.zh.md",
		"title": "New Doc",
		"body":  "# New Doc\n",
	})
	if code != http.StatusForbidden || resp.Error == nil {
		t.Fatalf("expected 403 for wrong write token, got code=%d", code)
	}

	// 5. Authenticated tools/list exposes write tools
	_, listAuth := callHTTP(t, h, "top-secret-write", mcp.RPCRequest{JSONRPC: "2.0", ID: 3, Method: "tools/list"})
	listAuthBytes, _ := json.Marshal(listAuth.Result)
	if !strings.Contains(string(listAuthBytes), "create_article") || !strings.Contains(string(listAuthBytes), "move_article") {
		t.Fatalf("authenticated tools/list should expose write tools: %s", string(listAuthBytes))
	}

	// 6. Read-only mode blocks write even with valid token
	roSrv, err := mcp.NewServer(mcp.Config{
		KnowledgeDir: knowledge,
		ReadOnly:     true,
		WriteToken:   "top-secret-write",
	})
	if err != nil {
		t.Fatal(err)
	}
	code, resp, _ = callToolJSON(t, roSrv.HTTPHandler(), "top-secret-write", "create_article", map[string]any{
		"path":  "docs/xworkmate/ro.zh.md",
		"title": "RO",
		"body":  "# RO\n",
	})
	if code != http.StatusForbidden || resp.Error == nil {
		t.Fatalf("read-only mode must block writes even with valid token, got code=%d", code)
	}
}

func TestReadAndPlanTools(t *testing.T) {
	knowledge, redirectsFile, _ := setupFixtureWorkspace(t)
	srv, err := mcp.NewServer(mcp.Config{
		KnowledgeDir:  knowledge,
		RedirectsFile: redirectsFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.HTTPHandler()

	_, _, tree := callToolJSON(t, h, "", "list_content_tree", map[string]any{"section": "all"})
	if int(tree["total"].(float64)) != 2 {
		t.Fatalf("expected 2 public articles (docs + blogs), got %v", tree["total"])
	}

	_, _, search := callToolJSON(t, h, "", "search_content", map[string]any{"query": "MCP"})
	if int(search["total"].(float64)) != 1 {
		t.Fatalf("expected 1 search hit for MCP, got %v", search["total"])
	}

	_, _, article := callToolJSON(t, h, "", "read_article", map[string]any{"url": "/docs/xworkmate/overview/"})
	if article["path"] != "docs/xworkmate/overview.zh.md" {
		t.Fatalf("expected docs/xworkmate/overview.zh.md, got %v", article["path"])
	}

	_, _, planConflict := callToolJSON(t, h, "", "plan_content_change", map[string]any{
		"target_path": "docs/xworkmate/overview.zh.md",
		"frontmatter": map[string]any{"title": "XWorkmate 桌面工作台总览"},
	})
	if planConflict["ready_to_publish"].(bool) {
		t.Fatalf("expected ready_to_publish=false for existing path")
	}

	_, _, planOK := callToolJSON(t, h, "", "plan_content_change", map[string]any{
		"target_path": "docs/xworkmate/mcp-setup.zh.md",
		"frontmatter": map[string]any{
			"title":       "XWorkmate MCP 接入与权限配置指南",
			"description": "说明如何通过 MCP 连接本地知识库。",
			"entity":      "xworkmate",
			"doc_type":    "guide",
			"lang":        "zh",
			"status":      "published",
		},
	})
	if !planOK["ready_to_publish"].(bool) || planOK["public_url"] != "/docs/xworkmate/mcp-setup/" {
		t.Fatalf("unexpected planOK: %+v", planOK)
	}

	_, _, redirs := callToolJSON(t, h, "", "list_redirects", map[string]any{"prefix": "/docs/"})
	if int(redirs["total"].(float64)) != 1 {
		t.Fatalf("expected 1 redirect, got %v", redirs["total"])
	}
	_, _, ign := callToolJSON(t, h, "", "get_ignore_rules", map[string]any{})
	if len(ign["exclude"].([]any)) != 2 {
		t.Fatalf("expected 2 exclude rules, got %v", ign["exclude"])
	}
}

func TestWriteToolsDryRunAndMutations(t *testing.T) {
	knowledge, redirectsFile, redirectsTS := setupFixtureWorkspace(t)
	token := "write-ok"
	srv, err := mcp.NewServer(mcp.Config{
		KnowledgeDir:    knowledge,
		RedirectsFile:   redirectsFile,
		RedirectsTSFile: redirectsTS,
		WriteToken:      token,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.HTTPHandler()

	// 1. Path traversal rejected
	_, _, trav := callToolJSON(t, h, token, "create_article", map[string]any{
		"path":  "../escape.md",
		"title": "Escape",
		"body":  "# Escape\n",
	})
	if trav["_isError"] != true {
		t.Fatalf("expected path traversal error, got %+v", trav)
	}

	// 2. IGNORE.md excluded path rejected unless allow_ignored=true
	_, _, ignErr := callToolJSON(t, h, token, "create_article", map[string]any{
		"path":  "docs/xworkmate/foo-draft.md",
		"title": "Draft Doc",
		"body":  "# Draft\n",
	})
	if ignErr["_isError"] != true {
		t.Fatalf("expected IGNORE.md exclusion error, got %+v", ignErr)
	}

	// 3. create_article dry_run does not write to disk
	_, _, dryCreate := callToolJSON(t, h, token, "create_article", map[string]any{
		"path":        "docs/xworkmate/mcp-guide.zh.md",
		"title":       "XWorkmate MCP 接入指南",
		"description": "配置与调用说明。",
		"entity":      "xworkmate",
		"doc_type":    "guide",
		"lang":        "zh",
		"body":        "# XWorkmate MCP 接入指南\n\n## 安装\n\n运行命令。\n",
		"dry_run":     true,
	})
	if dryCreate["written"].(bool) {
		t.Fatalf("dry_run must not write")
	}
	if _, err := os.Stat(filepath.Join(knowledge, "docs/xworkmate/mcp-guide.zh.md")); !os.IsNotExist(err) {
		t.Fatalf("dry_run created file on disk")
	}

	// 4. create_article real write
	_, _, created := callToolJSON(t, h, token, "create_article", map[string]any{
		"path":        "docs/xworkmate/mcp-guide.zh.md",
		"title":       "XWorkmate MCP 接入指南",
		"description": "配置与调用说明。",
		"entity":      "xworkmate",
		"doc_type":    "guide",
		"lang":        "zh",
		"body":        "# XWorkmate MCP 接入指南\n\n## 安装\n\n运行命令。\n",
	})
	if !created["written"].(bool) || created["public_url"] != "/docs/xworkmate/mcp-guide/" {
		t.Fatalf("unexpected create result: %+v", created)
	}

	// 5. update_article patch_section
	_, _, patched := callToolJSON(t, h, token, "update_article", map[string]any{
		"path":            "docs/xworkmate/overview.zh.md",
		"mode":            "patch_section",
		"section_heading": "核心架构",
		"content":         "新架构说明：支持边缘只读 + 本机认证 MCP 混合调度。",
	})
	if !patched["written"].(bool) {
		t.Fatalf("patch_section failed: %+v", patched)
	}
	ovBytes, _ := os.ReadFile(filepath.Join(knowledge, "docs/xworkmate/overview.zh.md"))
	if !strings.Contains(string(ovBytes), "边缘只读") || !strings.Contains(string(ovBytes), "## 快速开始") {
		t.Fatalf("patch_section corrupted content:\n%s", string(ovBytes))
	}

	// 6. update_metadata batch without modifying body
	_, _, metaRes := callToolJSON(t, h, token, "update_metadata", map[string]any{
		"updates": []map[string]any{
			{
				"path": "docs/xworkmate/overview.zh.md",
				"fields": map[string]any{
					"title":     "XWorkmate 产品总览",
					"linkTitle": "产品总览",
					"weight":    5,
				},
			},
		},
	})
	if !metaRes["written"].(bool) {
		t.Fatalf("update_metadata failed: %+v", metaRes)
	}
	ovBytes2, _ := os.ReadFile(filepath.Join(knowledge, "docs/xworkmate/overview.zh.md"))
	if !strings.Contains(string(ovBytes2), "linkTitle: 产品总览") || !strings.Contains(string(ovBytes2), "安装步骤。") {
		t.Fatalf("update_metadata lost body or failed to update:\n%s", string(ovBytes2))
	}

	// 7. move_article + automatic navigation update + 301 redirect + redirects.ts sync
	_, _, moved := callToolJSON(t, h, token, "move_article", map[string]any{
		"from_path": "docs/xworkmate/overview.zh.md",
		"to_path":   "docs/xworkmate/getting-started.zh.md",
	})
	if !moved["written"].(bool) || !moved["redirect_added"].(bool) {
		t.Fatalf("move_article failed: %+v", moved)
	}
	navBytes, _ := os.ReadFile(filepath.Join(knowledge, "docs/navigation.zh.yaml"))
	if !strings.Contains(string(navBytes), "/docs/xworkmate/getting-started") {
		t.Fatalf("navigation not updated on move:\n%s", string(navBytes))
	}
	redirBytes, _ := os.ReadFile(redirectsFile)
	if !strings.Contains(string(redirBytes), `"/docs/xworkmate/overview/": "/docs/xworkmate/getting-started/"`) {
		t.Fatalf("301 redirect not appended:\n%s", string(redirBytes))
	}
	tsBytes, _ := os.ReadFile(redirectsTS)
	if !strings.Contains(string(tsBytes), "/docs/xworkmate/getting-started/") {
		t.Fatalf("redirects.ts not synced:\n%s", string(tsBytes))
	}

	// 8. update_navigation upsert_section + upsert_item
	_, _, navUp := callToolJSON(t, h, token, "update_navigation", map[string]any{
		"lang":          "zh",
		"action":        "upsert_section",
		"section_title": "解决方案合集",
	})
	if !navUp["written"].(bool) || int(navUp["section_count"].(float64)) != 3 {
		t.Fatalf("upsert_section failed: %+v", navUp)
	}
	_, _, navItem := callToolJSON(t, h, token, "update_navigation", map[string]any{
		"lang":          "zh",
		"action":        "upsert_item",
		"section_title": "解决方案合集",
		"item_title":    "MCP 接入指南",
		"item_href":     "/docs/xworkmate/mcp-guide",
	})
	if !navItem["written"].(bool) {
		t.Fatalf("upsert_item failed: %+v", navItem)
	}

	// 9. add_redirects cycle rejection
	_, _, cycErr := callToolJSON(t, h, token, "add_redirects", map[string]any{
		"rules": []map[string]any{
			{"from": "/docs/xworkmate/getting-started/", "to": "/docs/xworkmate/overview/"},
		},
	})
	if cycErr["_isError"] != true {
		t.Fatalf("expected cycle detection error, got %+v", cycErr)
	}

	// 10. update_ignore_rules preserves prose
	_, _, ignUp := callToolJSON(t, h, token, "update_ignore_rules", map[string]any{
		"add_exclude": []string{"scratch/**"},
	})
	if !ignUp["written"].(bool) {
		t.Fatalf("update_ignore_rules failed: %+v", ignUp)
	}
	ignBytes, _ := os.ReadFile(filepath.Join(knowledge, "IGNORE.md"))
	if !strings.Contains(string(ignBytes), "scratch/**") || !strings.Contains(string(ignBytes), "# IGNORE") {
		t.Fatalf("IGNORE.md update failed:\n%s", string(ignBytes))
	}
}

func TestStdioTransportAndGitPrepareChange(t *testing.T) {
	knowledge, _, _ := setupFixtureWorkspace(t)

	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", knowledge}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "test@xworktech.com")
	run("config", "user.name", "Test Agent")
	run("add", "-A")
	run("commit", "-m", "initial")

	srv, err := mcp.NewServer(mcp.Config{
		KnowledgeDir: knowledge,
		EnableGit:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git_prepare_change","arguments":{"action":"create_branch","branch":"feat/mcp-test"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_article","arguments":{"path":"docs/xworkmate/stdio-doc.zh.md","title":"XWorkmate Stdio 测试文档","body":"# XWorkmate Stdio 测试文档\n"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"git_prepare_change","arguments":{"action":"commit","message":"docs: add stdio test doc"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[3], "\"commit\"") {
		t.Fatalf("expected commit SHA in final stdio response: %s", lines[3])
	}
}
