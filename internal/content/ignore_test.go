package content

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseIgnoreMarkdownAndMatching(t *testing.T) {
	fence := "\x60\x60\x60"
	md := "# IGNORE\n" +
		fence + "ignore-rules:exclude\n" +
		"# comment\n" +
		"internal/**\n" +
		"**/10-tasks-archive/**\n" +
		"**/xhs/**\n" +
		"**/*-draft.md\n" +
		fence + "\n\n" +
		fence + "ignore-rules:noindex\n" +
		"**/AGENTS.md\n" +
		"**/SEO-AUDIT-REPORT*.md\n" +
		fence + "\n"

	rules := ParseIgnoreMarkdown(md)
	if len(rules.Exclude) != 4 {
		t.Fatalf("expected 4 exclude rules, got %d", len(rules.Exclude))
	}
	if len(rules.Noindex) != 2 {
		t.Fatalf("expected 2 noindex rules, got %d", len(rules.Noindex))
	}
	for _, p := range []string{"internal/ops/handoff.md", "docs/reference/10-tasks-archive/task1.md", "content/00-global/xhs/post.md", "content/02-iac-devops/foo-draft.md"} {
		if !rules.IsExcluded(p) {
			t.Errorf("expected %q to be excluded", p)
		}
	}
	for _, p := range []string{"docs/whitepapers/cloud-neutral-saas-architecture-whitepaper.zh.md", "docs/get-started/overseas-ai-service-access-guide.zh.md"} {
		if rules.IsExcluded(p) || rules.IsNoindex(p) {
			t.Errorf("expected %q to be published and indexed", p)
		}
	}
	for _, p := range []string{"docs/01-console/AGENTS.md", "docs/02-accounts/SEO-AUDIT-REPORT-2026.md", "CN/docs/01-console/AGENTS.md", "EN/docs/02-accounts/SEO-AUDIT-REPORT-2026.md"} {
		if !rules.IsNoindex(p) {
			t.Errorf("expected %q to be noindex", p)
		}
	}
	for _, p := range []string{"CN/docs/reference/10-tasks-archive/task1.md", "EN/content/00-global/xhs/post.md", "EN/content/02-iac-devops/foo-draft.md"} {
		if !rules.IsExcluded(p) {
			t.Errorf("expected %q to be excluded", p)
		}
	}
}

func TestLoadIgnoreRulesFromRepoAndFallback(t *testing.T) {
	dir := t.TempDir()
	fallback := LoadIgnoreRules(dir)
	if !fallback.IsExcluded("internal/ops/plan.md") {
		t.Errorf("expected default fallback to exclude internal/ops/plan.md")
	}
	if !fallback.IsNoindex("docs/DOC_COVERAGE.md") {
		t.Errorf("expected default fallback to mark DOC_COVERAGE.md noindex")
	}
	fence := "\x60\x60\x60"
	custom := fence + "ignore-rules:exclude\ncustom-hidden/**\n" + fence + "\n"
	if err := os.WriteFile(filepath.Join(dir, "IGNORE.md"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := LoadIgnoreRules(dir)
	if !loaded.IsExcluded("custom-hidden/secret.md") {
		t.Errorf("expected custom IGNORE.md to exclude custom-hidden/secret.md")
	}
	if loaded.IsExcluded("internal/ops/plan.md") {
		t.Errorf("expected custom IGNORE.md to override defaults")
	}
}
