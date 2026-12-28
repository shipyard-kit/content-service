package main

import (
	"strings"
	"testing"
)

func TestNormalizeColonFencesMermaid(t *testing.T) {
	in := "intro\n\n:::code\n# mermaid\nflowchart TB\n  A --> B\n:::\n\nout\n"
	out := string(normalizeColonFences([]byte(in)))
	if !strings.Contains(out, string([]byte{'`', '`', '`'})+"mermaid") {
		t.Fatalf("expected mermaid fence, got:\n%s", out)
	}
	if strings.Contains(out, ":::code") || strings.Contains(out, "# mermaid") {
		t.Fatalf("colon/mermaid marker leaked:\n%s", out)
	}
}

func TestNormalizeColonFencesWarn(t *testing.T) {
	in := ":::warn note\nbe careful\n:::\n"
	out := string(normalizeColonFences([]byte(in)))
	if !strings.Contains(out, "> **warn note**") {
		t.Fatalf("expected blockquote, got:\n%s", out)
	}
}
