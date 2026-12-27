package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"docs.svc.plus/internal/mcp"
)

type cliOptions struct {
	Transport string
	Listen    string
	Config    mcp.Config
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func envBoolFirst(defaultVal bool, keys ...string) bool {
	v := strings.ToLower(envFirst(keys...))
	if v == "" {
		return defaultVal
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func parseOptions(args []string) (cliOptions, error) {
	fs := flag.NewFlagSet("content-mcp", flag.ContinueOnError)

	defaultTransport := envFirst("MCP_TRANSPORT", "CONTENT_MCP_TRANSPORT")
	if defaultTransport == "" {
		defaultTransport = "stdio"
	}
	defaultListen := envFirst("MCP_LISTEN_ADDR", "CONTENT_MCP_LISTEN")
	if defaultListen == "" {
		defaultListen = "127.0.0.1:8788"
	}
	defaultKnowledge := envFirst("MCP_KNOWLEDGE_DIR", "CONTENT_MCP_REPO")
	defaultCSDir := envFirst("MCP_CONTENT_SERVICE_DIR", "CONTENT_MCP_CONTENT_SERVICE_DIR")
	defaultRedirects := envFirst("MCP_REDIRECTS_FILE", "CONTENT_MCP_REDIRECTS_FILE")
	defaultRedirectsTS := envFirst("MCP_REDIRECTS_TS_FILE", "CONTENT_MCP_REDIRECTS_TS_FILE")
	defaultBaseURL := envFirst("MCP_BASE_URL", "CONTENT_MCP_BASE_URL")
	if defaultBaseURL == "" {
		defaultBaseURL = "https://xworktech.com"
	}

	var opts cliOptions
	var repoAlias string

	fs.StringVar(&opts.Transport, "transport", defaultTransport, "MCP transport: stdio or http")
	fs.StringVar(&opts.Listen, "listen", defaultListen, "HTTP listen address when --transport=http")
	fs.StringVar(&opts.Config.KnowledgeDir, "knowledge-dir", defaultKnowledge, "Path to local shipyard-kit/knowledge workspace")
	fs.StringVar(&repoAlias, "repo", "", "Alias for --knowledge-dir")
	fs.StringVar(&opts.Config.ContentServiceDir, "content-service-dir", defaultCSDir, "Optional path to shipyard-kit/content-service checkout (auto-locates redirects-map.json & redirects.ts)")
	fs.StringVar(&opts.Config.RedirectsFile, "redirects-file", defaultRedirects, "Optional path to redirects-map.json")
	fs.StringVar(&opts.Config.RedirectsTSFile, "redirects-ts-file", defaultRedirectsTS, "Optional path to workers/content-edge/src/redirects.ts")
	fs.StringVar(&opts.Config.BaseURL, "base-url", defaultBaseURL, "Canonical public site origin")
	fs.BoolVar(&opts.Config.ReadOnly, "read-only", envBoolFirst(false, "MCP_READ_ONLY", "CONTENT_MCP_READ_ONLY"), "Disable all write tools")
	fs.StringVar(&opts.Config.ReadToken, "read-token", envFirst("MCP_READ_TOKEN", "CONTENT_MCP_READ_TOKEN"), "Optional Bearer token for HTTP read operations (empty = public reads)")
	fs.StringVar(&opts.Config.WriteToken, "write-token", envFirst("MCP_WRITE_TOKEN", "CONTENT_MCP_WRITE_TOKEN"), "Bearer token required for HTTP write operations")
	fs.BoolVar(&opts.Config.AllowInsecureLocalWrite, "allow-insecure-local-write", envBoolFirst(false, "MCP_ALLOW_INSECURE_LOCAL_WRITE", "CONTENT_MCP_ALLOW_INSECURE_LOCAL_WRITE"), "Allow HTTP write operations without --write-token (local development only)")
	fs.BoolVar(&opts.Config.EnableGit, "enable-git", envBoolFirst(false, "MCP_ENABLE_GIT", "CONTENT_MCP_ENABLE_GIT"), "Enable local git_prepare_change tool")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if strings.TrimSpace(opts.Config.KnowledgeDir) == "" && strings.TrimSpace(repoAlias) != "" {
		opts.Config.KnowledgeDir = strings.TrimSpace(repoAlias)
	}
	opts.Transport = strings.ToLower(strings.TrimSpace(opts.Transport))
	if opts.Transport != "stdio" && opts.Transport != "http" {
		return opts, fmt.Errorf("invalid --transport %q (must be 'stdio' or 'http')", opts.Transport)
	}
	if strings.TrimSpace(opts.Config.KnowledgeDir) == "" {
		return opts, fmt.Errorf("--knowledge-dir (or MCP_KNOWLEDGE_DIR) is required")
	}
	return opts, nil
}

func main() {
	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "content-mcp: %v\n", err)
		os.Exit(2)
	}

	server, err := mcp.NewServer(opts.Config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "content-mcp: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch opts.Transport {
	case "stdio":
		if err := server.ServeStdio(ctx, os.Stdin, os.Stdout); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "content-mcp stdio error: %v\n", err)
			os.Exit(1)
		}

	case "http":
		httpSrv := &http.Server{
			Addr:              opts.Listen,
			Handler:           server.HTTPHandler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutdownCtx)
		}()
		mode := "read-write"
		if opts.Config.ReadOnly {
			mode = "read-only"
		}
		log.Printf("content-mcp listening on http://%s/mcp (mode=%s, knowledge=%s)", opts.Listen, mode, opts.Config.KnowledgeDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "content-mcp http error: %v\n", err)
			os.Exit(1)
		}
	}
}
