package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEbookCatalogMissing(t *testing.T) {
	dir := t.TempDir()
	catalog, found, err := LoadEbookCatalog(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for missing catalog")
	}
	if len(catalog.Books) != 0 {
		t.Fatalf("expected zero books, got %d", len(catalog.Books))
	}
}

func TestLoadEbookCatalogInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "ebooks", "catalog.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(target, []byte("{bad-json"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, _, err := LoadEbookCatalog(dir); err == nil {
		t.Fatalf("expected error for invalid JSON")
	}
}

func TestRenderPublicEbooksPageAndIndexes(t *testing.T) {
	catalog := EbookCatalog{
		SchemaVersion: 1,
		Source: EbookSource{
			Repository: "shipyard-kit/ebooks",
			Commit:     "922b8f22f19a140aa19eb5742ed70a6ee125123c",
			Release:    "v2026.11.03",
		},
		Release: EbookRelease{Version: "v2026.11.03"},
		Books: []EbookItem{
			{
				Slug:     "agent-skills-spec",
				Title:    "Agent Skills <Spec>",
				Version:  "v0.2",
				Readme:   "https://github.com/shipyard-kit/ebooks/blob/main/books/agent-skills-spec/README.md",
				Download: "https://github.com/shipyard-kit/ebooks/releases/download/v2026.11.03/agent-skills-spec-v0.2.zip",
				SHA256:   "4455d9cb0da51a068faacc4746292ffd870e79dc1913c833c994d1d21ff37119",
			},
		},
	}

	rendered, err := RenderPublicEbooksPage(catalog, "## About\n\nStatic e-books catalog.", "https://xworktech.com")
	if err != nil {
		t.Fatalf("render ebooks page: %v", err)
	}
	htmlStr := string(rendered)
	for _, want := range []string{
		`https://xworktech.com/ebooks/`,
		`class="active">E-books</a>`,
		`Agent Skills &lt;Spec&gt;`,
		`v2026.11.03`,
		`922b8f22f19a`,
		`4455d9cb0da51a06`,
		`Static e-books catalog.`,
		`Download ZIP`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("expected rendered HTML to contain %q", want)
		}
	}

	md := string(RenderEbooksMarkdown(catalog, "https://xworktech.com"))
	if !strings.Contains(md, "agent-skills-spec-v0.2.zip") || !strings.Contains(md, "4455d9cb0da51a06") {
		t.Errorf("unexpected ebooks markdown: %s", md)
	}

	llms := string(RenderEbooksLLMs(catalog, "https://xworktech.com"))
	if !strings.Contains(llms, "https://xworktech.com/ebooks/index.md") || !strings.Contains(llms, "Agent Skills <Spec>") {
		t.Errorf("unexpected ebooks llms.txt: %s", llms)
	}
}

func TestRenderPublicEbooksPageEmpty(t *testing.T) {
	rendered, err := RenderPublicEbooksPage(EbookCatalog{}, "", "https://xworktech.com")
	if err != nil {
		t.Fatalf("render empty ebooks page: %v", err)
	}
	if !strings.Contains(string(rendered), "No e-books are published in this catalog yet.") {
		t.Fatalf("expected empty catalog message")
	}
}
