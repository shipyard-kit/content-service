package mcp_test

import (
	"os"
	"path/filepath"
	"testing"

	"docs.svc.plus/internal/mcp"
)

func TestCNENLayoutReadAndNavigation(t *testing.T) {
	root := t.TempDir()
	knowledge := filepath.Join(root, "knowledge")
	write := func(rel, body string) {
		p := filepath.Join(knowledge, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("CN/docs/navigation.yaml", "sections:\n  - title: 产品\n    items:\n      - title: 总览\n        href: /docs/xworkmate/overview\n")
	write("EN/docs/navigation.yaml", "sections:\n  - title: Products\n    items:\n      - title: Overview\n        href: /docs/en/xworkmate/overview\n")
	write("CN/docs/xworkmate/overview.md", "---\ntitle: XWorkmate 总览\n---\n# XWorkmate 总览\n\n中文内容。")
	write("EN/docs/xworkmate/overview.md", "---\ntitle: XWorkmate Overview\n---\n# XWorkmate Overview\n\nEnglish content.")
	write("CN/ebooks/demo/ch01.md", "---\ntitle: 第一章\n---\n# 第一章\n\n内容。")
	write("EN/ebooks/demo/ch01.md", "---\ntitle: Chapter 1\n---\n# Chapter 1\n\nBody.")
	write("content/website/homepage/zh/marketing.md", "---\ntitle: Frozen\n---\n")

	srv, err := mcp.NewServer(mcp.Config{KnowledgeDir: knowledge, WriteToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.HTTPHandler()

	_, _, tree := callToolJSON(t, h, "", "list_content_tree", map[string]any{"section": "all"})
	if int(tree["total"].(float64)) != 4 {
		t.Fatalf("expected 4 items (2 docs + 2 ebooks, excluding content/website/), got %v", tree["total"])
	}

	_, _, enDoc := callToolJSON(t, h, "", "read_article", map[string]any{"url": "/docs/en/xworkmate/overview/"})
	if enDoc["path"] != "EN/docs/xworkmate/overview.md" || enDoc["public_url"] != "/docs/en/xworkmate/overview/" {
		t.Fatalf("unexpected EN doc lookup: %+v", enDoc)
	}

	_, _, enEbook := callToolJSON(t, h, "", "read_article", map[string]any{"url": "/ebooks/en/demo/ch01/"})
	if enEbook["path"] != "EN/ebooks/demo/ch01.md" || enEbook["public_url"] != "/ebooks/en/demo/ch01/" {
		t.Fatalf("unexpected EN ebook lookup: %+v", enEbook)
	}

	_, _, enTree := callToolJSON(t, h, "", "list_content_tree", map[string]any{"section": "all", "lang": "en"})
	if int(enTree["total"].(float64)) != 2 {
		t.Fatalf("expected 2 EN items from list_content_tree, got %v", enTree["total"])
	}

	_, _, nav := callToolJSON(t, h, "", "get_navigation", map[string]any{"lang": "all"})
	zhNav := nav["zh"].(map[string]any)
	enNav := nav["en"].(map[string]any)
	if zhNav["path"] != "CN/docs/navigation.yaml" || enNav["path"] != "EN/docs/navigation.yaml" {
		t.Fatalf("expected CN/EN nav paths, got zh=%v en=%v", zhNav["path"], enNav["path"])
	}

	_, _, frozen := callToolJSON(t, h, "tok", "create_article", map[string]any{
		"path":  "CN/content/website/bad.md",
		"title": "Bad",
		"body":  "# Bad\n",
	})
	if frozen["_isError"] != true {
		t.Fatalf("expected content/website/ write to be blocked, got %+v", frozen)
	}
}
