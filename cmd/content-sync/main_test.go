package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncKnowledgeDocsAndLocalizedSiblingLinks(t *testing.T) {
	repo := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, repo, "docs/01-guide/README.md", "# Guide Overview\n\nSee [install](install.md).\n")
	writeTestFile(t, repo, "docs/01-guide/install.zh.md", "---\ntitle: 安装指南\nslug: install\ntags:\n  - setup\n---\n\n# 安装指南\n\n步骤说明。\n")
	writeTestFile(t, repo, "docs/navigation.zh.yaml", "sections:\n  - title: Guide\n    items:\n      - title: Install\n        href: /docs/01-guide/install\n")

	report, err := syncKnowledgeDocs(repo, out, "https://xworktech.com")
	if err != nil {
		t.Fatalf("syncKnowledgeDocs failed: %v", err)
	}
	if report.Collections != 1 || report.PageCount != 2 {
		t.Fatalf("unexpected docs report: %+v", report)
	}

	colIndex, err := os.ReadFile(filepath.Join(out, "content/01-guide/_index.zh.md"))
	if err != nil {
		t.Fatalf("missing collection index: %v", err)
	}
	if !strings.Contains(string(colIndex), "/docs/01-guide/install/") {
		t.Fatalf("expected localized sibling link rewrite, got:\n%s", colIndex)
	}
	if !strings.Contains(string(colIndex), "type: docs") {
		t.Fatalf("expected type: docs in frontmatter")
	}

	installDoc, err := os.ReadFile(filepath.Join(out, "content/01-guide/doc-install.zh.md"))
	if err != nil {
		t.Fatalf("missing install doc: %v", err)
	}
	if !strings.Contains(string(installDoc), "url: /01-guide/install/") || !strings.Contains(string(installDoc), "weight: 10") {
		t.Fatalf("expected exact url and nav weight, got:\n%s", installDoc)
	}
}

func TestSanitizeDocFilenamePreventsCJKCollisions(t *testing.T) {
	a := sanitizeDocFilename("platform-delivery/clusters/prod-k3s-v6/PROD-K3S-V6-模块化交付与特性规划")
	b := sanitizeDocFilename("platform-delivery/clusters/prod-k3s-v6/PROD-K3S-V6-用户迁移操作手册")
	if a == b {
		t.Fatalf("expected distinct sanitized filenames for different CJK slugs, both got %q", a)
	}
}

func TestSyncEbooksAllPatternsAndL1Fallback(t *testing.T) {
	knowledge := t.TempDir()
	ebooks := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, knowledge, "ebooks/README.md", "# Catalog\n\nCurated open-source books.\n")
	writeTestFile(t, knowledge, "ebooks/catalog.json", `{
  "schemaVersion": 1,
  "source": { "repository": "shipyard-kit/ebooks", "commit": "abc123456789", "release": "v1.0.0" },
  "release": { "version": "v1.0.0" },
  "books": [
    { "slug": "book-yaml", "title": "YAML Book", "version": "v1.0", "download": "https://example.com/a.zip", "sha256": "deadbeef" },
    { "slug": "book-single", "title": "Single Book", "version": "v1.0" },
    { "slug": "book-series", "title": "Series Book", "version": "v1.0" },
    { "slug": "book-sources", "title": "Sources Book", "version": "v1.0" },
    { "slug": "book-l1-only", "title": "Catalog Only", "version": "v1.0" }
  ]
}`)

	// Pattern 1: book.yml
	writeTestFile(t, ebooks, "books/book-yaml/book.yml", "title: YAML Book\nchapters:\n  - 01-intro\n")
	writeTestFile(t, ebooks, "books/book-yaml/front/preface.md", "# Preface\n\nWelcome.\n")
	writeTestFile(t, ebooks, "books/book-yaml/chapters/01-intro/chapter.md", "# Intro\n\nChapter body.\n")

	// Pattern 2: single manuscript split by H1
	writeTestFile(t, ebooks, "books/book-single/src/book.md", "# Part One\n\nContent one.\n\n# Part Two\n\nContent two.\n")

	// Pattern 3: numbered article series
	writeTestFile(t, ebooks, "books/book-series/book/intro.md", "# Series Intro\n\nIntro text.\n")
	writeTestFile(t, ebooks, "books/book-series/src/content/03-obs/articles/01-first/article_draft.md", "# First Article\n\nBody.\n")

	// Pattern 4: sources/*.md
	writeTestFile(t, ebooks, "books/book-sources/README.md", "# Sources Book\n\nOverview.\n")
	writeTestFile(t, ebooks, "books/book-sources/sources/notes.md", "# Notes\n\nExtra details.\n")

	report, err := syncEbooks(knowledge, ebooks, out, "https://xworktech.com")
	if err != nil {
		t.Fatalf("syncEbooks failed: %v", err)
	}
	if !report.L2Enabled || report.BookCount != 5 {
		t.Fatalf("unexpected ebooks report: %+v", report)
	}
	if report.Books["book-yaml"] != 2 {
		t.Errorf("book-yaml expected 2 chapters, got %d", report.Books["book-yaml"])
	}
	if report.Books["book-single"] != 2 {
		t.Errorf("book-single expected 2 chapters, got %d", report.Books["book-single"])
	}
	if report.Books["book-series"] != 2 {
		t.Errorf("book-series expected 2 chapters, got %d", report.Books["book-series"])
	}
	if report.Books["book-sources"] != 1 {
		t.Errorf("book-sources expected 1 chapter, got %d", report.Books["book-sources"])
	}
	if report.Books["book-l1-only"] != 0 {
		t.Errorf("book-l1-only expected 0 chapters, got %d", report.Books["book-l1-only"])
	}
	if _, err := os.Stat(filepath.Join(out, "data/ebooks/catalog.json")); err != nil {
		t.Fatalf("expected catalog.json copied to data/ebooks/: %v", err)
	}
	for route := range report.Routes {
		if !strings.HasPrefix(route, "/ebooks/") {
			t.Errorf("expected ebook route to start with /ebooks/, got %q", route)
		}
	}
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestPolishFilteringAndEbookFences(t *testing.T) {
	// 1. Ebook splitByHeadingLevel ignores # inside ``` and :::code blocks
	md := "# 序 工具拼在一起 ≠ 平台\n\n## 1 第一章\n\n:::code\n# mermaid\nflowchart LR\n# shell comment\n:::\n\n```bash\n# bash comment\necho ok\n```\n\n## 2 第二章\n\n正文内容。\n"
	chs := splitManuscriptChapters([]byte(md), "", "平台工程")
	if len(chs) < 2 {
		t.Fatalf("expected >=2 chapters, got %d: %+v", len(chs), chs)
	}
	for _, ch := range chs {
		if ch.Title == "mermaid" || strings.Contains(ch.Title, "comment") {
			t.Errorf("unexpected fake chapter title from code block: %q", ch.Title)
		}
	}

	// 2. Ebook Chinese fallback titles for intro and reading-notes
	tmp := t.TempDir()
	writeTestFile(t, tmp, "book/intro.md", "本季主题与写作主线说明。\n")
	writeTestFile(t, tmp, "book/reading-notes.md", "推荐阅读顺序说明。\n")
	if ch, ok := readChapterFile(filepath.Join(tmp, "book/intro.md"), "intro", 10); !ok || ch.Title != "引言" {
		t.Errorf("expected 引言, got ok=%v title=%q", ok, ch.Title)
	}
	if ch, ok := readChapterFile(filepath.Join(tmp, "book/reading-notes.md"), "reading-notes", 20); !ok || ch.Title != "阅读指南" {
		t.Errorf("expected 阅读指南, got ok=%v title=%q", ok, ch.Title)
	}

	// 3. Blog exclusion & boilerplate summary skipping
	for _, f := range []string{
		"content/03-observability/guance-data-ai/articles/01/article_draft.md",
		"content/03-observability/guance-data-ai/articles/01/wechat-draft.md",
		"content/03-observability/guance-data-ai/articles/01/xhs-draft.md",
		"content/03-observability/guance-data-ai/series-v4/01/sources.md",
		"content/03-observability/guance-data-ai/assets/README.md",
		"content/02-iac-devops/baseline/records/prod-v5-v6/README.md",
		"content/02-iac-devops/baseline/records/prod-v5-v6/checklist.template.zh.md",
	} {
		if !isExcludedBlogFile(f) {
			t.Errorf("expected %s to be excluded", f)
		}
	}
	art, skip, err := readArticle("content/02-iac-devops/demo.zh.md", []byte("# 测试复盘\n\n记录日期：2026-11-03，Asia/Shanghai。\n\n这是实际的工程复盘正文摘要。\n"))
	if err != nil || skip {
		t.Fatalf("unexpected readArticle result: skip=%v err=%v", skip, err)
	}
	if art.meta["description"] != "这是实际的工程复盘正文摘要。" {
		t.Errorf("expected boilerplate skipped, got %q", art.meta["description"])
	}
	_, skipReserved, err := readArticle("content/00-global/use-cases/case_07/reserved.md", []byte("# XWorkmate 使用案例-07：预留案例\n\n待补充。\n"))
	if err != nil || !skipReserved {
		t.Errorf("expected reserved case skipped, got skip=%v err=%v", skipReserved, err)
	}
}
