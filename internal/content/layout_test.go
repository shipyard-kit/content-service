package content

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexerSupportsCNENTopLevelLayout(t *testing.T) {
	repo := t.TempDir()
	writeIndexerFile(t, filepath.Join(repo, "CN", "docs", "navigation.yaml"), "sections:\n  - title: 产品\n    items:\n      - title: 总览\n        href: /docs/xworkmate/overview\n")
	writeIndexerFile(t, filepath.Join(repo, "EN", "docs", "navigation.yaml"), "sections:\n  - title: Products\n    items:\n      - title: Overview\n        href: /docs/xworkmate/overview\n")
	writeIndexerFile(t, filepath.Join(repo, "CN", "docs", "index.md"), "---\ntitle: 文档首页\ndescription: 中文文档\n---\n# 文档首页\n\n中文内容。")
	writeIndexerFile(t, filepath.Join(repo, "EN", "docs", "index.md"), "---\ntitle: Docs Home\ndescription: English docs\n---\n# Docs Home\n\nEnglish content.")
	writeIndexerFile(t, filepath.Join(repo, "CN", "docs", "xworkmate", "overview.md"), "---\ntitle: XWorkmate 总览\n---\n# XWorkmate 总览\n\n中文说明，参见 [安装](./install.md)。")
	writeIndexerFile(t, filepath.Join(repo, "CN", "docs", "xworkmate", "install.md"), "---\ntitle: 安装\n---\n# 安装\n\n步骤。")
	writeIndexerFile(t, filepath.Join(repo, "EN", "docs", "xworkmate", "overview.md"), "---\ntitle: XWorkmate Overview\n---\n# XWorkmate Overview\n\nEnglish guide, see [install](./install.md).")
	writeIndexerFile(t, filepath.Join(repo, "EN", "docs", "xworkmate", "install.md"), "---\ntitle: Install\n---\n# Install\n\nSteps.")
	writeIndexerFile(t, filepath.Join(repo, "CN", "content", "00-global", "launch.md"), "---\ntitle: 发布公告\n---\n# 发布公告\n\n中文博客。")
	writeIndexerFile(t, filepath.Join(repo, "EN", "content", "00-global", "launch.md"), "---\ntitle: Launch Post\n---\n# Launch Post\n\nEnglish blog.")
	// Frozen website content remains at root.
	writeIndexerFile(t, filepath.Join(repo, "content", "website", "homepage", "zh", "marketing.md"), "---\nbrand:\n  title: XWorkTech\n---\n")

	snap, err := NewIndexer(repo).Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if snap.DocsHomeByLang["zh"].Title != "文档首页" || snap.DocsHomeByLang["en"].Title != "Docs Home" {
		t.Errorf("unexpected docs homes: %+v", snap.DocsHomeByLang)
	}
	if len(snap.DocsNavigationByLang["zh"].Sections) != 1 || len(snap.DocsNavigationByLang["en"].Sections) != 1 {
		t.Errorf("expected both CN and EN nav loaded: %+v", snap.DocsNavigationByLang)
	}
	if len(snap.Collections) != 1 || snap.Collections[0].Slug != "xworkmate" {
		t.Fatalf("expected merged xworkmate collection, got %+v", snap.Collections)
	}
	zhPage, ok := snap.PagesByKey[PageKeyWithLang("xworkmate", "zh", "overview")]
	if !ok || zhPage.Version.Title != "XWorkmate 总览" {
		t.Fatalf("missing zh page: %+v", zhPage)
	}
	enPage, ok := snap.PagesByKey[PageKeyWithLang("xworkmate", "en", "overview")]
	if !ok || enPage.Version.Title != "XWorkmate Overview" {
		t.Fatalf("missing en page: %+v", enPage)
	}
	if !strings.Contains(zhPage.Version.HTML, `href="/docs/xworkmate/install"`) {
		t.Errorf("expected zh doc link rewrite, got %s", zhPage.Version.HTML)
	}
	if !strings.Contains(enPage.Version.HTML, `href="/docs/en/xworkmate/install"`) {
		t.Errorf("expected en doc link rewrite, got %s", enPage.Version.HTML)
	}
	if snap.BlogsBySlug["00-global/launch:zh"].Title != "发布公告" || snap.BlogsBySlug["00-global/launch:en"].Title != "Launch Post" {
		t.Errorf("expected both CN and EN blog posts indexed: %+v", snap.BlogsBySlug)
	}
	if _, ok := snap.WebsiteHomepageByLang["zh"]; !ok {
		t.Errorf("expected root content/website/ homepage to remain indexed")
	}
	if snap.SourceHashes["CN/docs/xworkmate/overview.md"] == "" || snap.SourceHashes["EN/docs/xworkmate/overview.md"] == "" {
		t.Errorf("expected CN and EN source hashes recorded")
	}
}
