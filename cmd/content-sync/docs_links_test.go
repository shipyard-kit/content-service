package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docs.svc.plus/internal/content"
)

func TestPrepareDocBodyResolvesNestedAndDelinksBrokenRefs(t *testing.T) {
	repo := t.TempDir()
	out := t.TempDir()

	writeTestFile(t, repo, "CN/docs/ai-collaboration-guide/01-cognitive-shift.md", "---\ntitle: Step 1\nslug: 01-cognitive-shift\n---\n# Step 1\n")
	writeTestFile(t, repo, "assets/images/banner.png", "PNGDATA")

	ver := content.DocVersion{
		Title:      "Overview",
		SourcePath: "CN/docs/ai-collaboration-guide/overview.md",
		Markdown: strings.Join([]string{
			"[![Banner](../../../assets/images/banner.png)](01-cognitive-shift.md)",
			"[Valid Sibling](01-cognitive-shift.md)",
			"[Missing Doc](xconnect-guides/README.md)",
			"[`scripts/check_sql_migration_safety.py`](../../scripts/check_sql_migration_safety.py)",
			"[Bad External](/https://xconnect.svc.plus)",
			"```markdown",
			"[Code Example](missing.md)",
			"```",
		}, "\n\n"),
	}

	report := &docsReport{}
	assetMap := map[string]string{}
	got := string(prepareDocBody(repo, "zh", out, ver, report, assetMap))

	if !strings.Contains(got, "[![Banner](/docs/repo-assets/images/banner.png)](/docs/ai-collaboration-guide/01-cognitive-shift/)") {
		t.Errorf("expected nested image link to resolve both image and .md target:\n%s", got)
	}
	if !strings.Contains(got, "[Valid Sibling](/docs/ai-collaboration-guide/01-cognitive-shift/)") {
		t.Errorf("expected valid sibling .md link to resolve:\n%s", got)
	}
	if strings.Contains(got, "xconnect-guides/README.md") {
		t.Errorf("expected unresolved .md link to be delinked:\n%s", got)
	}
	if !strings.Contains(got, "Missing Doc") {
		t.Errorf("expected delinked text label to remain readable:\n%s", got)
	}
	if strings.Contains(got, "check_sql_migration_safety.py)") {
		t.Errorf("expected relative .py link to be delinked:\n%s", got)
	}
	if !strings.Contains(got, "[Bad External](https://xconnect.svc.plus)") {
		t.Errorf("expected /https:// typo to normalize to https://:\n%s", got)
	}
	if !strings.Contains(got, "[Code Example](missing.md)") {
		t.Errorf("expected fenced code block link to remain untouched:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(out, "static", "repo-assets", "images", "banner.png")); err != nil {
		t.Errorf("expected repo asset to be copied: %v", err)
	}
}
