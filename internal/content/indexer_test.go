package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocLinksUseExistingSourceDocumentRoutes(t *testing.T) {
	repo := t.TempDir()
	writeIndexerFile(t, filepath.Join(repo, "docs", "accounts", "Runbook", "README.md"), "# Runbook\n\n[bootstrap](./bootstrap.md?view=1#setup) [other](../../guide/target.md) [missing](missing.md) [web](https://example.com/a.md)\n\n`[code](./bootstrap.md)`")
	writeIndexerFile(t, filepath.Join(repo, "docs", "accounts", "Runbook", "bootstrap.md"), "# Bootstrap")
	writeIndexerFile(t, filepath.Join(repo, "docs", "guide", "target.md"), "---\nslug: custom-route\n---\n# Target")
	snapshot, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatal(err)
	}
	page := snapshot.PagesByKey[pageKey("accounts", "Runbook")]
	for _, want := range []string{`href="/docs/accounts/Runbook/bootstrap?view=1#setup"`, `href="/docs/guide/custom-route"`, `href="missing.md"`, `href="https://example.com/a.md"`, `<code>[code](./bootstrap.md)</code>`} {
		if !strings.Contains(page.Version.HTML, want) {
			t.Errorf("missing %s in %s", want, page.Version.HTML)
		}
	}
}

func TestDocLinksResolveLocalizedSiblingSuffixes(t *testing.T) {
	repo := t.TempDir()
	writeIndexerFile(t, filepath.Join(repo, "docs", "ai-collaboration-guide", "overview.zh.md"), "---\nslug: overview\n---\n# 概览\n\n[认知转变](01-cognitive-shift.md#intro)")
	writeIndexerFile(t, filepath.Join(repo, "docs", "ai-collaboration-guide", "01-cognitive-shift.zh.md"), "---\nslug: 01-cognitive-shift\n---\n# 认知转变")
	writeIndexerFile(t, filepath.Join(repo, "docs", "ai-collaboration-guide", "01-cognitive-shift.en.md"), "---\nslug: 01-cognitive-shift-en\n---\n# Cognitive Shift")
	snapshot, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatal(err)
	}
	page := snapshot.PagesByKey[pageKey("ai-collaboration-guide", "overview")]
	if !strings.Contains(page.Version.HTML, `href="/docs/ai-collaboration-guide/01-cognitive-shift#intro"`) {
		t.Errorf("expected localized link rewrite, got %s", page.Version.HTML)
	}
}

func TestBuildCreatesStableSourceHashes(t *testing.T) {
	repo := t.TempDir()
	writeIndexerFile(t, filepath.Join(repo, "docs", "guide", "overview.md"), "---\ntitle: Guide\n---\n# Guide\n\nContent")
	writeIndexerFile(t, filepath.Join(repo, "content", "engineering", "post.md"), "---\ntitle: Post\nlang: en\n---\n# Post\n\nContent")

	first, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	second, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	if first.ContentHash == "" || first.ContentHash != second.ContentHash {
		t.Fatalf("expected stable content hash, first=%q second=%q", first.ContentHash, second.ContentHash)
	}
	if got := first.SourceHashes["docs/guide/overview.md"]; got == "" {
		t.Fatalf("expected document source hash")
	}
	if got := first.SourceHashes["content/engineering/post.md"]; got == "" {
		t.Fatalf("expected blog source hash")
	}
}

func TestBlogCategoriesFollowKnowledgeDirectories(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "content", "06-workshops"), 0o755); err != nil {
		t.Fatalf("mkdir empty category: %v", err)
	}
	writeIndexerFile(t, filepath.Join(repo, "content", "01-id-security", "vault.md"), "---\ntitle: Vault\n---\n# Vault\n\nContent")
	writeIndexerFile(t, filepath.Join(repo, "content", "00-global", "news", "update.md"), "---\ntitle: Update\n---\n# Update\n\nContent")

	snapshot, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("build error: %v", err)
	}

	want := map[string]string{
		"identity":  "ID & Security",
		"insight":   "资讯",
		"workshops": "Workshops",
	}
	got := make(map[string]string, len(snapshot.BlogCategories))
	for _, category := range snapshot.BlogCategories {
		got[category.Key] = category.Label
	}
	for key, label := range want {
		if got[key] != label {
			t.Errorf("category %q = %q, want %q (all=%v)", key, got[key], label, got)
		}
	}
}

func TestBuildWebsiteProductsAndHomepage(t *testing.T) {
	repo := t.TempDir()
	productZh := `---
hero:
  badge: "AI 连接"
  title: "XConnect"
  subtitle: "安全加速"
  cta:
    label: "下载"
    href: "/download"
  supportedPlatforms: "macOS · iOS"
wizard:
  title: "向导"
  description: "3 步开启"
  steps:
    - step: 1
      title: "获取客户端"
      description: "下载"
      platforms: "macOS"
showcases:
  - title: "全球加速"
    description: "专线直连"
    icon: "zap"
    image: "/marketing/xconnect/product.png"
solutions:
  - title: "公开架构"
    description: "从文档到仓库"
    links:
      - label: "Platform Ops Toolkit"
        href: "https://github.com/ai-workspace-infra/platform-ops-toolkit"
---
`
	productEn := `---
hero:
  badge: "AI Connectivity"
  title: "XConnect"
  subtitle: "Secure Acceleration"
  cta:
    label: "Download"
    href: "/download"
---
`
	homepageZh := `---
brand:
  title: "XWorkmate"
hero:
  title:
    - "开放的 AI 工作空间"
---
`
	writeIndexerFile(t, filepath.Join(repo, "content", "website", "product", "xconnect", "zh", "hero.md"), productZh)
	writeIndexerFile(t, filepath.Join(repo, "content", "website", "product", "xconnect", "en", "hero.md"), productEn)
	writeIndexerFile(t, filepath.Join(repo, "content", "website", "homepage", "zh", "marketing.md"), homepageZh)

	snapshot, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("build error: %v", err)
	}

	// Verify products
	if len(snapshot.WebsiteProducts) != 2 {
		t.Fatalf("expected 2 website product variants, got %d", len(snapshot.WebsiteProducts))
	}
	prodZh, ok := snapshot.WebsiteProductsBySlugLang["xconnect:zh"]
	if !ok {
		t.Fatalf("expected xconnect:zh in productMap")
	}
	if prodZh.Hero.Title != "XConnect" || prodZh.Hero.Badge != "AI 连接" {
		t.Errorf("unexpected hero title/badge: %+v", prodZh.Hero)
	}
	if prodZh.Wizard == nil || len(prodZh.Wizard.Steps) != 1 {
		t.Errorf("unexpected wizard: %+v", prodZh.Wizard)
	}
	if len(prodZh.Showcases) != 1 || prodZh.Showcases[0].Icon != "zap" {
		t.Errorf("unexpected showcases: %+v", prodZh.Showcases)
	}
	if len(prodZh.Solutions) != 1 || len(prodZh.Solutions[0].Links) != 1 ||
		prodZh.Solutions[0].Links[0].Href != "https://github.com/ai-workspace-infra/platform-ops-toolkit" {
		t.Errorf("unexpected solutions: %+v", prodZh.Solutions)
	}

	// Verify homepage
	homeZh, ok := snapshot.WebsiteHomepageByLang["zh"]
	if !ok {
		t.Fatalf("expected zh homepage marketing in snapshot")
	}
	if brand, ok := homeZh["brand"].(map[string]any); !ok || brand["title"] != "XWorkmate" {
		t.Errorf("unexpected homepage brand: %+v", homeZh["brand"])
	}
}

func writeIndexerFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestBuildDocsFiltersStubsInternalAndPrefersZh(t *testing.T) {
	repo := t.TempDir()
	writeIndexerFile(t, filepath.Join(repo, "docs", "get-started", "overview.en.md"), "---\ntitle: Welcome\nslug: overview\nlang: en\n---\n# Welcome\n\nEnglish intro.")
	writeIndexerFile(t, filepath.Join(repo, "docs", "get-started", "overview.zh.md"), "---\ntitle: 欢迎页\nslug: overview\nlang: zh\n---\n# 欢迎页\n\n中文介绍。")
	writeIndexerFile(t, filepath.Join(repo, "docs", "04-postgresql", "README.md"), "# PostgreSQL 服务增强版\n\n正式总览文档，介绍架构、部署与运维实践。")
	writeIndexerFile(t, filepath.Join(repo, "docs", "04-postgresql", "overview.md"), "# 概览（已迁移）\n\n请查看：docs/getting-started/introduction.md")
	writeIndexerFile(t, filepath.Join(repo, "docs", "reference", "index.md"), "---\ntitle: 参考资料总索引\ndescription:多云白皮书与规范索引\nslug: overview\nlang: zh\n---\n# 参考资料总索引\n\n正文内容。")
	writeIndexerFile(t, filepath.Join(repo, "docs", "01-console", "README.md"), "# Console 控制台\n\n正式控制台说明。")
	writeIndexerFile(t, filepath.Join(repo, "docs", "01-console", "api", "auth.md"), "# Auth\n\n- TODO: Add content specific to Auth.")
	writeIndexerFile(t, filepath.Join(repo, "docs", "01-console", "tasks", "t1.md"), "# Task 1\n\nInternal task.")
	writeIndexerFile(t, filepath.Join(repo, "docs", "01-console", "plans", "p1.md"), "# Plan 1\n\nInternal plan.")
	writeIndexerFile(t, filepath.Join(repo, "docs", "reference", "10-tasks-archive", "old.md"), "# Old\n\nArchive.")
	writeIndexerFile(t, filepath.Join(repo, "docs", "reference", "scenario-sre-xhs.md"), "# 小红书图文\n\n社媒文案。")
	writeIndexerFile(t, filepath.Join(repo, "docs", "reference", "draft-doc.md"), "---\ntitle: Draft\ndraft: true\n---\n# Draft\n\nNot ready.")

	snap, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("build error: %v", err)
	}
	if got := snap.PagesByKey[pageKey("get-started", "overview")].Version.Title; got != "欢迎页" {
		t.Errorf("expected zh title 欢迎页, got %q", got)
	}
	if got := snap.PagesByKey[pageKey("04-postgresql", "overview")].Version.Title; got != "PostgreSQL 服务增强版" {
		t.Errorf("expected PostgreSQL README title, got %q", got)
	}
	ref := snap.PagesByKey[pageKey("reference", "overview")].Version
	if strings.Contains(ref.Description, "---") || ref.Description != "多云白皮书与规范索引" {
		t.Errorf("unexpected repaired description: %q", ref.Description)
	}
	for _, excluded := range []string{
		pageKey("01-console", "api/auth"),
		pageKey("01-console", "tasks/t1"),
		pageKey("01-console", "plans/p1"),
		pageKey("reference", "10-tasks-archive/old"),
		pageKey("reference", "scenario-sre-xhs"),
		pageKey("reference", "draft-doc"),
	} {
		if _, exists := snap.PagesByKey[excluded]; exists {
			t.Errorf("expected %s to be excluded", excluded)
		}
	}
}
