package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var atxH1Line = regexp.MustCompile(`(?m)^ {0,3}# +`)

func readGenerated(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// hasMarkdownH1 reports an ATX H1 outside fenced code blocks.
func hasMarkdownH1(body string) bool {
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if !inFence && atxH1Line.MatchString(line) {
			return true
		}
	}
	return false
}

func markdownBody(page string) string {
	if strings.HasPrefix(page, "---\n") {
		if end := strings.Index(page[4:], "\n---"); end >= 0 {
			return page[4+end+4:]
		}
	}
	return page
}

func TestDemoteMarkdownH1SkipsFencedCode(t *testing.T) {
	in := "# Title *one*\n\ntext\n\n```bash\n# not a heading\n```\n\n~~~\n# also code\n~~~\n\n## Keep\n\n  # Indented <b>\n\n# Closed #\n\n#\n"
	got := string(demoteMarkdownH1([]byte(in)))
	for _, want := range []string{
		`<h2 class="h1">Title *one*</h2>`,
		"# not a heading",
		"# also code",
		"## Keep",
		`<h2 class="h1">Indented &lt;b&gt;</h2>`,
		`<h2 class="h1">Closed</h2>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in demoted body:\n%s", want, got)
		}
	}
	if hasMarkdownH1(got) {
		t.Errorf("demoted body still has an ATX H1:\n%s", got)
	}
}

func TestEbookCoverPublicURLIsAbsoluteWithoutDoublePrefix(t *testing.T) {
	cases := map[string]string{
		"covers/a-light.webp":         "https://xworktech.com/ebooks/covers/a-light.webp",
		"/ebooks/covers/a-light.webp": "https://xworktech.com/ebooks/covers/a-light.webp",
		"/covers/a-light.webp":        "https://xworktech.com/ebooks/covers/a-light.webp",
		"https://cdn.example/x.webp":  "https://cdn.example/x.webp",
		"":                            "",
	}
	for in, want := range cases {
		if got := ebookCoverPublicURL(in, "https://xworktech.com/"); got != want {
			t.Errorf("ebookCoverPublicURL(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ebookCoverPublicURL("covers/a.webp", ""); got != "https://xworktech.com/ebooks/covers/a.webp" {
		t.Errorf("empty base URL fallback = %q", got)
	}
}

func TestSyncEbooksSingleH1EnglishIntroAndCoverImages(t *testing.T) {
	knowledge := t.TempDir()
	ebooks := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, knowledge, "ebooks/README.md", "# XWorkTech 开源电子书\n\n中文目录介绍。\n")
	writeTestFile(t, knowledge, "ebooks/catalog.json", `{
  "schemaVersion": 1,
  "books": [
    { "slug": "covered", "title": "Covered Book", "version": "v1.0",
      "cover": { "light": "covers/covered-light.webp", "dark": "covers/covered-dark.webp" } },
    { "slug": "plain", "title": "Plain Book", "version": "v1.0" }
  ]
}`)
	writeTestFile(t, knowledge, "ebooks/covers/covered-light.webp", "RIFF-light")
	writeTestFile(t, knowledge, "ebooks/covers/covered-dark.webp", "RIFF-dark")
	// Leading H1 different from the catalog title, plus a nested H1.
	writeTestFile(t, ebooks, "books/covered/README.md", "# 另一标题\n\n介绍。\n\n## 原构建说明\n\n# 旧标题\n\n```\n# code comment\n```\n")
	writeTestFile(t, ebooks, "books/plain/README.md", "# Plain Book\n\nPlain body.\n")

	if _, err := syncEbooks(knowledge, ebooks, out, "https://xworktech.com"); err != nil {
		t.Fatalf("syncEbooks failed: %v", err)
	}

	zhHome := readGenerated(t, out, "content/_index.zh.md")
	if hasMarkdownH1(markdownBody(zhHome)) {
		t.Errorf("zh ebooks home intro still contains an H1:\n%s", zhHome)
	}
	if !strings.Contains(zhHome, `<h2 class="h1">XWorkTech 开源电子书</h2>`) || !strings.Contains(zhHome, "中文目录介绍") {
		t.Errorf("zh ebooks home intro heading not demoted or body lost:\n%s", zhHome)
	}

	enHome := readGenerated(t, out, "content/_index.en.md")
	if !strings.Contains(enHome, "XWorkTech Open-Source E-books") || !strings.Contains(enHome, "CC BY-SA 4.0") {
		t.Errorf("en ebooks home missing English intro:\n%s", enHome)
	}
	if strings.Contains(enHome, "中文目录介绍") {
		t.Errorf("en ebooks home still carries the Chinese intro:\n%s", enHome)
	}
	if hasMarkdownH1(markdownBody(enHome)) || strings.Contains(markdownBody(enHome), "<h1") {
		t.Errorf("en ebooks home intro contains an H1:\n%s", enHome)
	}

	covered := readGenerated(t, out, "content/covered/_index.zh.md")
	if hasMarkdownH1(markdownBody(covered)) {
		t.Errorf("covered book home still contains an H1:\n%s", covered)
	}
	for _, want := range []string{`<h2 class="h1">另一标题</h2>`, `<h2 class="h1">旧标题</h2>`, "# code comment"} {
		if !strings.Contains(covered, want) {
			t.Errorf("covered book home missing %q:\n%s", want, covered)
		}
	}
	if !strings.Contains(covered, "images:\n    - https://xworktech.com/ebooks/covers/covered-light.webp\n") {
		t.Errorf("covered book home missing absolute cover images URL:\n%s", covered)
	}
	if strings.Contains(covered, "/ebooks/ebooks/") {
		t.Errorf("covered book home has double /ebooks/ebooks/ prefix:\n%s", covered)
	}

	plain := readGenerated(t, out, "content/plain/_index.zh.md")
	if strings.Contains(plain, "\nimages:") {
		t.Errorf("book without cover should not set images:\n%s", plain)
	}
	if hasMarkdownH1(markdownBody(plain)) {
		t.Errorf("plain book home still contains an H1:\n%s", plain)
	}
}

func TestInternalDocMetaPagesMarkedNoindex(t *testing.T) {
	for _, slug := range []string{"AGENTS", "DOC_COVERAGE", "COMPLETION_REPORT", "SEO-AUDIT-REPORT", "SEO-WORK-SUMMARY", "01-console/SEO-AUDIT-REPORT"} {
		if !isInternalDocMetaPage(slug) {
			t.Errorf("expected %q to be an internal meta page", slug)
		}
	}
	for _, slug := range []string{"agents-overview", "README", "install", "seo-guide", ""} {
		if isInternalDocMetaPage(slug) {
			t.Errorf("did not expect %q to be an internal meta page", slug)
		}
	}

	repo := t.TempDir()
	out := t.TempDir()
	writeTestFile(t, repo, "docs/01-console/README.md", "# Console\n\nOverview.\n")
	writeTestFile(t, repo, "docs/01-console/AGENTS.md", "# AGENTS\n\nAgent rules.\n")
	writeTestFile(t, repo, "docs/01-console/DOC_COVERAGE.md", "# DOC_COVERAGE\n\nCoverage.\n")
	writeTestFile(t, repo, "docs/01-console/COMPLETION_REPORT.md", "# COMPLETION_REPORT\n\nDone.\n")
	writeTestFile(t, repo, "docs/01-console/SEO-AUDIT-REPORT.md", "# SEO audit\n\nAudit.\n")
	writeTestFile(t, repo, "docs/01-console/SEO-WORK-SUMMARY.md", "# SEO summary\n\nSummary.\n")
	writeTestFile(t, repo, "docs/01-console/install.md", "# 安装\n\nInstall.\n")

	if _, err := syncKnowledgeDocs(repo, out, "https://xworktech.com"); err != nil {
		t.Fatalf("syncKnowledgeDocs failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(out, "content", "solution", "reference-services", "01-console"))
	if err != nil {
		t.Fatalf("read generated console dir: %v", err)
	}
	found := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		page := readGenerated(t, out, "content/solution/reference-services/01-console/"+e.Name())
		lower := strings.ToLower(e.Name())
		internal := false
		for _, name := range []string{"agents", "doc_coverage", "completion_report", "seo-audit-report", "seo-work-summary"} {
			if strings.Contains(lower, name) {
				internal = true
			}
		}
		if internal {
			found[lower] = true
			if !strings.Contains(page, "noindex: true") {
				t.Errorf("%s should be noindex:\n%s", e.Name(), page)
			}
		} else if strings.Contains(page, "noindex: true") {
			t.Errorf("%s should not be noindex:\n%s", e.Name(), page)
		}
	}
	if len(found) != 5 {
		t.Errorf("expected 5 generated internal meta pages, found %d: %v", len(found), found)
	}
}

func TestApisixRadarReadmeExcludedFromBlogs(t *testing.T) {
	if !isExcludedBlogFile("content/04-infra-platform/apisix/README.md") {
		t.Errorf("expected apisix README stub to be excluded")
	}
	if !isExcludedBlogFile("content/04-infra-platform/apisix/readme.md") {
		t.Errorf("expected lowercase apisix readme to be excluded")
	}
	for _, keep := range []string{
		"content/04-infra-platform/serverless-edge-cloud/README.md",
		"content/04-infra-platform/apisix/ai-gateway-unified-entrypoint.zh.md",
	} {
		if isExcludedBlogFile(keep) {
			t.Errorf("expected %s to be kept", keep)
		}
	}
}

func TestBlogDraftStatusExcluded(t *testing.T) {
	for _, st := range []string{"draft", "planning", "review-draft", "research", "fact-review", "outline"} {
		if !isBlogDraftOrReserved(map[string]any{"status": st}, "Normal Title") {
			t.Errorf("expected status %q to be excluded", st)
		}
	}
	if isBlogDraftOrReserved(map[string]any{"status": "published"}, "Normal Title") {
		t.Errorf("expected status published to be included")
	}
}

func TestEntityAndEcosystemMetadataPassthrough(t *testing.T) {
	knowledge := t.TempDir()
	blogsOut := filepath.Join(t.TempDir(), "blogs")
	docsOut := filepath.Join(t.TempDir(), "docs")
	ebooksOut := filepath.Join(t.TempDir(), "ebooks")

	writeTestFile(t, knowledge, "LICENSE", "Apache-2.0\n")
	writeTestFile(t, knowledge, "CN/content/00-global/products/xworkmate-note.md", "---\ntitle: XWorkmate 架构笔记\ndescription: 记录工作空间架构。\ndate: 2026-12-20\nupdated: 2026-12-29\nentity: xworkmate\ndoc_type: blog\nlang: zh\nstatus: published\n---\n\n# XWorkmate 架构笔记\n\n正文。\n")
	writeTestFile(t, knowledge, "CN/docs/xconnect-zero/overview.md", "---\ntitle: XConnect Zero 总览\ndescription: 零信任覆盖网络文档。\nentity: xconnect-zero\ndoc_type: architecture\nlang: zh\nstatus: published\nupdated: 2026-12-29T00:00:00Z\n---\n\n# XConnect Zero 总览\n\n正文。\n")
	writeTestFile(t, knowledge, "CN/ebooks/README.md", "# XWorkTech 开源电子书\n\n中文简介。\n")
	writeTestFile(t, knowledge, "CN/ebooks/catalog.json", `{"schemaVersion":1,"books":[]}`)
	initTestGitRepo(t, knowledge)

	if _, err := syncKnowledgeBlogs(knowledge, blogsOut); err != nil {
		t.Fatalf("syncKnowledgeBlogs failed: %v", err)
	}
	blogHome := readGenerated(t, blogsOut, "content/_index.zh.md")
	blogHomeEN := readGenerated(t, blogsOut, "content/_index.en.md")
	for _, entityName := range []string{"XWorkmate", "XConnect", "XConnect Zero", "Open Platform"} {
		if !strings.Contains(blogHome, entityName) {
			t.Errorf("zh blog home missing %q:\n%s", entityName, blogHome)
		}
		if !strings.Contains(blogHomeEN, entityName) {
			t.Errorf("en blog home missing %q:\n%s", entityName, blogHomeEN)
		}
	}
	var blogPost string
	_ = filepath.WalkDir(filepath.Join(blogsOut, "content"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(filepath.Base(p), "article-") {
			return nil
		}
		if data, rerr := os.ReadFile(p); rerr == nil {
			blogPost = string(data)
		}
		return nil
	})
	for _, want := range []string{"entity: xworkmate", "doc_type: blog", "updated: 2026-12-29T00:00:00Z"} {
		if !strings.Contains(blogPost, want) {
			t.Errorf("blog post missing %q:\n%s", want, blogPost)
		}
	}

	if _, err := syncKnowledgeDocs(knowledge, docsOut, "https://xworktech.com"); err != nil {
		t.Fatalf("syncKnowledgeDocs failed: %v", err)
	}
	var docPage string
	_ = filepath.WalkDir(filepath.Join(docsOut, "content"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(p) != "doc-overview.zh.md" {
			return nil
		}
		if data, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(data), "XConnect Zero 总览") {
			docPage = string(data)
		}
		return nil
	})
	for _, want := range []string{"entity: xconnect-zero", "doc_type: architecture", "lastmod: \""} {
		if !strings.Contains(docPage, want) {
			t.Errorf("doc page missing %q:\n%s", want, docPage)
		}
	}

	if _, err := syncEbooks(knowledge, "", ebooksOut, "https://xworktech.com"); err != nil {
		t.Fatalf("syncEbooks failed: %v", err)
	}
	ebookHomeEN := readGenerated(t, ebooksOut, "content/_index.en.md")
	for _, entityName := range []string{"XWorkmate", "XConnect", "XConnect Zero", "Open Platform"} {
		if !strings.Contains(ebookHomeEN, entityName) {
			t.Errorf("en ebook home missing %q:\n%s", entityName, ebookHomeEN)
		}
	}
}
