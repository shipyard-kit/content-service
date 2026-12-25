package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportStaticSite(t *testing.T) {
	t.Setenv("ANALYTICS_DISABLED", "false")
	t.Setenv("ANALYTICS_BRAND_GOOGLE_ID", "G-TEST123456")
	t.Setenv("ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG", "0123456789abcdef0123456789abcdef")

	repoDir := t.TempDir()
	outDir := t.TempDir()

	writeTestFile(t, filepath.Join(repoDir, "docs", "index.md"), "# XWorkTech Docs\n\nWelcome to docs.")
	writeTestFile(t, filepath.Join(repoDir, "docs", "guide", "overview.md"), "---\ntitle: Overview\ndescription: Getting started overview.\n---\n# Overview\n\nQuick start steps.")
	writeTestFile(t, filepath.Join(repoDir, "docs", "guide", "usage", "cli.md"), "---\ntitle: CLI Usage\ndescription: Using the CLI.\n---\n# CLI Usage\n\nRun commands cleanly.")
	writeTestFile(t, filepath.Join(repoDir, "content", "00-global", "notes", "edge-migration.md"), "---\ntitle: Edge Migration\ndate: 2026-12-01\nauthor: Platform Team\n---\n# Edge Migration\n\nHello Cloudflare Pages.")
	writeTestFile(t, filepath.Join(repoDir, "ebooks", "catalog.json"), `{
  "schemaVersion": 1,
  "source": {"repository": "shipyard-kit/ebooks", "commit": "922b8f22f19a140aa19eb5742ed70a6ee125123c", "release": "v2026.11.03"},
  "release": {"version": "v2026.11.03"},
  "books": [{"slug": "ai-native", "title": "AI-Native Guide", "version": "v0.9.6", "readme": "https://example.com/readme", "download": "https://example.com/ai-native.zip", "sha256": "869dbdc7750d854624e4fb7df451cb351f21037ede89020b66f085d5bab9f746"}]
}`)

	manifest, err := exportStaticSite(repoDir, outDir, "https://xworktech.com")
	if err != nil {
		t.Fatalf("export static site: %v", err)
	}
	if manifest.DocCount != 2 || manifest.BlogCount != 1 || manifest.EbookCount != 1 {
		t.Fatalf("unexpected export counts: docs=%d blogs=%d ebooks=%d", manifest.DocCount, manifest.BlogCount, manifest.EbookCount)
	}

	requiredFiles := []string{
		filepath.Join(outDir, "docs", "index.html"),
		filepath.Join(outDir, "docs", "index.md"),
		filepath.Join(outDir, "docs", "llms.txt"),
		filepath.Join(outDir, "docs", "sitemap.xml"),
		filepath.Join(outDir, "docs", "guide", "index.md"),
		filepath.Join(outDir, "docs", "guide", "usage", "cli", "index.md"),
		filepath.Join(outDir, "docs", "guide", "index.html"),
		filepath.Join(outDir, "docs", "guide", "overview", "index.html"),
		filepath.Join(outDir, "docs", "guide", "usage", "cli", "index.html"),
		filepath.Join(outDir, "blogs", "index.html"),
		filepath.Join(outDir, "blogs", "00-global", "notes", "edge-migration", "index.html"),
		filepath.Join(outDir, "ebooks", "index.html"),
		filepath.Join(outDir, "ebooks", "index.md"),
		filepath.Join(outDir, "ebooks", "llms.txt"),
		filepath.Join(outDir, "_redirects"),
		filepath.Join(outDir, "_headers"),
		filepath.Join(outDir, "manifest.json"),
	}
	for _, f := range requiredFiles {
		raw, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatalf("expected artifact %s: %v", f, readErr)
		}
		if len(raw) == 0 {
			t.Fatalf("artifact %s is empty", f)
		}
	}

	cliHTML, err := os.ReadFile(filepath.Join(outDir, "docs", "guide", "usage", "cli", "index.html"))
	if err != nil {
		t.Fatalf("read cli html: %v", err)
	}
	if !strings.Contains(string(cliHTML), `https://xworktech.com/docs/guide/usage/cli`) {
		t.Fatalf("expected canonical URL in exported doc HTML")
	}

	for file, value := range map[string]string{
		"docs/llms.txt":                 "https://xworktech.com/docs/guide/usage/cli/index.md",
		"docs/sitemap.xml":              "<loc>https://xworktech.com/docs/guide/usage/cli</loc>",
		"docs/index.md":                 "https://xworktech.com/docs/guide/index.md",
		"docs/guide/usage/cli/index.md": "Run commands cleanly.",
		"ebooks/index.html":             "AI-Native Guide",
		"ebooks/index.md":               "https://example.com/ai-native.zip",
		"ebooks/llms.txt":               "https://xworktech.com/ebooks/index.md",
	} {
		raw, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(file)))
		if err != nil || !strings.Contains(string(raw), value) {
			t.Errorf("%s must contain %q: %v", file, value, err)
		}
	}
	redirectsRaw, err := os.ReadFile(filepath.Join(outDir, "_redirects"))
	if err != nil {
		t.Fatalf("read _redirects: %v", err)
	}
	if strings.Contains(string(redirectsRaw), "/docs/ebooks") {
		t.Errorf("_redirects must not contain /docs/ebooks rules, got:\n%s", string(redirectsRaw))
	}
	if !strings.Contains(string(cliHTML), `rel="alternate" type="text/markdown" href="/docs/guide/usage/cli/index.md"`) {
		t.Error("doc HTML does not advertise its Markdown representation")
	}
	if !strings.Contains(string(cliHTML), `G-TEST123456`) || !strings.Contains(string(cliHTML), `0123456789abcdef0123456789abcdef`) {
		t.Error("doc HTML missing configured xworktech.com analytics tags")
	}
	ebooksHTML, err := os.ReadFile(filepath.Join(outDir, "ebooks", "index.html"))
	if err != nil {
		t.Fatalf("read ebooks html: %v", err)
	}
	if !strings.Contains(string(ebooksHTML), `G-TEST123456`) || !strings.Contains(string(ebooksHTML), `0123456789abcdef0123456789abcdef`) {
		t.Error("ebooks HTML missing configured xworktech.com analytics tags")
	}

	manifestRaw, err := os.ReadFile(filepath.Join(outDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var decoded exportManifest
	if err := json.Unmarshal(manifestRaw, &decoded); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if decoded.BaseURL != "https://xworktech.com" {
		t.Fatalf("unexpected manifest baseUrl: %q", decoded.BaseURL)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}
