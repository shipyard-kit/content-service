package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readDocsMeta(t *testing.T, out, rel string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	meta, _, err := splitDocsFrontMatter(data)
	if err != nil {
		t.Fatalf("front matter %s: %v", rel, err)
	}
	return meta
}

func setupDocsSidebarFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	out := t.TempDir()
	writeTestFile(t, repo, "docs/get-started/README.md", "# 快速入门\n\n开始使用。\n")
	writeTestFile(t, repo, "docs/get-started/overview.zh.md", "---\ntitle: 入门总览\nslug: overview\n---\n\n# 入门总览\n\n正文。\n")
	writeTestFile(t, repo, "docs/xworkmate/README.md", "# XWorkmate\n\n产品文档。\n")
	writeTestFile(t, repo, "docs/xconnect/README.md", "# XConnect\n\n产品文档。\n")
	writeTestFile(t, repo, "docs/xconnect-zero/README.md", "# XConnect Zero\n\n产品文档。\n")
	writeTestFile(t, repo, "docs/whitepapers/README.md", "# 白皮书\n\n架构白皮书。\n")
	writeTestFile(t, repo, "docs/performance-optimization/README.md", "# 性能优化\n\n压测报告。\n")
	writeTestFile(t, repo, "docs/reference/README.md", "# 参考资料\n\n参考。\n")
	writeTestFile(t, repo, "docs/01-console/README.md", "# Console\n\n控制台。\n")
	writeTestFile(t, repo, "docs/ai-collaboration-guide/README.md", "# 与 AI 协作参考指南\n\n专栏。\n")
	writeTestFile(t, repo, "docs/open-platform/README.md", "# Open Platform\n\n方案系列。\n")
	writeTestFile(t, repo, "docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts.zh.md",
		"---\ntitle: Google 2026 年 70 条实用 AI 技巧与提示词：单篇解决方案\nslug: solutions/google-2026-70-ai-tips-and-prompts\n---\n\n# Google 2026 年 70 条实用 AI 技巧与提示词\n\n正文。\n")
	writeTestFile(t, repo, "docs/open-platform/solutions/solutions-collection-v1-1.zh.md",
		"---\ntitle: Open Platform 解决方案合集 v1.1\nslug: solutions/solutions-collection-v1-1\n---\n\n# 合集\n\n正文。\n")
	writeTestFile(t, repo, "docs/website/company.zh.md", "---\ntitle: \"\uFEFF\u200B✅ 公司主页与产品核验规范\"\nslug: company\n---\n\n# 公司\n\n正文。\n")
	writeTestFile(t, repo, "docs/navigation.zh.yaml", "sections: []\n")
	if _, err := syncKnowledgeDocs(repo, out, "https://xworktech.com"); err != nil {
		t.Fatalf("syncKnowledgeDocs failed: %v", err)
	}
	return out
}

// findDocsPageByURL returns the front matter of the generated zh page declaring url.
func findDocsPageByURL(t *testing.T, root, url string) map[string]any {
	t.Helper()
	var found map[string]any
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".zh.md") || found != nil {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		meta, _, err := splitDocsFrontMatter(data)
		if err == nil && meta["url"] == url {
			found = meta
		}
		return nil
	})
	if found == nil {
		t.Fatalf("no generated zh page declares url %s", url)
	}
	return found
}

func TestDocsSidebarFourPillarsStructure(t *testing.T) {
	out := setupDocsSidebarFixture(t)

	entries, err := os.ReadDir(filepath.Join(out, "content"))
	if err != nil {
		t.Fatal(err)
	}
	topDirs := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			topDirs[e.Name()] = true
		}
	}
	for _, want := range []string{"get-started", "products", "solution", "columns", "solutions"} {
		if !topDirs[want] {
			t.Errorf("missing top-level sidebar dir %q, got %v", want, topDirs)
		}
	}
	if len(topDirs) != 5 {
		t.Errorf("expected exactly 5 top-level dirs (快速入门 + four pillars), got %v", topDirs)
	}

	labels := []struct{ rel, zh, en string }{
		{"content/get-started", "快速入门", "Get Started"},
		{"content/products", "三个产品", "Three Products"},
		{"content/solution", "一套解决方案", "One Solution"},
		{"content/columns", "专栏 / 电子书", "Columns & E-books"},
		{"content/solutions", "解决方案合集", "Solution Library"},
	}
	for _, l := range labels {
		zh := readDocsMeta(t, out, l.rel+"/_index.zh.md")
		if zh["linkTitle"] != l.zh {
			t.Errorf("%s zh linkTitle = %v, want %q", l.rel, zh["linkTitle"], l.zh)
		}
		// English sidebar index: same entry under /docs/en/ without its own url.
		en := readDocsMeta(t, out, l.rel+"/_index.en.md")
		if en["linkTitle"] != l.en {
			t.Errorf("%s en linkTitle = %v, want %q", l.rel, en["linkTitle"], l.en)
		}
		if _, ok := en["url"]; ok {
			t.Errorf("%s English index must not declare url (would collide with zh route): %v", l.rel, en["url"])
		}
	}

	// Collections keep their published url after being moved under a pillar.
	moved := map[string]string{
		"content/products/xworkmate/_index.zh.md":                     "/xworkmate/",
		"content/products/xconnect/_index.zh.md":                      "/xconnect/",
		"content/products/xconnect-zero/_index.zh.md":                 "/xconnect-zero/",
		"content/solution/whitepapers/_index.zh.md":                   "/whitepapers/",
		"content/solution/performance-optimization/_index.zh.md":      "/performance-optimization/",
		"content/solution/reference-services/reference/_index.zh.md":  "/reference/",
		"content/solution/reference-services/01-console/_index.zh.md": "/01-console/",
		"content/solution/reference-services/website/_index.zh.md":    "/website/",
		"content/columns/ai-collaboration-guide/_index.zh.md":         "/ai-collaboration-guide/",
		"content/solutions/open-platform/_index.zh.md":                "/open-platform/",
	}
	for rel, url := range moved {
		meta := readDocsMeta(t, out, rel)
		if meta["url"] != url {
			t.Errorf("%s url = %v, want published url %q unchanged", rel, meta["url"], url)
		}
	}
	if got := findDocsPageByURL(t, filepath.Join(out, "content"), "/get-started/overview/")["url"]; got != "/get-started/overview/" {
		t.Errorf("leaf url changed: %v", got)
	}
	group := readDocsMeta(t, out, "content/solution/reference-services/_index.zh.md")
	if group["linkTitle"] != "参考与服务" {
		t.Errorf("reference group linkTitle = %v", group["linkTitle"])
	}
	if en := readDocsMeta(t, out, "content/solution/reference-services/_index.en.md"); en["linkTitle"] != "Reference & Services" {
		t.Errorf("reference group en linkTitle = %v", en["linkTitle"])
	}

	// Cross-link entries under 专栏 / 电子书 and 解决方案合集.
	for rel, link := range map[string]string{
		"content/columns/ebooks-catalog.zh.md":           "https://xworktech.com/ebooks/",
		"content/solutions/collection-v1-1.zh.md":        "/docs/open-platform/solutions/solutions-collection-v1-1/",
		"content/solutions/google-2026-70-ai-tips.zh.md": "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
	} {
		meta := readDocsMeta(t, out, rel)
		if meta["manual_link"] != link {
			t.Errorf("%s manual_link = %v, want %q", rel, meta["manual_link"], link)
		}
	}
}

func TestDocsSidebarHomeTitles(t *testing.T) {
	out := setupDocsSidebarFixture(t)
	zh := readDocsMeta(t, out, "content/_index.zh.md")
	if zh["title"] != "XWorkTech 文档中心" {
		t.Errorf("zh home title = %v, want XWorkTech 文档中心", zh["title"])
	}
	en := readDocsMeta(t, out, "content/_index.en.md")
	if en["title"] != "XWorkTech Documentation" {
		t.Errorf("en home title = %v", en["title"])
	}
	for _, m := range []map[string]any{zh, en} {
		if s, _ := m["title"].(string); strings.Contains(s, "Cloud-Neutral Toolkit") {
			t.Errorf("legacy home title leaked: %q", s)
		}
	}
}

func TestDocsSidebarShortLinkTitles(t *testing.T) {
	out := setupDocsSidebarFixture(t)

	google := findDocsPageByURL(t, filepath.Join(out, "content"), "/open-platform/solutions/google-2026-70-ai-tips-and-prompts/")
	if google["linkTitle"] != "Google 70 条 AI 技巧" {
		t.Errorf("google tips linkTitle = %v, want override %q", google["linkTitle"], "Google 70 条 AI 技巧")
	}
	if google["title"] != "Google 2026 年 70 条实用 AI 技巧与提示词：单篇解决方案" {
		t.Errorf("google tips page title must stay unchanged, got %v", google["title"])
	}

	company := findDocsPageByURL(t, filepath.Join(out, "content"), "/website/company/")
	if lt, _ := company["linkTitle"].(string); strings.ContainsAny(lt, "\uFEFF\u200B") || strings.Contains(lt, "✅") || lt == "" {
		t.Errorf("website linkTitle kept invisible/checkmark prefix: %q", lt)
	}

	cases := []struct {
		title string
		want  string
	}{
		{"\uFEFF\u200B✅ 路径验证报告", "路径验证报告"},
		{"✅ 路径验证报告", "路径验证报告"},
		{"\u200B路径验证报告", "路径验证报告"},
		{"Console 控制台：SEO 优化工作总结", "SEO 优化工作总结"},
	}
	for _, c := range cases {
		if got := shortenDocLinkTitle(c.title, true); got != c.want {
			t.Errorf("shortenDocLinkTitle(%q) = %q, want %q", c.title, got, c.want)
		}
	}
}
