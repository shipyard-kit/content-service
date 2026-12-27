package main

import (
	"testing"
)

func TestParseOptionsFlagsAndEnv(t *testing.T) {
	t.Setenv("MCP_KNOWLEDGE_DIR", "/tmp/knowledge-env")
	t.Setenv("MCP_LISTEN_ADDR", "127.0.0.1:9999")
	t.Setenv("MCP_TRANSPORT", "http")
	t.Setenv("MCP_READ_ONLY", "true")
	t.Setenv("MCP_WRITE_TOKEN", "secret-token")

	opts, err := parseOptions(nil)
	if err != nil {
		t.Fatalf("parseOptions failed: %v", err)
	}
	if opts.Transport != "http" {
		t.Fatalf("expected transport http, got %q", opts.Transport)
	}
	if opts.Listen != "127.0.0.1:9999" {
		t.Fatalf("expected listen 127.0.0.1:9999, got %q", opts.Listen)
	}
	if opts.Config.KnowledgeDir != "/tmp/knowledge-env" {
		t.Fatalf("expected knowledge dir /tmp/knowledge-env, got %q", opts.Config.KnowledgeDir)
	}
	if !opts.Config.ReadOnly {
		t.Fatalf("expected ReadOnly=true")
	}
	if opts.Config.WriteToken != "secret-token" {
		t.Fatalf("expected WriteToken=secret-token, got %q", opts.Config.WriteToken)
	}
}

func TestParseOptionsRepoAliasAndValidation(t *testing.T) {
	t.Setenv("MCP_KNOWLEDGE_DIR", "")
	t.Setenv("CONTENT_MCP_REPO", "")

	opts, err := parseOptions([]string{"--repo", "/tmp/my-knowledge", "--transport", "stdio"})
	if err != nil {
		t.Fatalf("parseOptions with --repo failed: %v", err)
	}
	if opts.Config.KnowledgeDir != "/tmp/my-knowledge" {
		t.Fatalf("unexpected KnowledgeDir: %q", opts.Config.KnowledgeDir)
	}

	if _, err := parseOptions([]string{"--transport", "invalid", "--repo", "/tmp/k"}); err == nil {
		t.Fatalf("expected error for invalid transport")
	}
	if _, err := parseOptions([]string{"--transport", "stdio"}); err == nil {
		t.Fatalf("expected error when knowledge-dir is missing")
	}
}
