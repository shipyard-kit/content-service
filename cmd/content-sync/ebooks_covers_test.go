package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncEbooksPublishesCoversAndPassesCoverFields(t *testing.T) {
	knowledge := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, knowledge, "ebooks/catalog.json", `{
  "schemaVersion": 1,
  "source": { "repository": "shipyard-kit/ebooks", "commit": "abc123456789", "release": "v1.0.0" },
  "release": { "version": "v1.0.0" },
  "books": [
    { "slug": "covered", "title": "Covered Book", "version": "v1.0",
      "cover": { "light": "covers/covered-light.webp", "dark": "covers/covered-dark.webp" } }
  ]
}`)
	writeTestFile(t, knowledge, "ebooks/covers/covered-light.webp", "RIFF-light")
	writeTestFile(t, knowledge, "ebooks/covers/covered-dark.webp", "RIFF-dark")
	writeTestFile(t, knowledge, "ebooks/covers/legacy-alias-light.webp", "RIFF-alias")
	writeTestFile(t, knowledge, "ebooks/covers/empty-light.webp", "")
	writeTestFile(t, knowledge, "ebooks/covers/notes.txt", "not a cover")

	report, err := syncEbooks(knowledge, "", out, "https://xworktech.com")
	if err != nil {
		t.Fatalf("syncEbooks failed: %v", err)
	}

	for _, name := range []string{"covered-light.webp", "covered-dark.webp", "legacy-alias-light.webp"} {
		data, err := os.ReadFile(filepath.Join(out, "static", "covers", name))
		if err != nil {
			t.Errorf("expected cover %s published to static/covers: %v", name, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("cover %s published empty", name)
		}
	}
	for _, name := range []string{"empty-light.webp", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(out, "static", "covers", name)); err == nil {
			t.Errorf("did not expect %s to be published", name)
		}
	}
	if report.Assets != 3 {
		t.Errorf("expected 3 cover assets counted, got %d", report.Assets)
	}

	// The catalog (including cover fields) is passed through verbatim to Hugo data.
	raw, err := os.ReadFile(filepath.Join(out, "data", "ebooks", "catalog.json"))
	if err != nil {
		t.Fatalf("read generated catalog: %v", err)
	}
	var catalog ebookCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatalf("parse generated catalog: %v", err)
	}
	if len(catalog.Books) != 1 || catalog.Books[0].Cover == nil ||
		catalog.Books[0].Cover.Light != "covers/covered-light.webp" ||
		catalog.Books[0].Cover.Dark != "covers/covered-dark.webp" {
		t.Errorf("cover fields not passed through to data/ebooks/catalog.json: %s", raw)
	}

	page, err := os.ReadFile(filepath.Join(out, "content", "covered", "_index.zh.md"))
	if err != nil {
		t.Fatalf("read book index: %v", err)
	}
	if !strings.Contains(string(page), "covers/covered-light.webp") || !strings.Contains(string(page), "covers/covered-dark.webp") {
		t.Errorf("book front matter missing cover params:\n%s", page)
	}
}

func TestSyncEbooksWithoutCoversDirStillSucceeds(t *testing.T) {
	knowledge := t.TempDir()
	out := t.TempDir()
	writeTestFile(t, knowledge, "ebooks/catalog.json", `{
  "schemaVersion": 1,
  "books": [ { "slug": "plain", "title": "Plain Book", "version": "v1.0" } ]
}`)
	if _, err := syncEbooks(knowledge, "", out, "https://xworktech.com"); err != nil {
		t.Fatalf("syncEbooks without covers dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "static", "covers")); err == nil {
		t.Errorf("did not expect static/covers without a covers source dir")
	}
}
