package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"docs.svc.plus/internal/content"
	"gopkg.in/yaml.v3"
)

func (s *Server) registerWriteTools() {
	writeAnn := ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}
	destructiveAnn := ToolAnnotations{ReadOnlyHint: false, DestructiveHint: true, IdempotentHint: false, OpenWorldHint: false}

	s.registerTool(ToolDefinition{
		Name:        "create_article",
		Description: "Create a new markdown article under docs/, content/, or ebooks/ with validated YAML frontmatter and body. Rejects path traversal, IGNORE.md excluded paths (unless allow_ignored=true), and overwrites (unless overwrite=true). Supports dry_run.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"path", "title", "body"},
			"properties": map[string]any{
				"path":          map[string]any{"type": "string", "description": "Repo-relative target path (e.g. docs/xworkmate/mcp-guide.zh.md)"},
				"title":         map[string]any{"type": "string"},
				"description":   map[string]any{"type": "string"},
				"entity":        map[string]any{"type": "string"},
				"doc_type":      map[string]any{"type": "string"},
				"lang":          map[string]any{"type": "string", "enum": []string{"zh", "en"}},
				"slug":          map[string]any{"type": "string"},
				"status":        map[string]any{"type": "string", "default": "published"},
				"weight":        map[string]any{"type": "integer"},
				"draft":         map[string]any{"type": "boolean"},
				"tags":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"frontmatter":   map[string]any{"type": "object", "description": "Additional custom frontmatter fields"},
				"body":          map[string]any{"type": "string", "description": "Markdown body content"},
				"overwrite":     map[string]any{"type": "boolean", "default": false},
				"allow_ignored": map[string]any{"type": "boolean", "default": false},
				"dry_run":       map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleCreateArticle)

	s.registerTool(ToolDefinition{
		Name:        "update_article",
		Description: "Update an existing article's body and/or frontmatter. Modes: replace_body (keep frontmatter), replace_all (raw markdown), patch_section (replace content under a specific markdown heading), append (append markdown to body). Supports dry_run diff preview.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"path", "mode"},
			"properties": map[string]any{
				"path":              map[string]any{"type": "string"},
				"mode":              map[string]any{"type": "string", "enum": []string{"replace_body", "replace_all", "patch_section", "append"}},
				"content":           map[string]any{"type": "string", "description": "New body, full markdown, section body, or appended markdown"},
				"section_heading":   map[string]any{"type": "string", "description": "Required when mode=patch_section (e.g. 'Architecture' or '## Architecture')"},
				"frontmatter_patch": map[string]any{"type": "object", "description": "Optional frontmatter keys to set/update (set key to null to delete)"},
				"dry_run":           map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleUpdateArticle)

	s.registerTool(ToolDefinition{
		Name:        "update_metadata",
		Description: "Batch or single update of YAML frontmatter fields (title, linkTitle, description, weight, tags, categories, draft, status, entity, doc_type, lang, slug, canonical, noindex, updated) without modifying the markdown body. Supports dry_run.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"updates"},
			"properties": map[string]any{
				"updates": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"path", "fields"},
						"properties": map[string]any{
							"path":   map[string]any{"type": "string"},
							"fields": map[string]any{"type": "object", "description": "Key-value map of frontmatter fields to set (null deletes the key)"},
						},
					},
				},
				"dry_run": map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleUpdateMetadata)

	s.registerTool(ToolDefinition{
		Name:        "move_article",
		Description: "Move or rename an article to a new repo-relative path under docs/, content/, or ebooks/. Optionally updates docs/navigation.{zh,en}.yaml href references and appends a 301 redirect to redirects-map.json (+ redirects.ts if configured). Supports dry_run.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"from_path", "to_path"},
			"properties": map[string]any{
				"from_path":         map[string]any{"type": "string"},
				"to_path":           map[string]any{"type": "string"},
				"add_redirect":      map[string]any{"type": "boolean", "default": true},
				"update_navigation": map[string]any{"type": "boolean", "default": true},
				"overwrite":         map[string]any{"type": "boolean", "default": false},
				"dry_run":           map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: destructiveAnn,
	}, true, s.handleMoveArticle)

	s.registerTool(ToolDefinition{
		Name:        "update_navigation",
		Description: "Update docs/navigation.{zh,en}.yaml structure: set_navigation, upsert_section, remove_section, reorder_sections, upsert_item, remove_item, or reorder_items. Supports dry_run diff preview.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"lang", "action"},
			"properties": map[string]any{
				"lang":          map[string]any{"type": "string", "enum": []string{"zh", "en"}},
				"action":        map[string]any{"type": "string", "enum": []string{"set_navigation", "upsert_section", "remove_section", "reorder_sections", "upsert_item", "remove_item", "reorder_items"}},
				"section_title": map[string]any{"type": "string"},
				"new_title":     map[string]any{"type": "string", "description": "Optional rename target for upsert_section"},
				"item_title":    map[string]any{"type": "string"},
				"item_href":     map[string]any{"type": "string"},
				"position":      map[string]any{"type": "integer", "description": "Optional 0-based insert index (-1 appends)"},
				"order":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ordered list of section titles or item hrefs/titles for reorder_*"},
				"navigation":    map[string]any{"type": "object", "description": "Full DocsNavigation object when action=set_navigation"},
				"dry_run":       map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleUpdateNavigation)

	s.registerTool(ToolDefinition{
		Name:        "add_redirects",
		Description: "Add or update 301 redirect mappings in redirects-map.json (and sync workers/content-edge/src/redirects.ts when configured). Rejects self-redirects and direct cycles. Supports dry_run.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"rules"},
			"properties": map[string]any{
				"rules": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"from", "to"},
						"properties": map[string]any{
							"from": map[string]any{"type": "string"},
							"to":   map[string]any{"type": "string"},
						},
					},
				},
				"dry_run": map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleAddRedirects)

	s.registerTool(ToolDefinition{
		Name:        "update_ignore_rules",
		Description: "Add or remove glob patterns in IGNORE.md fenced blocks (ignore-rules:exclude or ignore-rules:noindex) without altering surrounding documentation. Supports dry_run.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"add_exclude":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"remove_exclude": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"add_noindex":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"remove_noindex": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"dry_run":        map[string]any{"type": "boolean", "default": false},
			},
		},
		Annotations: writeAnn,
	}, true, s.handleUpdateIgnoreRules)

	if s.cfg.EnableGit {
		s.registerTool(ToolDefinition{
			Name:        "git_prepare_change",
			Description: "Inspect local git status/diff in the knowledge workspace, or create a feature branch and commit staged content changes locally (never pushes).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action"},
				"properties": map[string]any{
					"action":  map[string]any{"type": "string", "enum": []string{"status", "create_branch", "commit"}},
					"branch":  map[string]any{"type": "string", "description": "Branch name for create_branch"},
					"message": map[string]any{"type": "string", "description": "Commit message for commit"},
					"paths":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional repo-relative paths to stage for commit (defaults to all modified content)"},
				},
			},
			Annotations: writeAnn,
		}, true, s.handleGitPrepareChange)
	}
}

func (s *Server) handleCreateArticle(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Path         string         `json:"path"`
		Title        string         `json:"title"`
		Description  string         `json:"description"`
		Entity       string         `json:"entity"`
		DocType      string         `json:"doc_type"`
		Lang         string         `json:"lang"`
		Slug         string         `json:"slug"`
		Status       string         `json:"status"`
		Weight       *int           `json:"weight"`
		Draft        *bool          `json:"draft"`
		Tags         []string       `json:"tags"`
		Frontmatter  map[string]any `json:"frontmatter"`
		Body         string         `json:"body"`
		Overwrite    bool           `json:"overwrite"`
		AllowIgnored bool           `json:"allow_ignored"`
		DryRun       bool           `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	absPath, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, args.Path)
	if err != nil {
		return nil, err
	}
	if err := validateArticlePath(cleanRel); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Title) == "" {
		return nil, fmt.Errorf("title is required")
	}

	ignoreRules := content.LoadIgnoreRules(s.cfg.KnowledgeDir)
	if ignoreRules.IsExcluded(cleanRel) && !args.AllowIgnored {
		return nil, fmt.Errorf("path %q matches IGNORE.md exclude rules; choose a public path or pass allow_ignored=true", cleanRel)
	}
	if _, statErr := os.Stat(absPath); statErr == nil && !args.Overwrite {
		return nil, fmt.Errorf("file %q already exists (set overwrite=true or use update_article)", cleanRel)
	}

	meta := map[string]any{}
	for k, v := range args.Frontmatter {
		meta[k] = v
	}
	meta["title"] = strings.TrimSpace(args.Title)
	if strings.TrimSpace(args.Description) != "" {
		meta["description"] = strings.TrimSpace(args.Description)
	}
	if strings.TrimSpace(args.Entity) != "" {
		meta["entity"] = strings.TrimSpace(args.Entity)
	}
	if strings.TrimSpace(args.DocType) != "" {
		meta["doc_type"] = strings.TrimSpace(args.DocType)
	}
	lang := strings.TrimSpace(args.Lang)
	if lang == "" {
		lang = detectLangFromPath(cleanRel, meta)
	}
	meta["lang"] = lang
	if strings.TrimSpace(args.Slug) != "" {
		meta["slug"] = strings.TrimSpace(args.Slug)
	}
	status := strings.TrimSpace(args.Status)
	if status == "" {
		status = "published"
	}
	meta["status"] = status
	if args.Weight != nil {
		meta["weight"] = *args.Weight
	}
	if args.Draft != nil {
		meta["draft"] = *args.Draft
	}
	if len(args.Tags) > 0 {
		meta["tags"] = args.Tags
	}
	if _, hasUpdated := meta["updated"]; !hasUpdated {
		meta["updated"] = time.Now().Format("2006-01-02")
	}

	schema := ValidateArticle(cleanRel, meta, args.Body)
	if !schema.Valid {
		return nil, fmt.Errorf("schema validation failed: %s", strings.Join(schema.Errors, "; "))
	}

	rendered, err := SerializeMarkdownDocument(meta, args.Body)
	if err != nil {
		return nil, err
	}
	pubURL := computePublicURL(cleanRel, meta)

	if !args.DryRun {
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", path.Dir(cleanRel), err)
		}
		if err := os.WriteFile(absPath, []byte(rendered), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", cleanRel, err)
		}
	}

	return map[string]any{
		"path":          cleanRel,
		"public_url":    pubURL,
		"canonical_url": s.cfg.BaseURL + pubURL,
		"dry_run":       args.DryRun,
		"written":       !args.DryRun,
		"bytes":         len(rendered),
		"schema":        schema,
		"preview":       rendered,
	}, nil
}

func (s *Server) handleUpdateArticle(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Path             string         `json:"path"`
		Mode             string         `json:"mode"`
		Content          string         `json:"content"`
		SectionHeading   string         `json:"section_heading"`
		FrontmatterPatch map[string]any `json:"frontmatter_patch"`
		DryRun           bool           `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	absPath, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, args.Path)
	if err != nil {
		return nil, err
	}
	if err := validateArticlePath(cleanRel); err != nil {
		return nil, err
	}
	oldBytes, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", cleanRel, err)
	}
	oldRaw := string(oldBytes)
	meta, body, _, err := ParseMarkdownDocument(oldRaw)
	if err != nil {
		return nil, err
	}

	var newRaw string
	switch args.Mode {
	case "replace_all":
		newRaw = args.Content
		meta, body, _, err = ParseMarkdownDocument(newRaw)
		if err != nil {
			return nil, err
		}
		if len(args.FrontmatterPatch) > 0 {
			applyFrontmatterPatch(meta, args.FrontmatterPatch)
			newRaw, err = SerializeMarkdownDocument(meta, body)
			if err != nil {
				return nil, err
			}
		}
	case "replace_body":
		applyFrontmatterPatch(meta, args.FrontmatterPatch)
		body = args.Content
		newRaw, err = SerializeMarkdownDocument(meta, body)
		if err != nil {
			return nil, err
		}
	case "patch_section":
		applyFrontmatterPatch(meta, args.FrontmatterPatch)
		patched, patchErr := PatchMarkdownSection(body, args.SectionHeading, args.Content)
		if patchErr != nil {
			return nil, patchErr
		}
		body = patched
		newRaw, err = SerializeMarkdownDocument(meta, body)
		if err != nil {
			return nil, err
		}
	case "append":
		applyFrontmatterPatch(meta, args.FrontmatterPatch)
		sep := "\n\n"
		if strings.TrimSpace(body) == "" {
			sep = ""
		}
		body = strings.TrimRight(body, "\n") + sep + strings.TrimLeft(args.Content, "\n")
		newRaw, err = SerializeMarkdownDocument(meta, body)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported mode %q (use replace_body, replace_all, patch_section, or append)", args.Mode)
	}

	schema := ValidateArticle(cleanRel, meta, body)
	diff := BuildSimpleDiff(cleanRel, oldRaw, newRaw)
	if !args.DryRun {
		if err := os.WriteFile(absPath, []byte(newRaw), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", cleanRel, err)
		}
	}

	return map[string]any{
		"path":       cleanRel,
		"public_url": computePublicURL(cleanRel, meta),
		"mode":       args.Mode,
		"dry_run":    args.DryRun,
		"written":    !args.DryRun,
		"diff":       diff,
		"schema":     schema,
	}, nil
}

func applyFrontmatterPatch(meta map[string]any, patch map[string]any) {
	if len(patch) == 0 {
		return
	}
	for k, v := range patch {
		if v == nil {
			delete(meta, k)
		} else {
			meta[k] = v
		}
	}
}

func (s *Server) handleUpdateMetadata(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Updates []struct {
			Path   string         `json:"path"`
			Fields map[string]any `json:"fields"`
		} `json:"updates"`
		DryRun bool `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Updates) == 0 {
		return nil, fmt.Errorf("updates array must not be empty")
	}

	type fileResult struct {
		Path      string       `json:"path"`
		PublicURL string       `json:"public_url"`
		Changed   bool         `json:"changed"`
		Diff      string       `json:"diff"`
		Schema    SchemaReport `json:"schema"`
	}

	// Validate all files before mutating any so batch updates are atomic on validation failure.
	type stagedWrite struct {
		absPath string
		res     fileResult
		newRaw  string
	}
	staged := make([]stagedWrite, 0, len(args.Updates))

	for _, u := range args.Updates {
		absPath, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, u.Path)
		if err != nil {
			return nil, err
		}
		if err := validateArticlePath(cleanRel); err != nil {
			return nil, err
		}
		oldBytes, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", cleanRel, err)
		}
		oldRaw := string(oldBytes)
		meta, body, _, err := ParseMarkdownDocument(oldRaw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", cleanRel, err)
		}
		applyFrontmatterPatch(meta, u.Fields)
		newRaw, err := SerializeMarkdownDocument(meta, body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", cleanRel, err)
		}
		staged = append(staged, stagedWrite{
			absPath: absPath,
			newRaw:  newRaw,
			res: fileResult{
				Path:      cleanRel,
				PublicURL: computePublicURL(cleanRel, meta),
				Changed:   oldRaw != newRaw,
				Diff:      BuildSimpleDiff(cleanRel, oldRaw, newRaw),
				Schema:    ValidateArticle(cleanRel, meta, body),
			},
		})
	}

	results := make([]fileResult, 0, len(staged))
	for _, st := range staged {
		if !args.DryRun && st.res.Changed {
			if err := os.WriteFile(st.absPath, []byte(st.newRaw), 0o644); err != nil {
				return nil, fmt.Errorf("write %s: %w", st.res.Path, err)
			}
		}
		results = append(results, st.res)
	}

	return map[string]any{
		"count":   len(results),
		"dry_run": args.DryRun,
		"written": !args.DryRun,
		"results": results,
	}, nil
}

func (s *Server) handleMoveArticle(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		FromPath         string `json:"from_path"`
		ToPath           string `json:"to_path"`
		AddRedirect      *bool  `json:"add_redirect"`
		UpdateNavigation *bool  `json:"update_navigation"`
		Overwrite        bool   `json:"overwrite"`
		DryRun           bool   `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	addRedirect := true
	if args.AddRedirect != nil {
		addRedirect = *args.AddRedirect
	}
	updateNav := true
	if args.UpdateNavigation != nil {
		updateNav = *args.UpdateNavigation
	}

	fromAbs, fromRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, args.FromPath)
	if err != nil {
		return nil, err
	}
	toAbs, toRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, args.ToPath)
	if err != nil {
		return nil, err
	}
	if fromRel == toRel {
		return nil, fmt.Errorf("from_path and to_path are identical (%q)", fromRel)
	}
	if err := validateArticlePath(fromRel); err != nil {
		return nil, err
	}
	if err := validateArticlePath(toRel); err != nil {
		return nil, err
	}
	rawBytes, err := os.ReadFile(fromAbs)
	if err != nil {
		return nil, fmt.Errorf("read source %s: %w", fromRel, err)
	}
	if _, statErr := os.Stat(toAbs); statErr == nil && !args.Overwrite {
		return nil, fmt.Errorf("destination %q already exists (set overwrite=true to replace)", toRel)
	}

	meta, _, _, _ := ParseMarkdownDocument(string(rawBytes))
	oldURL := computePublicURL(fromRel, meta)
	newURL := computePublicURL(toRel, meta)

	var navUpdated []string
	if updateNav && oldURL != newURL {
		navPaths := content.DocsNavPaths(s.cfg.KnowledgeDir)
		for _, lang := range []string{"zh", "en"} {
			navRel := navPaths[lang]
			if navRel == "" {
				continue
			}
			navAbs, _, navErr := resolveSafeRepoPath(s.cfg.KnowledgeDir, navRel)
			if navErr != nil {
				continue
			}
			navBytes, readErr := os.ReadFile(navAbs)
			if readErr != nil {
				continue
			}
			var nav content.DocsNavigation
			if yaml.Unmarshal(navBytes, &nav) != nil {
				continue
			}
			changed := false
			oldNoSlash := strings.TrimRight(oldURL, "/")
			newNoSlash := strings.TrimRight(newURL, "/")
			for si := range nav.Sections {
				for ii := range nav.Sections[si].Items {
					href := strings.TrimSpace(nav.Sections[si].Items[ii].Href)
					if ensureTrailingSlash(href) == oldURL {
						if strings.HasSuffix(href, "/") {
							nav.Sections[si].Items[ii].Href = newURL
						} else {
							nav.Sections[si].Items[ii].Href = newNoSlash
						}
						changed = true
					} else if href == oldNoSlash {
						nav.Sections[si].Items[ii].Href = newNoSlash
						changed = true
					}
				}
			}
			if changed {
				navUpdated = append(navUpdated, navRel)
				if !args.DryRun {
					if err := writeYAMLFile(navAbs, nav); err != nil {
						return nil, fmt.Errorf("update %s: %w", navRel, err)
					}
				}
			}
		}
	}

	redirectAdded := false
	redirectNote := ""
	if addRedirect && oldURL != newURL {
		if strings.TrimSpace(s.cfg.RedirectsFile) == "" {
			redirectNote = "redirects_file not configured; pass --redirects-file or --content-service-dir to persist 301 redirect"
		} else {
			if err := s.applyRedirectRules([]redirectRule{{From: oldURL, To: newURL}}, args.DryRun); err != nil {
				return nil, fmt.Errorf("append 301 redirect: %w", err)
			}
			redirectAdded = true
		}
	}

	if !args.DryRun {
		if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", path.Dir(toRel), err)
		}
		if err := os.Rename(fromAbs, toAbs); err != nil {
			// Fallback to copy+remove if rename crosses devices.
			if writeErr := os.WriteFile(toAbs, rawBytes, 0o644); writeErr != nil {
				return nil, writeErr
			}
			if rmErr := os.Remove(fromAbs); rmErr != nil {
				return nil, rmErr
			}
		}
	}

	return map[string]any{
		"from_path":          fromRel,
		"to_path":            toRel,
		"old_public_url":     oldURL,
		"new_public_url":     newURL,
		"navigation_updated": navUpdated,
		"redirect_added":     redirectAdded,
		"redirect_note":      redirectNote,
		"dry_run":            args.DryRun,
		"written":            !args.DryRun,
	}, nil
}

func (s *Server) handleUpdateNavigation(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Lang         string                  `json:"lang"`
		Action       string                  `json:"action"`
		SectionTitle string                  `json:"section_title"`
		NewTitle     string                  `json:"new_title"`
		ItemTitle    string                  `json:"item_title"`
		ItemHref     string                  `json:"item_href"`
		Position     *int                    `json:"position"`
		Order        []string                `json:"order"`
		Navigation   *content.DocsNavigation `json:"navigation"`
		DryRun       bool                    `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Lang != "zh" && args.Lang != "en" {
		return nil, fmt.Errorf("lang must be 'zh' or 'en'")
	}
	navRel := content.DocsNavWritePath(s.cfg.KnowledgeDir, args.Lang)
	navAbs, _, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, navRel)
	if err != nil {
		return nil, err
	}

	oldRaw := ""
	var nav content.DocsNavigation
	if b, readErr := os.ReadFile(navAbs); readErr == nil {
		oldRaw = string(b)
		if err := yaml.Unmarshal(b, &nav); err != nil {
			return nil, fmt.Errorf("parse %s: %w", navRel, err)
		}
	}

	findSection := func(title string) int {
		for i, sec := range nav.Sections {
			if sec.Title == title {
				return i
			}
		}
		return -1
	}

	switch args.Action {
	case "set_navigation":
		if args.Navigation == nil {
			return nil, fmt.Errorf("navigation object is required for set_navigation")
		}
		nav = *args.Navigation

	case "upsert_section":
		if strings.TrimSpace(args.SectionTitle) == "" {
			return nil, fmt.Errorf("section_title is required")
		}
		idx := findSection(args.SectionTitle)
		if idx >= 0 {
			if strings.TrimSpace(args.NewTitle) != "" {
				nav.Sections[idx].Title = strings.TrimSpace(args.NewTitle)
			}
		} else {
			newSec := content.DocsNavSection{Title: strings.TrimSpace(args.SectionTitle)}
			nav.Sections = insertAt(nav.Sections, newSec, args.Position)
		}

	case "remove_section":
		idx := findSection(args.SectionTitle)
		if idx < 0 {
			return nil, fmt.Errorf("section %q not found", args.SectionTitle)
		}
		nav.Sections = append(nav.Sections[:idx], nav.Sections[idx+1:]...)

	case "reorder_sections":
		if len(args.Order) == 0 {
			return nil, fmt.Errorf("order array is required for reorder_sections")
		}
		byTitle := map[string]content.DocsNavSection{}
		for _, sec := range nav.Sections {
			byTitle[sec.Title] = sec
		}
		reordered := make([]content.DocsNavSection, 0, len(nav.Sections))
		used := map[string]bool{}
		for _, title := range args.Order {
			if sec, ok := byTitle[title]; ok && !used[title] {
				reordered = append(reordered, sec)
				used[title] = true
			}
		}
		for _, sec := range nav.Sections {
			if !used[sec.Title] {
				reordered = append(reordered, sec)
			}
		}
		nav.Sections = reordered

	case "upsert_item":
		idx := findSection(args.SectionTitle)
		if idx < 0 {
			return nil, fmt.Errorf("section %q not found", args.SectionTitle)
		}
		if strings.TrimSpace(args.ItemTitle) == "" || strings.TrimSpace(args.ItemHref) == "" {
			return nil, fmt.Errorf("item_title and item_href are required")
		}
		updated := false
		for i, item := range nav.Sections[idx].Items {
			if item.Href == args.ItemHref || item.Title == args.ItemTitle {
				nav.Sections[idx].Items[i] = content.DocsNavItem{
					Title: strings.TrimSpace(args.ItemTitle),
					Href:  strings.TrimSpace(args.ItemHref),
				}
				updated = true
				break
			}
		}
		if !updated {
			nav.Sections[idx].Items = insertAt(nav.Sections[idx].Items, content.DocsNavItem{
				Title: strings.TrimSpace(args.ItemTitle),
				Href:  strings.TrimSpace(args.ItemHref),
			}, args.Position)
		}

	case "remove_item":
		idx := findSection(args.SectionTitle)
		if idx < 0 {
			return nil, fmt.Errorf("section %q not found", args.SectionTitle)
		}
		before := len(nav.Sections[idx].Items)
		kept := make([]content.DocsNavItem, 0, before)
		for _, item := range nav.Sections[idx].Items {
			if (args.ItemHref != "" && item.Href == args.ItemHref) || (args.ItemTitle != "" && item.Title == args.ItemTitle) {
				continue
			}
			kept = append(kept, item)
		}
		if len(kept) == before {
			return nil, fmt.Errorf("item not found in section %q", args.SectionTitle)
		}
		nav.Sections[idx].Items = kept

	case "reorder_items":
		idx := findSection(args.SectionTitle)
		if idx < 0 {
			return nil, fmt.Errorf("section %q not found", args.SectionTitle)
		}
		items := nav.Sections[idx].Items
		reordered := make([]content.DocsNavItem, 0, len(items))
		used := make([]bool, len(items))
		for _, key := range args.Order {
			for i, it := range items {
				if !used[i] && (it.Href == key || it.Title == key) {
					reordered = append(reordered, it)
					used[i] = true
					break
				}
			}
		}
		for i, it := range items {
			if !used[i] {
				reordered = append(reordered, it)
			}
		}
		nav.Sections[idx].Items = reordered

	default:
		return nil, fmt.Errorf("unsupported action %q", args.Action)
	}

	newRaw, err := encodeYAML(nav)
	if err != nil {
		return nil, err
	}
	if !args.DryRun {
		if err := os.MkdirAll(filepath.Dir(navAbs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(navAbs, []byte(newRaw), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", navRel, err)
		}
	}

	return map[string]any{
		"path":          navRel,
		"action":        args.Action,
		"section_count": len(nav.Sections),
		"dry_run":       args.DryRun,
		"written":       !args.DryRun,
		"diff":          BuildSimpleDiff(navRel, oldRaw, newRaw),
	}, nil
}

func insertAt[T any](slice []T, item T, pos *int) []T {
	if pos == nil || *pos < 0 || *pos >= len(slice) {
		return append(slice, item)
	}
	idx := *pos
	out := make([]T, 0, len(slice)+1)
	out = append(out, slice[:idx]...)
	out = append(out, item)
	out = append(out, slice[idx:]...)
	return out
}

func encodeYAML(v any) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	_ = enc.Close()
	return buf.String(), nil
}

func writeYAMLFile(filePath string, v any) error {
	s, err := encodeYAML(v)
	if err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(s), 0o644)
}

type redirectRule struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (s *Server) applyRedirectRules(rules []redirectRule, dryRun bool) error {
	if strings.TrimSpace(s.cfg.RedirectsFile) == "" {
		return fmt.Errorf("redirects_file is not configured (pass --redirects-file or --content-service-dir)")
	}
	existing, err := s.loadRedirects()
	if err != nil {
		return err
	}
	for _, r := range rules {
		from := ensureTrailingSlash(r.From)
		to := ensureTrailingSlash(r.To)
		if from == "/" || to == "/" {
			return fmt.Errorf("invalid redirect rule %q -> %q", r.From, r.To)
		}
		if from == to {
			return fmt.Errorf("self-redirect is not allowed: %q -> %q", from, to)
		}
		if next, ok := existing[to]; ok && next == from {
			return fmt.Errorf("direct redirect cycle detected: %q <-> %q", from, to)
		}
		existing[from] = to
	}
	if dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.cfg.RedirectsFile), 0o755); err != nil {
		return err
	}
	jsonBytes, err := marshalSortedMapJSON(existing)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.cfg.RedirectsFile, jsonBytes, 0o644); err != nil {
		return err
	}
	if strings.TrimSpace(s.cfg.RedirectsTSFile) != "" {
		if err := syncRedirectsTS(s.cfg.RedirectsTSFile, existing); err != nil {
			return fmt.Errorf("sync redirects.ts: %w", err)
		}
	}
	return nil
}

func marshalSortedMapJSON(m map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, k := range keys {
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(m[k])
		buf.WriteString("  ")
		buf.Write(kb)
		buf.WriteString(": ")
		buf.Write(vb)
		if i < len(keys)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("}\n")
	return buf.Bytes(), nil
}

func syncRedirectsTS(tsPath string, m map[string]string) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var buf bytes.Buffer
	buf.WriteString("// Auto-maintained 301 redirect map synchronized from redirects-map.json.\n")
	buf.WriteString("export const LEGACY_DOC_REDIRECTS: Record<string, string> = {\n")
	for _, k := range keys {
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(m[k])
		buf.WriteString("  ")
		buf.Write(kb)
		buf.WriteString(": ")
		buf.Write(vb)
		buf.WriteString(",\n")
	}
	buf.WriteString("};\n\n")
	buf.WriteString(`export function resolveLegacyDocRedirect(pathname: string): string | null {
  let decoded = pathname;
  try {
    decoded = decodeURIComponent(pathname);
  } catch {
    // Keep raw pathname if percent-encoding is malformed.
  }
  const withSlash = decoded.endsWith("/") ? decoded : decoded + "/";
  return LEGACY_DOC_REDIRECTS[withSlash] ?? LEGACY_DOC_REDIRECTS[decoded] ?? null;
}
`)
	return os.WriteFile(tsPath, buf.Bytes(), 0o644)
}

func (s *Server) handleAddRedirects(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Rules  []redirectRule `json:"rules"`
		DryRun bool           `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Rules) == 0 {
		return nil, fmt.Errorf("rules array must not be empty")
	}
	if err := s.applyRedirectRules(args.Rules, args.DryRun); err != nil {
		return nil, err
	}
	normalized := make([]redirectRule, 0, len(args.Rules))
	for _, r := range args.Rules {
		normalized = append(normalized, redirectRule{
			From: ensureTrailingSlash(r.From),
			To:   ensureTrailingSlash(r.To),
		})
	}
	return map[string]any{
		"redirects_file":    s.cfg.RedirectsFile,
		"redirects_ts_file": s.cfg.RedirectsTSFile,
		"added":             len(normalized),
		"rules":             normalized,
		"dry_run":           args.DryRun,
		"written":           !args.DryRun,
	}, nil
}

func (s *Server) handleUpdateIgnoreRules(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		AddExclude    []string `json:"add_exclude"`
		RemoveExclude []string `json:"remove_exclude"`
		AddNoindex    []string `json:"add_noindex"`
		RemoveNoindex []string `json:"remove_noindex"`
		DryRun        bool     `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	ignorePath := filepath.Join(s.cfg.KnowledgeDir, "IGNORE.md")
	oldBytes, err := os.ReadFile(ignorePath)
	oldRaw := ""
	if err == nil {
		oldRaw = string(oldBytes)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if strings.TrimSpace(oldRaw) == "" {
		oldRaw = "# IGNORE\n\n\x60\x60\x60ignore-rules:exclude\n\x60\x60\x60\n\n\x60\x60\x60ignore-rules:noindex\n\x60\x60\x60\n"
	}

	updated := oldRaw
	if len(args.AddExclude) > 0 || len(args.RemoveExclude) > 0 {
		updated = editIgnoreFenceBlock(updated, "ignore-rules:exclude", args.AddExclude, args.RemoveExclude)
	}
	if len(args.AddNoindex) > 0 || len(args.RemoveNoindex) > 0 {
		updated = editIgnoreFenceBlock(updated, "ignore-rules:noindex", args.AddNoindex, args.RemoveNoindex)
	}

	if !args.DryRun {
		if err := os.WriteFile(ignorePath, []byte(updated), 0o644); err != nil {
			return nil, fmt.Errorf("write IGNORE.md: %w", err)
		}
	}

	parsed := content.ParseIgnoreMarkdown(updated)
	return map[string]any{
		"path":    "IGNORE.md",
		"exclude": parsed.Exclude,
		"noindex": parsed.Noindex,
		"dry_run": args.DryRun,
		"written": !args.DryRun,
		"diff":    BuildSimpleDiff("IGNORE.md", oldRaw, updated),
	}, nil
}

func editIgnoreFenceBlock(markdown, tag string, toAdd, toRemove []string) string {
	fence := "\x60\x60\x60"
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	removeSet := map[string]bool{}
	for _, r := range toRemove {
		removeSet[strings.TrimSpace(r)] = true
	}

	var out []string
	foundBlock := false
	inBlock := false
	existing := map[string]bool{}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inBlock && strings.HasPrefix(trimmed, fence) {
			blockTag := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, fence)))
			if blockTag == tag {
				foundBlock = true
				inBlock = true
				out = append(out, line)
				continue
			}
		}
		if inBlock && strings.HasPrefix(trimmed, fence) {
			for _, add := range toAdd {
				clean := strings.TrimSpace(add)
				if clean != "" && !existing[clean] {
					out = append(out, clean)
					existing[clean] = true
				}
			}
			inBlock = false
			out = append(out, line)
			continue
		}
		if inBlock {
			if removeSet[trimmed] {
				continue
			}
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				existing[trimmed] = true
			}
		}
		out = append(out, line)
	}

	if !foundBlock && len(toAdd) > 0 {
		out = append(out, "", fence+tag)
		for _, add := range toAdd {
			if clean := strings.TrimSpace(add); clean != "" {
				out = append(out, clean)
			}
		}
		out = append(out, fence)
	}
	res := strings.Join(out, "\n")
	if !strings.HasSuffix(res, "\n") {
		res += "\n"
	}
	return res
}

func (s *Server) handleGitPrepareChange(ctx context.Context, raw json.RawMessage) (any, error) {
	if !s.cfg.EnableGit {
		return nil, fmt.Errorf("git_prepare_change is disabled (start server with --enable-git)")
	}
	var args struct {
		Action  string   `json:"action"`
		Branch  string   `json:"branch"`
		Message string   `json:"message"`
		Paths   []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}

	runGit := func(gitArgs ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", s.cfg.KnowledgeDir}, gitArgs...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("git %s: %w (%s)", strings.Join(gitArgs, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}

	switch args.Action {
	case "status":
		branch, _ := runGit("rev-parse", "--abbrev-ref", "HEAD")
		status, err := runGit("status", "--short")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"branch": branch,
			"status": status,
			"clean":  status == "",
		}, nil

	case "create_branch":
		branch := strings.TrimSpace(args.Branch)
		if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\n..") {
			return nil, fmt.Errorf("invalid branch name %q", args.Branch)
		}
		out, err := runGit("checkout", "-b", branch)
		if err != nil {
			return nil, err
		}
		return map[string]any{"branch": branch, "output": out}, nil

	case "commit":
		msg := strings.TrimSpace(args.Message)
		if msg == "" {
			return nil, fmt.Errorf("commit message is required")
		}
		if len(args.Paths) > 0 {
			safePaths := make([]string, 0, len(args.Paths))
			for _, p := range args.Paths {
				_, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, p)
				if err != nil {
					return nil, err
				}
				safePaths = append(safePaths, cleanRel)
			}
			if _, err := runGit(append([]string{"add", "--"}, safePaths...)...); err != nil {
				return nil, err
			}
		} else {
			if _, err := runGit("add", "-A"); err != nil {
				return nil, err
			}
		}
		out, err := runGit("commit", "-m", msg)
		if err != nil {
			return nil, err
		}
		sha, _ := runGit("rev-parse", "HEAD")
		return map[string]any{"commit": sha, "output": out}, nil

	default:
		return nil, fmt.Errorf("unsupported git action %q (use status, create_branch, or commit)", args.Action)
	}
}
