package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T, repo string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestSyncDocsCNENBilingualAndSidebarPreservesRealEN(t *testing.T) {
	repo := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, repo, "CN/docs/index.md", "---\ntitle: XWorkTech 中文文档\ndescription: 中文文档说明\n---\n# XWorkTech 中文文档\n")
	writeTestFile(t, repo, "EN/docs/index.md", "---\ntitle: XWorkTech English Docs\ndescription: English docs overview\n---\n# XWorkTech English Docs\n")
	writeTestFile(t, repo, "CN/docs/navigation.yaml", "sections:\n  - title: 产品\n    items:\n      - title: 总览\n        href: /docs/xworkmate/overview\n")
	writeTestFile(t, repo, "EN/docs/navigation.yaml", "sections:\n  - title: Products\n    items:\n      - title: Overview\n        href: /docs/xworkmate/overview\n")
	writeTestFile(t, repo, "CN/docs/xworkmate/README.md", "---\ntitle: XWorkmate 产品文档\ndescription: 中文产品说明\n---\n# XWorkmate 产品文档\n\n![架构图](assets/arch.png)\n")
	writeTestFile(t, repo, "CN/docs/xworkmate/assets/arch.png", "PNG-BYTES")
	writeTestFile(t, repo, "EN/docs/xworkmate/README.md", "---\ntitle: XWorkmate Product Docs\ndescription: English product overview\n---\n# XWorkmate Product Docs\n\n![Architecture](assets/arch.png)\n")
	writeTestFile(t, repo, "CN/docs/xworkmate/install.md", "---\ntitle: 安装指南\n---\n# 安装指南\n\n中文步骤。")
	writeTestFile(t, repo, "EN/docs/xworkmate/install.md", "---\ntitle: Installation Guide\n---\n# Installation Guide\n\nEnglish steps.")
	// CN-only collection should still get a sidebar stub for EN without overwriting real EN collections.
	writeTestFile(t, repo, "CN/docs/xconnect-zero/README.md", "---\ntitle: XConnect Zero 中文\n---\n# XConnect Zero 中文\n\n仅中文。")

	// Legacy-suffixed doc paired with clean EN doc shares translationKey while keeping distinct URLs.
	writeTestFile(t, repo, "CN/docs/xconnect/docs/design.md", "---\ntitle: 设计文档\nslug: docs/design.zh-CN\n---\n# 设计文档\n\n中文设计。")
	writeTestFile(t, repo, "EN/docs/xconnect/docs/design.md", "---\ntitle: Design Doc\n---\n# Design Doc\n\nEnglish design.")

	report, err := syncKnowledgeDocs(repo, out, "https://xworktech.com")
	if err != nil {
		t.Fatalf("syncKnowledgeDocs failed: %v", err)
	}
	if report.ZHPageCount != 4 || report.ENPageCount != 3 || report.Pairs != 3 {
		t.Fatalf("unexpected bilingual docs report: %+v", report)
	}
	if report.Pages["/docs/xworkmate/install"] != "安装指南" || report.Pages["/docs/en/xworkmate/install"] != "Installation Guide" {
		t.Fatalf("missing paired routes in report: %+v", report.Pages)
	}
	if report.Pages["/docs/xconnect/docs/design.zh-CN"] != "设计文档" || report.Pages["/docs/en/xconnect/docs/design"] != "Design Doc" {
		t.Fatalf("missing legacy .zh-CN paired doc routes: %+v", report.Pages)
	}
	zhDesign := readGenerated(t, out, "content/products/xconnect/doc-docs--design.zh-CN.zh.md")
	enDesign := readGenerated(t, out, "content/products/xconnect/doc-docs--design.en.md")
	if !strings.Contains(zhDesign, "translationKey: xconnect/docs/design") || !strings.Contains(enDesign, "translationKey: xconnect/docs/design") {
		t.Errorf("expected shared translationKey for .zh-CN doc pair:\nZH:\n%s\nEN:\n%s", zhDesign, enDesign)
	}

	// Real EN collection index must be preserved (not replaced by stub).
	enIdx := readGenerated(t, out, "content/products/xworkmate/_index.en.md")
	for _, want := range []string{
		"title: XWorkmate Product Docs",
		"url: /en/xworkmate/",
		"translationKey: xworkmate",
		"/docs/doc-assets/xworkmate/assets/arch.png",
	} {
		if !strings.Contains(enIdx, want) {
			t.Errorf("EN xworkmate index missing %q:\n%s", want, enIdx)
		}
	}

	// Shared EN asset should have been copied from CN/docs/xworkmate/assets/arch.png.
	if _, err := os.Stat(filepath.Join(out, "static/doc-assets/xworkmate/assets/arch.png")); err != nil {
		t.Errorf("expected shared doc asset copied to static/doc-assets: %v", err)
	}

	// CN-only collection gets a lightweight EN sidebar stub without explicit url.
	xzEN := readGenerated(t, out, "content/products/xconnect-zero/_index.en.md")
	if strings.Contains(xzEN, "\nurl:") {
		t.Errorf("EN stub index must not set url:\n%s", xzEN)
	}

	// EN home title from EN/docs/index.md should be preserved.
	enHome := readGenerated(t, out, "content/_index.en.md")
	if !strings.Contains(enHome, "title: XWorkTech English Docs") {
		t.Errorf("EN docs home overwritten:\n%s", enHome)
	}
}

func TestSyncBlogsCNENPreservesLiveURLsAndSharedMedia(t *testing.T) {
	repo := t.TempDir()
	out := filepath.Join(t.TempDir(), "blogs")

	writeTestFile(t, repo, "LICENSE", "license\n")
	writeTestFile(t, repo, "CN/content/00-global/assets/cover.webp", "RIFF-WEBP")
	// Case 1: Wave-1 paired blog with legacy_suffix: zh -> .zh/ and .en/.
	writeTestFile(t, repo, "CN/content/00-global/paired.md", "---\ntitle: 双语文章\ndate: 2026-12-01\nlegacy_suffix: zh\ncover: /content/00-global/assets/cover.webp\n---\n\n# 双语文章\n\n中文正文内容。")
	writeTestFile(t, repo, "EN/content/00-global/paired.md", "---\ntitle: Bilingual Post\ndate: 2026-12-01\ncover: /content/00-global/assets/cover.webp\n---\n\n# Bilingual Post\n\nEnglish body content.")
	// Case 2: Wave-2 translation of a plain CN blog (no legacy_suffix) -> ZH stays plain, EN gets .en/.
	writeTestFile(t, repo, "CN/content/00-global/plain-paired.md", "---\ntitle: 无后缀双语文章\ndate: 2026-12-01\n---\n\n# 无后缀双语文章\n\n中文正文内容。")
	writeTestFile(t, repo, "EN/content/00-global/plain-paired.md", "---\ntitle: Plain Bilingual Post\ndate: 2026-12-01\n---\n\n# Plain Bilingual Post\n\nEnglish body content.")
	// Case 3: Unpaired article with legacy_suffix: zh preserves .zh/ route!
	writeTestFile(t, repo, "CN/content/01-id-security/vault.md", "---\ntitle: Vault 指南\ndate: 2026-12-02\nlegacy_suffix: zh\n---\n\n# Vault 指南\n\n仅中文正文。")
	// Case 4: Originally untagged article keeps clean route without suffix.
	writeTestFile(t, repo, "CN/content/00-global/untagged.md", "---\ntitle: 无后缀文章\ndate: 2026-12-03\n---\n\n# 无后缀文章\n\n正文。")
	// Frozen website dir must be skipped.
	writeTestFile(t, repo, "content/website/homepage/zh/marketing.md", "---\ntitle: Website\n---\n# Website\n")
	initTestGitRepo(t, repo)

	report, err := syncKnowledgeBlogs(repo, out)
	if err != nil {
		t.Fatalf("syncKnowledgeBlogs failed: %v", err)
	}
	if report.Pairs != 2 || report.Articles["zh"] != 4 || report.Articles["en"] != 2 {
		t.Fatalf("unexpected blogs report: %+v", report)
	}
	if report.Pages["CN/content/00-global/paired.md"] != "/blogs/00-global/paired.zh/" {
		t.Errorf("paired zh route = %q", report.Pages["CN/content/00-global/paired.md"])
	}
	if report.Pages["EN/content/00-global/paired.md"] != "/blogs/00-global/paired.en/" {
		t.Errorf("paired en route = %q", report.Pages["EN/content/00-global/paired.md"])
	}
	if report.Pages["CN/content/00-global/plain-paired.md"] != "/blogs/00-global/plain-paired/" {
		t.Errorf("plain paired zh route must stay plain without .zh, got %q", report.Pages["CN/content/00-global/plain-paired.md"])
	}
	if report.Pages["EN/content/00-global/plain-paired.md"] != "/blogs/00-global/plain-paired.en/" {
		t.Errorf("plain paired en route = %q", report.Pages["EN/content/00-global/plain-paired.md"])
	}
	plainZH := readGenerated(t, out, "content/00-global/article-plain-paired.zh.md")
	plainEN := readGenerated(t, out, "content/00-global/article-plain-paired.en.md")
	if !strings.Contains(plainZH, "translationKey: 00-global/plain-paired") || !strings.Contains(plainEN, "translationKey: 00-global/plain-paired") {
		t.Errorf("plain paired blog missing shared translationKey:\nZH:\n%s\nEN:\n%s", plainZH, plainEN)
	}
	if report.Pages["CN/content/01-id-security/vault.md"] != "/blogs/01-id-security/vault.zh/" {
		t.Errorf("legacy_suffix zh route = %q", report.Pages["CN/content/01-id-security/vault.md"])
	}
	if report.Pages["CN/content/00-global/untagged.md"] != "/blogs/00-global/untagged/" {
		t.Errorf("untagged route = %q", report.Pages["CN/content/00-global/untagged.md"])
	}
	if report.Assets != 1 {
		t.Errorf("expected 1 deduplicated shared asset, got %d", report.Assets)
	}
	enArticle := readGenerated(t, out, "content/00-global/article-paired.en.md")
	if !strings.Contains(enArticle, "https://xworktech.com/blogs/media/content/00-global/assets/cover.webp") {
		t.Errorf("EN article did not resolve shared CN media to canonical URL:\n%s", enArticle)
	}
	if !strings.Contains(enArticle, "translationKey: 00-global/paired") {
		t.Errorf("EN article missing shared translationKey:\n%s", enArticle)
	}
}

func TestSyncEbooksCNENAndDualBooksLayout(t *testing.T) {
	knowledge := t.TempDir()
	ebooks := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, knowledge, "CN/ebooks/README.md", "# 中文电子书目录\n\n中文简介。\n")
	writeTestFile(t, knowledge, "EN/ebooks/README.md", "# English E-books Catalog\n\nEnglish intro.\n")
	writeTestFile(t, knowledge, "CN/ebooks/catalog.json", `{
  "schemaVersion": 1,
  "lang": "zh",
  "source": { "repository": "shipyard-kit/ebooks", "commit": "abc123", "release": "v1.0.0" },
  "release": { "version": "v1.0.0" },
  "books": [
    { "slug": "demo-book", "title": "演示书", "version": "v1.0", "cover": { "light": "covers/demo-light.webp", "dark": "covers/demo-dark.webp" } }
  ]
}`)
	writeTestFile(t, knowledge, "EN/ebooks/catalog.json", `{
  "schemaVersion": 1,
  "lang": "en",
  "source": { "repository": "shipyard-kit/ebooks", "commit": "abc123", "release": "v1.0.0" },
  "release": { "version": "v1.0.0" },
  "books": [
    { "slug": "demo-book", "title": "Demo Book", "version": "v1.0", "cover": { "light": "covers/demo-light.webp", "dark": "covers/demo-dark.webp" } }
  ]
}`)
	writeTestFile(t, knowledge, "ebooks/covers/demo-light.webp", "RIFF-light")
	writeTestFile(t, knowledge, "ebooks/covers/demo-dark.webp", "RIFF-dark")
	writeTestFile(t, ebooks, "CN/books/demo-book/book.yml", "title: 演示书\nchapters:\n  - 01-intro\n")
	writeTestFile(t, ebooks, "CN/books/demo-book/chapters/01-intro/chapter.md", "# 引言\n\n中文章节。")
	writeTestFile(t, ebooks, "EN/books/demo-book/book.yml", "title: Demo Book\nchapters:\n  - 01-intro\n")
	writeTestFile(t, ebooks, "EN/books/demo-book/chapters/01-intro/chapter.md", "# Intro\n\nEnglish chapter.")

	report, err := syncEbooks(knowledge, ebooks, out, "https://xworktech.com")
	if err != nil {
		t.Fatalf("syncEbooks failed: %v", err)
	}
	if report.BookCount != 1 || report.ENBookCount != 1 || report.ZHChapterCount != 1 || report.ENChapterCount != 1 || report.Pairs != 1 {
		t.Fatalf("unexpected ebooks report: %+v", report)
	}
	if report.Routes["/ebooks/en/demo-book/01-intro/"] != "Intro" {
		t.Errorf("missing EN chapter route: %+v", report.Routes)
	}
	if _, err := os.Stat(filepath.Join(out, "data/ebooks/catalog_en.json")); err != nil {
		t.Errorf("expected data/ebooks/catalog_en.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "static/covers/demo-light.webp")); err != nil {
		t.Errorf("expected root ebooks/covers copied: %v", err)
	}
	enBook := readGenerated(t, out, "content/demo-book/_index.en.md")
	if !strings.Contains(enBook, "title: Demo Book") || !strings.Contains(enBook, "url: /en/demo-book/") || !strings.Contains(enBook, "translationKey: demo-book") {
		t.Errorf("unexpected EN book index:\n%s", enBook)
	}
	enHome := readGenerated(t, out, "content/_index.en.md")
	if !strings.Contains(enHome, "English intro.") {
		t.Errorf("expected EN/ebooks/README.md used:\n%s", enHome)
	}
}
