package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Config configures the Go Content MCP Server.
type Config struct {
	// KnowledgeDir is the local path to the shipyard-kit/knowledge repository.
	KnowledgeDir string
	// ContentServiceDir is an optional local path to shipyard-kit/content-service.
	// When set, RedirectsFile and RedirectsTSFile default to its worker redirect files.
	ContentServiceDir string
	// RedirectsFile overrides the path to redirects-map.json.
	RedirectsFile string
	// RedirectsTSFile optionally overrides workers/content-edge/src/redirects.ts to keep it in sync.
	RedirectsTSFile string
	// BaseURL is the canonical public site origin (default: https://xworktech.com).
	BaseURL string
	// ReadOnly disables all write tools regardless of transport or token.
	ReadOnly bool
	// ReadToken optionally requires a Bearer token on HTTP read calls. Empty = public read-only.
	ReadToken string
	// WriteToken requires a Bearer token on HTTP write calls.
	WriteToken string
	// AllowInsecureLocalWrite allows HTTP writes without WriteToken (for local dev only).
	AllowInsecureLocalWrite bool
	// EnableGit enables the optional git_prepare_change tool for local branch/commit creation.
	EnableGit bool
}

func (c Config) normalized() Config {
	out := c
	if strings.TrimSpace(out.BaseURL) == "" {
		out.BaseURL = "https://xworktech.com"
	}
	out.BaseURL = strings.TrimRight(out.BaseURL, "/")
	if strings.TrimSpace(out.ContentServiceDir) != "" {
		if strings.TrimSpace(out.RedirectsFile) == "" {
			out.RedirectsFile = filepath.Join(out.ContentServiceDir, "workers", "content-edge", "redirects-map.json")
		}
		if strings.TrimSpace(out.RedirectsTSFile) == "" {
			out.RedirectsTSFile = filepath.Join(out.ContentServiceDir, "workers", "content-edge", "src", "redirects.ts")
		}
	}
	return out
}

// NewServer constructs a Content MCP Server with all read and write tools registered.
func NewServer(cfg Config) (*Server, error) {
	cfg = cfg.normalized()
	if strings.TrimSpace(cfg.KnowledgeDir) == "" {
		return nil, fmt.Errorf("KnowledgeDir is required")
	}
	absRepo, err := filepath.Abs(cfg.KnowledgeDir)
	if err != nil {
		return nil, fmt.Errorf("resolve KnowledgeDir: %w", err)
	}
	cfg.KnowledgeDir = absRepo

	s := &Server{
		cfg:   cfg,
		tools: make(map[string]RegisteredTool),
	}
	s.registerReadTools()
	s.registerWriteTools()
	return s, nil
}
