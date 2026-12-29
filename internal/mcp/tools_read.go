package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"docs.svc.plus/internal/content"
	"gopkg.in/yaml.v3"
)

type ContentItem struct {
	Path        string   `json:"path"`
	Section     string   `json:"section"`
	Collection  string   `json:"collection,omitempty"`
	Title       string   `json:"title,omitempty"`
	LinkTitle   string   `json:"linkTitle,omitempty"`
	Description string   `json:"description,omitempty"`
	Entity      string   `json:"entity,omitempty"`
	DocType     string   `json:"doc_type,omitempty"`
	Lang        string   `json:"lang,omitempty"`
	Status      string   `json:"status,omitempty"`
	Weight      int      `json:"weight,omitempty"`
	Draft       bool     `json:"draft,omitempty"`
	Noindex     bool     `json:"noindex,omitempty"`
	Excluded    bool     `json:"excluded,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	PublicURL   string   `json:"public_url"`
}

func (s *Server) registerReadTools() {
	readOnlyAnn := ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}

	s.registerTool(ToolDefinition{
		Name:        "list_content_tree",
		Description: "List articles and directory structure under docs/, content/ (blogs), and ebooks/ with frontmatter metadata, ignore status, and computed public URLs.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"section":         map[string]any{"type": "string", "enum": []string{"all", "docs", "blogs", "ebooks"}, "default": "all"},
				"prefix":          map[string]any{"type": "string", "description": "Optional repo-relative path prefix filter (e.g. docs/xworkmate/)"},
				"lang":            map[string]any{"type": "string", "enum": []string{"all", "zh", "en"}, "default": "all"},
				"include_ignored": map[string]any{"type": "boolean", "default": false},
				"max_depth":       map[string]any{"type": "integer", "description": "Optional max path depth relative to section root (0 = unlimited)"},
				"limit":           map[string]any{"type": "integer", "default": 200},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleListContentTree)

	s.registerTool(ToolDefinition{
		Name:        "search_content",
		Description: "Search across docs, blogs, and ebooks by keyword, entity, doc_type, tag, or language; returns ranked matches with excerpts and public URLs.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "description": "Keyword or phrase to search in title, description, tags, path, and body"},
				"section":  map[string]any{"type": "string", "enum": []string{"all", "docs", "blogs", "ebooks"}, "default": "all"},
				"entity":   map[string]any{"type": "string"},
				"doc_type": map[string]any{"type": "string"},
				"tag":      map[string]any{"type": "string"},
				"lang":     map[string]any{"type": "string", "enum": []string{"all", "zh", "en"}, "default": "all"},
				"limit":    map[string]any{"type": "integer", "default": 20},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleSearchContent)

	s.registerTool(ToolDefinition{
		Name:        "read_article",
		Description: "Read an article by repo-relative path or public URL, returning raw frontmatter, markdown body, headings/TOC, computed public URL, ignore status, and CONTENT_SCHEMA validation report.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Repo-relative path (e.g. docs/xworkmate/overview.zh.md)"},
				"url":  map[string]any{"type": "string", "description": "Alternative lookup by published URL path (e.g. /docs/xworkmate/overview/)"},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleReadArticle)

	s.registerTool(ToolDefinition{
		Name:        "plan_content_change",
		Description: "Validate and plan a new or moved article before writing: checks path safety, existing file or redirect conflicts, IGNORE.md exclusion/noindex rules, CONTENT_SCHEMA compliance, computed public URL, and suggested navigation section.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"target_path"},
			"properties": map[string]any{
				"target_path": map[string]any{"type": "string", "description": "Proposed repo-relative path (e.g. docs/xworkmate/mcp-guide.zh.md)"},
				"frontmatter": map[string]any{"type": "object", "description": "Proposed YAML frontmatter fields"},
				"body":        map[string]any{"type": "string", "description": "Optional draft markdown body to validate H1/headings"},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handlePlanContentChange)

	s.registerTool(ToolDefinition{
		Name:        "get_navigation",
		Description: "Read CN/docs/navigation.yaml and/or EN/docs/navigation.yaml (falling back to legacy docs/navigation.{zh,en}.yaml) along with section/item counts.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"lang": map[string]any{"type": "string", "enum": []string{"all", "zh", "en"}, "default": "all"},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleGetNavigation)

	s.registerTool(ToolDefinition{
		Name:        "list_redirects",
		Description: "List or filter 301 redirect rules from redirects-map.json.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":  map[string]any{"type": "string", "description": "Filter redirects whose source or target contains this substring"},
				"prefix": map[string]any{"type": "string", "description": "Filter redirects whose source starts with this prefix (e.g. /docs/)"},
				"limit":  map[string]any{"type": "integer", "default": 100},
			},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleListRedirects)

	s.registerTool(ToolDefinition{
		Name:        "get_ignore_rules",
		Description: "Read parsed exclude and noindex glob patterns from IGNORE.md along with raw file content.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Annotations: readOnlyAnn,
	}, false, s.handleGetIgnoreRules)
}

func (s *Server) scanContentItems(section string, includeIgnored bool) ([]ContentItem, error) {
	sections := []string{"docs", "content", "ebooks"}
	switch section {
	case "docs":
		sections = []string{"docs"}
	case "blogs":
		sections = []string{"content"}
	case "ebooks":
		sections = []string{"ebooks"}
	}
	var roots []string
	for _, sec := range sections {
		for _, lr := range content.ContentRoots(s.cfg.KnowledgeDir, sec) {
			roots = append(roots, lr.RelDir)
		}
	}

	ignoreRules := content.LoadIgnoreRules(s.cfg.KnowledgeDir)
	var items []ContentItem

	for _, r := range roots {
		absRoot := filepath.Join(s.cfg.KnowledgeDir, filepath.FromSlash(r))
		if _, err := os.Stat(absRoot); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != ".md" && ext != ".mdx" {
				return nil
			}
			rel, err := filepath.Rel(s.cfg.KnowledgeDir, p)
			if err != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if strings.HasPrefix(relSlash, "content/website/") ||
				strings.HasPrefix(relSlash, "CN/content/website/") ||
				strings.HasPrefix(relSlash, "EN/content/website/") {
				return nil
			}
			excluded := ignoreRules.IsExcluded(relSlash)
			if excluded && !includeIgnored {
				return nil
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			meta, body, _, _ := ParseMarkdownDocument(string(raw))
			item := buildContentItem(relSlash, meta, body, excluded, ignoreRules.IsNoindex(relSlash))
			items = append(items, item)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s: %w", r, err)
		}
	}

	slices.SortFunc(items, func(a, b ContentItem) int {
		if a.Section != b.Section {
			return strings.Compare(a.Section, b.Section)
		}
		if a.Weight != b.Weight && a.Weight != 0 && b.Weight != 0 {
			if a.Weight < b.Weight {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return items, nil
}

func buildContentItem(relSlash string, meta map[string]any, body string, excluded, ruleNoindex bool) ContentItem {
	sec := sectionOfPath(relSlash)
	_, subRel := stripLangRootPrefix(relSlash)
	col := ""
	parts := strings.Split(subRel, "/")
	if len(parts) >= 3 {
		col = parts[1]
	}
	title := strings.TrimSpace(asString(meta["title"]))
	if title == "" {
		for _, h := range ExtractHeadings(body) {
			if h.Level == 1 {
				title = h.Title
				break
			}
		}
	}
	noindex := ruleNoindex
	if v, ok := meta["noindex"].(bool); ok && v {
		noindex = true
	}
	draft := false
	if v, ok := meta["draft"].(bool); ok {
		draft = v
	}
	weight := 0
	switch w := meta["weight"].(type) {
	case int:
		weight = w
	case int64:
		weight = int(w)
	case float64:
		weight = int(w)
	}
	return ContentItem{
		Path:        relSlash,
		Section:     sec,
		Collection:  col,
		Title:       title,
		LinkTitle:   strings.TrimSpace(asString(meta["linkTitle"])),
		Description: strings.TrimSpace(asString(meta["description"])),
		Entity:      strings.TrimSpace(asString(meta["entity"])),
		DocType:     strings.TrimSpace(asString(meta["doc_type"])),
		Lang:        detectLangFromPath(relSlash, meta),
		Status:      strings.TrimSpace(asString(meta["status"])),
		Weight:      weight,
		Draft:       draft,
		Noindex:     noindex,
		Excluded:    excluded,
		Tags:        asStringSlice(meta["tags"]),
		PublicURL:   computePublicURL(relSlash, meta),
	}
}

func asStringSlice(v any) []string {
	switch arr := v.(type) {
	case []string:
		return arr
	case []any:
		out := make([]string, 0, len(arr))
		for _, x := range arr {
			if s := strings.TrimSpace(asString(x)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(arr) == "" {
			return nil
		}
		return []string{strings.TrimSpace(arr)}
	default:
		return nil
	}
}

func (s *Server) handleListContentTree(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Section        string `json:"section"`
		Prefix         string `json:"prefix"`
		Lang           string `json:"lang"`
		IncludeIgnored bool   `json:"include_ignored"`
		MaxDepth       int    `json:"max_depth"`
		Limit          int    `json:"limit"`
	}
	args.Section = "all"
	args.Lang = "all"
	args.Limit = 200
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit <= 0 || args.Limit > 1000 {
		args.Limit = 200
	}

	items, err := s.scanContentItems(args.Section, args.IncludeIgnored)
	if err != nil {
		return nil, err
	}

	prefix := strings.TrimPrefix(strings.TrimSpace(args.Prefix), "/")
	collections := map[string]int{}
	filtered := make([]ContentItem, 0, len(items))
	for _, it := range items {
		if prefix != "" && !strings.HasPrefix(it.Path, prefix) {
			continue
		}
		if args.Lang != "" && args.Lang != "all" && it.Lang != args.Lang {
			continue
		}
		if args.MaxDepth > 0 {
			depth := strings.Count(it.Path, "/")
			if depth > args.MaxDepth {
				continue
			}
		}
		if it.Collection != "" {
			collections[it.Section+"/"+it.Collection]++
		}
		filtered = append(filtered, it)
	}

	total := len(filtered)
	truncated := false
	if len(filtered) > args.Limit {
		filtered = filtered[:args.Limit]
		truncated = true
	}

	return map[string]any{
		"repo":        s.cfg.KnowledgeDir,
		"base_url":    s.cfg.BaseURL,
		"total":       total,
		"returned":    len(filtered),
		"truncated":   truncated,
		"collections": collections,
		"items":       filtered,
	}, nil
}

func (s *Server) handleSearchContent(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Query   string `json:"query"`
		Section string `json:"section"`
		Entity  string `json:"entity"`
		DocType string `json:"doc_type"`
		Tag     string `json:"tag"`
		Lang    string `json:"lang"`
		Limit   int    `json:"limit"`
	}
	args.Section = "all"
	args.Lang = "all"
	args.Limit = 20
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit <= 0 || args.Limit > 100 {
		args.Limit = 20
	}

	items, err := s.scanContentItems(args.Section, false)
	if err != nil {
		return nil, err
	}

	q := strings.ToLower(strings.TrimSpace(args.Query))
	type hit struct {
		ContentItem
		Score   int    `json:"score"`
		Snippet string `json:"snippet,omitempty"`
	}
	var hits []hit
	for _, it := range items {
		if args.Lang != "" && args.Lang != "all" && it.Lang != args.Lang {
			continue
		}
		if args.Entity != "" && !strings.EqualFold(it.Entity, args.Entity) {
			continue
		}
		if args.DocType != "" && !strings.EqualFold(it.DocType, args.DocType) {
			continue
		}
		if args.Tag != "" {
			matchedTag := false
			for _, t := range it.Tags {
				if strings.EqualFold(t, args.Tag) {
					matchedTag = true
					break
				}
			}
			if !matchedTag {
				continue
			}
		}

		score := 1
		snippet := it.Description
		if q != "" {
			score = 0
			if strings.Contains(strings.ToLower(it.Title), q) {
				score += 10
			}
			if strings.Contains(strings.ToLower(it.Description), q) {
				score += 6
			}
			if strings.Contains(strings.ToLower(it.Path), q) || strings.Contains(strings.ToLower(it.PublicURL), q) {
				score += 5
			}
			for _, t := range it.Tags {
				if strings.Contains(strings.ToLower(t), q) {
					score += 4
				}
			}
			if score == 0 {
				absPath, _, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, it.Path)
				if err == nil {
					if rawBytes, readErr := os.ReadFile(absPath); readErr == nil {
						bodyLower := strings.ToLower(string(rawBytes))
						if idx := strings.Index(bodyLower, q); idx >= 0 {
							score += 2
							snippet = extractSnippet(string(rawBytes), idx, len(q))
						}
					}
				}
			}
			if score == 0 {
				continue
			}
		}
		hits = append(hits, hit{ContentItem: it, Score: score, Snippet: snippet})
	}

	slices.SortFunc(hits, func(a, b hit) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	total := len(hits)
	if len(hits) > args.Limit {
		hits = hits[:args.Limit]
	}
	return map[string]any{
		"query":    args.Query,
		"total":    total,
		"returned": len(hits),
		"hits":     hits,
	}, nil
}

func extractSnippet(text string, matchIdx, matchLen int) string {
	start := max(0, matchIdx-80)
	end := min(len(text), matchIdx+matchLen+120)
	s := strings.ReplaceAll(text[start:end], "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if start > 0 {
		s = "..." + s
	}
	if end < len(text) {
		s = s + "..."
	}
	return s
}

func (s *Server) handleReadArticle(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Path string `json:"path"`
		URL  string `json:"url"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	targetRel := strings.TrimSpace(args.Path)
	if targetRel == "" && strings.TrimSpace(args.URL) != "" {
		wantURL := ensureTrailingSlash(strings.TrimPrefix(strings.TrimSpace(args.URL), s.cfg.BaseURL))
		items, err := s.scanContentItems("all", true)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.PublicURL == wantURL {
				targetRel = it.Path
				break
			}
		}
		if targetRel == "" {
			return nil, fmt.Errorf("no article found matching public url %q", wantURL)
		}
	}
	if targetRel == "" {
		return nil, fmt.Errorf("either 'path' or 'url' is required")
	}

	absPath, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, targetRel)
	if err != nil {
		return nil, err
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", cleanRel, err)
	}
	meta, body, hasFM, err := ParseMarkdownDocument(string(rawBytes))
	if err != nil {
		return nil, err
	}
	ignoreRules := content.LoadIgnoreRules(s.cfg.KnowledgeDir)
	pubURL := computePublicURL(cleanRel, meta)

	return map[string]any{
		"path":            cleanRel,
		"section":         sectionOfPath(cleanRel),
		"public_url":      pubURL,
		"canonical_url":   s.cfg.BaseURL + pubURL,
		"has_frontmatter": hasFM,
		"frontmatter":     meta,
		"body":            body,
		"headings":        ExtractHeadings(body),
		"excluded":        ignoreRules.IsExcluded(cleanRel),
		"noindex":         ignoreRules.IsNoindex(cleanRel),
		"schema":          ValidateArticle(cleanRel, meta, body),
	}, nil
}

func (s *Server) handlePlanContentChange(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		TargetPath  string         `json:"target_path"`
		Frontmatter map[string]any `json:"frontmatter"`
		Body        string         `json:"body"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	absPath, cleanRel, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, args.TargetPath)
	if err != nil {
		return nil, err
	}
	if err := validateArticlePath(cleanRel); err != nil {
		return nil, err
	}
	meta := args.Frontmatter
	if meta == nil {
		meta = map[string]any{}
	}

	_, statErr := os.Stat(absPath)
	exists := statErr == nil

	ignoreRules := content.LoadIgnoreRules(s.cfg.KnowledgeDir)
	excluded := ignoreRules.IsExcluded(cleanRel)
	noindex := ignoreRules.IsNoindex(cleanRel)
	pubURL := computePublicURL(cleanRel, meta)

	var conflicts []string
	if exists {
		conflicts = append(conflicts, fmt.Sprintf("file already exists at %s", cleanRel))
	}
	if excluded {
		conflicts = append(conflicts, fmt.Sprintf("path %s matches IGNORE.md exclude rules and will NOT be published", cleanRel))
	}

	if redirects, err := s.loadRedirects(); err == nil {
		if target, ok := redirects[pubURL]; ok {
			conflicts = append(conflicts, fmt.Sprintf("public URL %s currently has an active 301 redirect to %s", pubURL, target))
		}
	}

	// Suggest navigation placement based on collection directory.
	suggestedNav := ""
	if sectionOfPath(cleanRel) == "docs" {
		lang := detectLangFromPath(cleanRel, meta)
		_, subRel := stripLangRootPrefix(cleanRel)
		parts := strings.Split(subRel, "/")
		if len(parts) >= 3 {
			navPath := content.DocsNavWritePath(s.cfg.KnowledgeDir, lang)
			suggestedNav = fmt.Sprintf("%s (collection: %s)", navPath, parts[1])
		}
	}

	schema := ValidateArticle(cleanRel, meta, args.Body)
	return map[string]any{
		"target_path":      cleanRel,
		"section":          sectionOfPath(cleanRel),
		"exists":           exists,
		"excluded":         excluded,
		"noindex":          noindex,
		"public_url":       pubURL,
		"canonical_url":    s.cfg.BaseURL + pubURL,
		"conflicts":        conflicts,
		"schema":           schema,
		"suggested_nav":    suggestedNav,
		"ready_to_publish": len(conflicts) == 0 && schema.Valid,
	}, nil
}

func (s *Server) handleGetNavigation(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Lang string `json:"lang"`
	}
	args.Lang = "all"
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}

	langs := []string{"zh", "en"}
	if args.Lang == "zh" || args.Lang == "en" {
		langs = []string{args.Lang}
	}

	navPaths := content.DocsNavPaths(s.cfg.KnowledgeDir)
	out := map[string]any{}
	for _, lang := range langs {
		rel := navPaths[lang]
		if rel == "" {
			rel = content.DocsNavWritePath(s.cfg.KnowledgeDir, lang)
		}
		absPath, _, err := resolveSafeRepoPath(s.cfg.KnowledgeDir, rel)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			if os.IsNotExist(err) {
				out[lang] = map[string]any{"exists": false, "path": rel}
				continue
			}
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		var nav content.DocsNavigation
		if err := yaml.Unmarshal(data, &nav); err != nil {
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		itemCount := 0
		for _, sec := range nav.Sections {
			itemCount += len(sec.Items)
		}
		out[lang] = map[string]any{
			"exists":        true,
			"path":          rel,
			"section_count": len(nav.Sections),
			"item_count":    itemCount,
			"navigation":    nav,
		}
	}
	return out, nil
}

func (s *Server) loadRedirects() (map[string]string, error) {
	if strings.TrimSpace(s.cfg.RedirectsFile) == "" {
		return map[string]string{}, nil
	}
	raw, err := os.ReadFile(s.cfg.RedirectsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse redirects file: %w", err)
	}
	return m, nil
}

func (s *Server) handleListRedirects(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Query  string `json:"query"`
		Prefix string `json:"prefix"`
		Limit  int    `json:"limit"`
	}
	args.Limit = 100
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit <= 0 || args.Limit > 1000 {
		args.Limit = 100
	}

	redirects, err := s.loadRedirects()
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(redirects))
	q := strings.ToLower(strings.TrimSpace(args.Query))
	for k, v := range redirects {
		if args.Prefix != "" && !strings.HasPrefix(k, args.Prefix) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(k), q) && !strings.Contains(strings.ToLower(v), q) {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	total := len(keys)
	if len(keys) > args.Limit {
		keys = keys[:args.Limit]
	}
	type rule struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	rules := make([]rule, 0, len(keys))
	for _, k := range keys {
		rules = append(rules, rule{From: k, To: redirects[k]})
	}
	return map[string]any{
		"redirects_file": s.cfg.RedirectsFile,
		"total":          total,
		"returned":       len(rules),
		"rules":          rules,
	}, nil
}

func (s *Server) handleGetIgnoreRules(_ context.Context, _ json.RawMessage) (any, error) {
	ignorePath := filepath.Join(s.cfg.KnowledgeDir, "IGNORE.md")
	raw, err := os.ReadFile(ignorePath)
	exists := err == nil
	rules := content.LoadIgnoreRules(s.cfg.KnowledgeDir)
	return map[string]any{
		"path":     "IGNORE.md",
		"exists":   exists,
		"exclude":  rules.Exclude,
		"noindex":  rules.Noindex,
		"raw_text": string(raw),
	}, nil
}
