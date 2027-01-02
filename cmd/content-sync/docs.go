package main

import (
	"crypto/sha256"
	"encoding/hex"
	"bytes"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"docs.svc.plus/internal/content"
)

type docsReport struct {
	Revision    string            `json:"revision"`
	Collections int               `json:"collections"`
	PageCount   int               `json:"pageCount"`
	ZHPageCount int               `json:"zhPageCount"`
	ENPageCount int               `json:"enPageCount"`
	Pairs       int               `json:"pairs"`
	Assets      int               `json:"assets"`
	Pages       map[string]string `json:"pages"`
	Collection  map[string]string `json:"collectionDefaults"`
}

func syncKnowledgeDocs(repo, out, baseURL string) (docsReport, error) {
	report := docsReport{
		Pages:      map[string]string{},
		Collection: map[string]string{},
	}
	if rev, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output(); err == nil {
		report.Revision = strings.TrimSpace(string(rev))
	}

	snapshot, err := content.NewIndexer(repo).Build()
	if err != nil {
		return report, fmt.Errorf("index docs: %w", err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return report, err
	}

	// Copy docs/assets (CN/docs/assets, EN/docs/assets, or legacy docs/assets) into static/doc-assets.
	for _, rel := range []string{"CN/docs/assets", "EN/docs/assets", "docs/assets"} {
		assetsRoot := filepath.Join(repo, filepath.FromSlash(rel))
		if info, err := os.Stat(assetsRoot); err == nil && info.IsDir() {
			count, err := copyStaticTree(assetsRoot, filepath.Join(out, "static", "doc-assets"), 5*1024*1024)
			if err != nil {
				return report, err
			}
			report.Assets += count
		}
	}
	// Also publish repo-level assets/ (AI collaboration guide, global-mesh covers, etc.).
	repoAssets := filepath.Join(repo, "assets")
	if info, err := os.Stat(repoAssets); err == nil && info.IsDir() {
		count, err := copyStaticTree(repoAssets, filepath.Join(out, "static", "repo-assets"), 5*1024*1024)
		if err != nil {
			return report, err
		}
		report.Assets += count
	}

	navWeights := buildNavWeights(snapshot.DocsNavigationByLang)
	colWeights := buildCollectionNavWeights(snapshot.DocsNavigationByLang)

	// Root docs landing pages (_index.zh.md and _index.en.md).
	for _, lang := range []string{"zh", "en"} {
		homeTitle := "产品文档"
		homeDesc := "XWorkTech 产品文档、架构指南与运维手册。"
		if lang == "en" {
			homeTitle = "Documentation"
			homeDesc = "XWorkTech product documentation, architecture guides, and operational runbooks."
		}
		homeBody := homeDesc + "\n"
		if h, ok := snapshot.DocsHomeByLang[lang]; ok {
			if strings.TrimSpace(h.Title) != "" {
				homeTitle = h.Title
			}
			if strings.TrimSpace(h.Description) != "" {
				homeDesc = h.Description
			}
		} else if h, ok := snapshot.DocsHomeByLang["default"]; ok && lang == "zh" {
			if strings.TrimSpace(h.Title) != "" {
				homeTitle = h.Title
			}
			if strings.TrimSpace(h.Description) != "" {
				homeDesc = h.Description
			}
		}
		meta := map[string]any{
			"type":        "docs",
			"title":       homeTitle,
			"description": homeDesc,
		}
		if err := writeMarkdown(out, "content/_index."+lang+".md", meta, []byte(homeBody)); err != nil {
			return report, err
		}
	}

	exportedRoutes := map[string]struct{}{}
	assetMap := map[string]string{}

	for colIdx, col := range snapshot.Collections {
		report.Collections++
		defaultSlug := col.DefaultVersionSlug
		colWeight := 1000 + (colIdx+1)*10
		if w, ok := docsCollectionWeights[col.Slug]; ok {
			colWeight = w
		} else if w, ok := colWeights[col.Slug]; ok {
			colWeight = w
		}

		// Determine which languages actually have pages in this collection.
		langsPresent := map[string]bool{}
		for _, ver := range col.Versions {
			l := ver.Language
			if l != "en" {
				l = "zh"
			}
			langsPresent[l] = true
		}

		for _, lang := range []string{"zh", "en"} {
			if !langsPresent[lang] {
				continue
			}
			var defaultPage content.DocPage
			hasDefault := false
			if defaultSlug != "" {
				if p, ok := snapshot.PagesByKey[content.PageKeyWithLang(col.Slug, lang, defaultSlug)]; ok {
					defaultPage = p
					hasDefault = true
				} else if lang == "zh" {
					if p, ok := snapshot.PagesByKey[content.PageKey(col.Slug, defaultSlug)]; ok && p.Version.Language != "en" {
						defaultPage = p
						hasDefault = true
					}
				}
			}
			colDesc := cleanPublicSummary(col.Description)
			if colDesc == "" || isNoisyDocSummary(colDesc) || isNoisyDocSummary(col.Description) {
				colDesc = ""
			}
			colURL := "/" + col.Slug + "/"
			routePrefix := "/docs/"
			if lang == "en" {
				colURL = "/en/" + col.Slug + "/"
				routePrefix = "/docs/en/"
			}
			colTitle := col.Title
			if lang == "en" {
				if pretty, ok := docsCollectionTitlesEN[col.Slug]; ok {
					colTitle = pretty
				}
			}
			colMeta := map[string]any{
				"type":           "docs",
				"title":          colTitle,
				"description":    colDesc,
				"weight":         colWeight,
				"url":            colURL,
				"translationKey": col.Slug,
			}
			colBody := []byte(col.Description + "\n")
			if hasDefault {
				colMeta["title"] = defaultPage.Version.Title
				if d := cleanPublicSummary(defaultPage.Version.Description); d != "" && !isNoisyDocSummary(d) && !isNoisyDocSummary(defaultPage.Version.Description) {
					colMeta["description"] = d
				}
				colBody = prepareDocBody(repo, lang, out, defaultPage.Version, &report, assetMap)
				if lang == "zh" {
					report.Collection[routePrefix+col.Slug] = defaultPage.Version.Title
				}
			}
			// Collection cards use curated product summaries so upstream service READMEs
			// (re-copied daily by sync-service-docs.sh) cannot leak template text.
			if lang == "zh" {
				if summary, ok := docsCollectionSummaries[col.Slug]; ok {
					colMeta["description"] = summary
				}
			} else {
				if summary, ok := docsCollectionSummariesEN[col.Slug]; ok {
					colMeta["description"] = summary
				}
			}
			if desc, _ := colMeta["description"].(string); isNoisyDocSummary(desc) {
				colMeta["description"] = ""
			}
			if err := writeMarkdown(out, path.Join("content", col.Slug, "_index."+lang+".md"), colMeta, colBody); err != nil {
				return report, err
			}
		}

		// Group versions by normalized source key (under CN/EN) or slug so both
		// .zh.md and .en.md pair cleanly even when a CN file keeps a legacy
		// .zh-CN / -zh slug suffix in front matter.
		type slugPair struct {
			zh *content.DocPage
			en *content.DocPage
		}
		byKey := map[string]*slugPair{}
		keyOrder := []string{}
		for _, ver := range col.Versions {
			pk := docPairKey(col.Slug, ver)
			if _, ok := byKey[pk]; !ok {
				byKey[pk] = &slugPair{}
				keyOrder = append(keyOrder, pk)
			}
			l := ver.Language
			if l != "en" {
				l = "zh"
			}
			if l == "en" {
				if p, ok := snapshot.PagesByKey[content.PageKeyWithLang(col.Slug, "en", ver.Slug)]; ok {
					cp := p
					byKey[pk].en = &cp
				}
			} else {
				if p, ok := snapshot.PagesByKey[content.PageKeyWithLang(col.Slug, "zh", ver.Slug)]; ok {
					cp := p
					byKey[pk].zh = &cp
				} else if p, ok := snapshot.PagesByKey[content.PageKey(col.Slug, ver.Slug)]; ok && p.Version.Language != "en" {
					cp := p
					byKey[pk].zh = &cp
				}
			}
		}
		slices.Sort(keyOrder)

		for verIdx, pk := range keyOrder {
			pair := byKey[pk]
			if pair.zh != nil && pair.en != nil {
				report.Pairs++
			}
			for _, item := range []struct {
				lang string
				page *content.DocPage
			}{
				{"zh", pair.zh},
				{"en", pair.en},
			} {
				if item.page == nil {
					continue
				}
				lang := item.lang
				page := *item.page
				preferred := page.Version
				docTitle := normalizeMirrorDocTitleForLang(col.Slug, preferred.Title, lang)

				routePrefix := "/docs/"
				urlPrefix := "/"
				if lang == "en" {
					routePrefix = "/docs/en/"
					urlPrefix = "/en/"
				}
				route := routePrefix + col.Slug + "/" + preferred.Slug
				if _, dup := exportedRoutes[route]; dup {
					continue
				}
				exportedRoutes[route] = struct{}{}
				report.Pages[route] = docTitle
				report.PageCount++
				if lang == "en" {
					report.ENPageCount++
				} else {
					report.ZHPageCount++
				}

				weight := (verIdx + 1) * 10
				if w, ok := navWeights[route]; ok {
					weight = w
				} else if w, ok := navWeights["/docs/"+col.Slug+"/"+preferred.Slug]; ok {
					weight = w
				} else if preferred.Slug == defaultSlug {
					weight = 1
				}

				dateVal := preferred.UpdatedAt
				if _, err := time.Parse(time.RFC3339, dateVal); err != nil {
					dateVal = time.Now().UTC().Format(time.RFC3339)
				}

				docURL := urlPrefix + col.Slug + "/" + preferred.Slug + "/"
				docDesc := cleanPublicSummary(preferred.Description)
				if docDesc == "" || isNoisyDocSummary(docDesc) || isNoisyDocSummary(preferred.Description) {
					docDesc = ""
				}
				meta := map[string]any{
					"type":           "docs",
					"title":          docTitle,
					"description":    docDesc,
					"weight":         weight,
					"date":           dateVal,
					"tags":           preferred.Tags,
					"url":            docURL,
					"translationKey": col.Slug + "/" + pk,
				}
				if preferred.Category != "" {
					meta["categories"] = []string{preferred.Category}
				}
				if preferred.Canonical != "" {
					meta["canonical"] = preferred.Canonical
				}
				if preferred.Entity != "" {
					meta["entity"] = preferred.Entity
				}
				if preferred.DocType != "" {
					meta["doc_type"] = preferred.DocType
				}
				if _, err := time.Parse(time.RFC3339, preferred.UpdatedAt); err == nil {
					meta["lastmod"] = preferred.UpdatedAt
				}
				// Internal repository metadata files and frontmatter/IGNORE.md noindex pages
				// stay reachable but are marked noindex and dropped from the sitemap.
				if preferred.Noindex || isInternalDocMetaPage(preferred.Slug, pk) {
					meta["noindex"] = true
				}

				body := prepareDocBody(repo, lang, out, page.Version, &report, assetMap)
				// Sanitize filename to avoid Hugo leaf-bundle collisions (e.g. index.md / README.md).
				safeSlug := sanitizeDocFilename(preferred.Slug)
				targetFile := path.Join("content", col.Slug, "doc-"+safeSlug+"."+lang+".md")
				if err := writeMarkdown(out, targetFile, meta, body); err != nil {
					return report, fmt.Errorf("write doc %s: %w", route, err)
				}
			}
		}
	}

	if err := reorganizeDocsSidebar(out); err != nil {
		return report, fmt.Errorf("reorganize docs sidebar: %w", err)
	}

	_ = baseURL
	return report, nil
}

func docPairKey(colSlug string, ver content.DocVersion) string {
	src := filepath.ToSlash(ver.SourcePath)
	for _, root := range []string{"CN/docs/", "EN/docs/"} {
		prefix := root + colSlug + "/"
		if strings.HasPrefix(src, prefix) {
			rel := strings.TrimPrefix(src, prefix)
			rel = strings.TrimSuffix(rel, path.Ext(rel))
			rel = strings.TrimSuffix(rel, ".zh")
			rel = strings.TrimSuffix(rel, ".en")
			return rel
		}
	}
	return ver.Slug
}

var docsCollectionTitlesEN = map[string]string{
	"xworkmate":     "XWorkmate",
	"xconnect":      "XConnect",
	"xconnect-zero": "XConnect Zero",
	"03-rag-server": "RAG Server",
	"04-postgresql": "PostgreSQL",
}

func docAssetRelFromCandidate(repo, candidate string) (string, bool) {
	rel, err := filepath.Rel(repo, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	relSlash := filepath.ToSlash(rel)
	for _, prefix := range []string{"CN/docs/", "EN/docs/", "docs/"} {
		if strings.HasPrefix(relSlash, prefix) {
			return strings.TrimPrefix(relSlash, prefix), true
		}
	}
	return "", false
}

func resolveDocRootForSource(repo, srcAbs string) (rootAbs, rootLang string) {
	rel, err := filepath.Rel(repo, srcAbs)
	if err == nil {
		relSlash := filepath.ToSlash(rel)
		switch {
		case strings.HasPrefix(relSlash, "CN/docs/"):
			return filepath.Join(repo, "CN", "docs"), "zh"
		case strings.HasPrefix(relSlash, "EN/docs/"):
			return filepath.Join(repo, "EN", "docs"), "en"
		}
	}
	return filepath.Join(repo, "docs"), ""
}

func prepareDocBody(repo, lang, out string, ver content.DocVersion, report *docsReport, assetMap map[string]string) []byte {
	srcAbs := filepath.Join(repo, filepath.FromSlash(ver.SourcePath))
	docsRoot, rootLang := resolveDocRootForSource(repo, srcAbs)
	if rootLang == "" {
		rootLang = lang
	}
	body := rewriteDocMarkdownLinks([]byte(ver.Markdown), func(dest string) string {
		if strings.HasPrefix(strings.ToLower(dest), "file:") {
			return ""
		}
		if strings.HasPrefix(dest, "/https://") || strings.HasPrefix(dest, "/http://") {
			return strings.TrimPrefix(dest, "/")
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") ||
			strings.HasPrefix(dest, "mailto:") || strings.HasPrefix(dest, "#") {
			return dest
		}
		if strings.HasPrefix(dest, "/") && !strings.HasPrefix(dest, "/assets/") {
			return dest
		}
		u, err := url.Parse(dest)
		if err != nil || u.Path == "" {
			return dest
		}
		ext := strings.ToLower(path.Ext(u.Path))
		if ext == ".md" || ext == ".mdx" {
			return resolveDocSiblingURL(repo, docsRoot, rootLang, srcAbs, dest)
		}
		if isUnpublishedSourceExt(ext) {
			return ""
		}
		if isWebImageExt(ext) {
			candidates := []string{filepath.Clean(filepath.Join(filepath.Dir(srcAbs), filepath.FromSlash(u.Path)))}
			if strings.HasPrefix(dest, "/assets/") {
				candidates = []string{filepath.Join(repo, filepath.FromSlash(strings.TrimPrefix(dest, "/")))}
			} else if subRel, ok := docAssetRelFromCandidate(repo, candidates[0]); ok {
				// Shared doc images live once under CN/docs/; fall back across roots.
				candidates = append(candidates,
					filepath.Join(repo, "CN", "docs", filepath.FromSlash(subRel)),
					filepath.Join(repo, "EN", "docs", filepath.FromSlash(subRel)),
					filepath.Join(repo, "docs", filepath.FromSlash(subRel)),
				)
			}
			for _, candidate := range candidates {
				if mapped, ok := assetMap[candidate]; ok {
					return mapped
				}
				if docRel, ok := docAssetRelFromCandidate(repo, candidate); ok {
					if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() && info.Size() <= 5*1024*1024 {
						destRel := path.Join("doc-assets", docRel)
						if data, readErr := os.ReadFile(candidate); readErr == nil {
							if writeErr := writeFile(out, path.Join("static", destRel), data); writeErr == nil {
								publicURL := "/docs" + escapedPath(destRel)
								assetMap[candidate] = publicURL
								report.Assets++
								return publicURL
							}
						}
					}
				}
				if rel, err := filepath.Rel(repo, candidate); err == nil && !strings.HasPrefix(rel, "..") {
					relSlash := filepath.ToSlash(rel)
					if strings.HasPrefix(relSlash, "assets/") {
						if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() && info.Size() <= 5*1024*1024 {
							destRel := path.Join("repo-assets", strings.TrimPrefix(relSlash, "assets/"))
							if data, readErr := os.ReadFile(candidate); readErr == nil {
								if writeErr := writeFile(out, path.Join("static", destRel), data); writeErr == nil {
									publicURL := "/docs" + escapedPath(destRel)
									assetMap[candidate] = publicURL
									report.Assets++
									return publicURL
								}
							}
						}
					}
				}
			}
		}
		return dest
	})

	// Strip duplicate leading H1 when it matches frontmatter title.
	body = stripDuplicateH1(body, ver.Title)
	// Neutralize Hugo shortcode delimiters ({{< ... >}} / {{% ... %}}) in plain docs prose so raw template docs never break Hugo assembly.
	body = escapeHugoShortcodes(body)
	// Strip unsafe script/iframe tags without breaking code examples or inline angle-bracket placeholders.
	body = escapeUnsafeRawHTMLOutsideCode(body)
	return body
}

func resolveDocSiblingURL(repo, docsRoot, lang, source, destination string) string {
	u, err := url.Parse(destination)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" {
		return destination
	}
	target := filepath.Clean(filepath.Join(filepath.Dir(source), filepath.FromSlash(u.Path)))
	targetRoot := docsRoot
	targetLang := lang
	raw, err := os.ReadFile(target)
	if err != nil {
		// Check sibling lang suffixes (legacy flat layout) and cross-root CN/EN fallback.
		stem := strings.TrimSuffix(target, filepath.Ext(target))
		candidates := []string{stem + ".zh.md", stem + ".en.md"}
		if strings.HasSuffix(strings.ToLower(source), ".en.md") || lang == "en" {
			candidates = []string{stem + ".en.md", stem + ".zh.md"}
		}
		for _, candidate := range candidates {
			if data, readErr := os.ReadFile(candidate); readErr == nil {
				target = candidate
				raw = data
				err = nil
				break
			}
		}
		if err != nil {
			if subRel, ok := docAssetRelFromCandidate(repo, target); ok {
				for _, alt := range []struct {
					root string
					lang string
				}{
					{filepath.Join(repo, "EN", "docs"), "en"},
					{filepath.Join(repo, "CN", "docs"), "zh"},
				} {
					if alt.root == docsRoot {
						continue
					}
					candidate := filepath.Join(alt.root, filepath.FromSlash(subRel))
					if data, readErr := os.ReadFile(candidate); readErr == nil {
						target = candidate
						targetRoot = alt.root
						targetLang = alt.lang
						raw = data
						err = nil
						break
					}
				}
			}
		}
		if err != nil {
			return ""
		}
	}
	rel, err := filepath.Rel(targetRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	parts := strings.SplitN(filepath.ToSlash(rel), "/", 2)
	if len(parts) != 2 || parts[0] == "en" || parts[0] == "zh" || strings.HasPrefix(parts[0], ".") {
		return ""
	}
	meta, _, _ := splitFrontMatter(raw)
	slug := strings.TrimSuffix(parts[1], path.Ext(parts[1]))
	slug = strings.TrimSuffix(slug, ".zh")
	slug = strings.TrimSuffix(slug, ".en")
	slug = strings.TrimSuffix(slug, "/README")
	slug = strings.TrimSuffix(slug, "/index")
	if slug == "README" || slug == "index" || slug == "" {
		slug = "overview"
	}
	if s, ok := meta["slug"].(string); ok && strings.TrimSpace(s) != "" {
		slug = strings.TrimSpace(s)
	}
	urlPrefix := "/docs/"
	if targetLang == "en" {
		urlPrefix = "/docs/en/"
	}
	u.Path = urlPrefix + parts[0] + "/" + slug + "/"
	u.RawPath = ""
	return u.String()
}

func buildNavWeights(navByLang map[string]content.DocsNavigation) map[string]int {
	weights := map[string]int{}
	order := 10
	for _, lang := range []string{"zh", "default", "en"} {
		nav, ok := navByLang[lang]
		if !ok {
			continue
		}
		for _, section := range nav.Sections {
			for _, item := range section.Items {
				if item.Href == "" {
					continue
				}
				clean := "/" + strings.Trim(item.Href, "/")
				if !strings.HasPrefix(clean, "/docs/") {
					clean = "/docs" + clean
				}
				if _, exists := weights[clean]; !exists {
					weights[clean] = order
					order += 10
				}
			}
		}
	}
	return weights
}

func buildCollectionNavWeights(navByLang map[string]content.DocsNavigation) map[string]int {
	weights := map[string]int{}
	order := 10
	for _, lang := range []string{"zh", "default", "en"} {
		nav, ok := navByLang[lang]
		if !ok {
			continue
		}
		for _, section := range nav.Sections {
			for _, item := range section.Items {
				if item.Href == "" {
					continue
				}
				clean := strings.Trim(item.Href, "/")
				clean = strings.TrimPrefix(clean, "docs/")
				colSlug, _, _ := strings.Cut(clean, "/")
				if colSlug == "" {
					continue
				}
				if _, exists := weights[colSlug]; !exists {
					weights[colSlug] = order
					order += 10
				}
			}
		}
	}
	return weights
}

var nonSlugChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeDocFilename(slug string) string {
	s := strings.ReplaceAll(slug, "/", "--")
	s = nonSlugChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if s == "" {
		s = "page"
	}
	if s != strings.ReplaceAll(slug, "/", "--") {
		sum := sha256.Sum256([]byte(slug))
		s = s + "-" + hex.EncodeToString(sum[:4])
	}
	return s
}

func isWebImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".svg", ".gif":
		return true
	default:
		return false
	}
}

func copyStaticTree(src, dst string, maxBytes int64) (int, error) {
	count := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !isWebImageExt(ext) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxBytes {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, err
}

// docsCollectionSummaries holds reader-facing Chinese summaries for the /docs/ collection cards.
// They are defined here (not in knowledge/docs/01-console..04-postgresql) because those four
// directories are cleared and re-copied from the upstream service repositories every day.
// docsCollectionWeights keeps high-value content (whitepapers, core products,
// Open Platform solutions) at the top of /docs/ while placing daily-mirrored
// internal microservice reference collections after them.
var docsCollectionWeights = map[string]int{
	"get-started":              10,
	"whitepapers":              20,
	"xworkmate":                30,
	"xconnect":                 40,
	"xconnect-zero":            50,
	"open-platform":            60,
	"ai-collaboration-guide":   70,
	"performance-optimization": 80,
	"reference":                90,
	"website":                  100,
	"design":                   105,
	"core-concepts":            110,
	"integrations":             120,
	"01-console":               210,
	"02-accounts":              220,
	"03-rag-server":            230,
	"04-postgresql":            240,
}

var mirrorServiceTitlePrefixes = map[string]struct {
	prefix string
	tokens []string
}{
	"01-console":    {prefix: "Console 控制台", tokens: []string{"console", "控制台"}},
	"02-accounts":   {prefix: "Accounts 身份与计费", tokens: []string{"account", "账号", "身份"}},
	"03-rag-server": {prefix: "RAG Server 知识检索", tokens: []string{"rag"}},
	"04-postgresql": {prefix: "PostgreSQL 数据服务", tokens: []string{"postgres", "pg"}},
}

var mirrorServiceTitlePrefixesEN = map[string]struct {
	prefix string
	tokens []string
}{
	"01-console":    {prefix: "Console", tokens: []string{"console"}},
	"02-accounts":   {prefix: "Accounts", tokens: []string{"account", "identity", "billing"}},
	"03-rag-server": {prefix: "RAG Server", tokens: []string{"rag"}},
	"04-postgresql": {prefix: "PostgreSQL", tokens: []string{"postgres", "pg"}},
}

// normalizeMirrorDocTitle adds a service-name prefix to generic titles inside the
// four daily-mirrored service collections so /docs/ pages have unique, search-friendly titles.
func normalizeMirrorDocTitle(colSlug, title string) string {
	return normalizeMirrorDocTitleForLang(colSlug, title, "zh")
}

func normalizeMirrorDocTitleForLang(colSlug, title, lang string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return trimmed
	}
	table := mirrorServiceTitlePrefixes
	sep := "："
	if lang == "en" {
		table = mirrorServiceTitlePrefixesEN
		sep = ": "
	}
	cfg, ok := table[colSlug]
	if !ok {
		return trimmed
	}
	lower := strings.ToLower(trimmed)
	for _, tok := range cfg.tokens {
		if strings.Contains(lower, tok) {
			return trimmed
		}
	}
	return cfg.prefix + sep + trimmed
}

var docsCollectionSummariesEN = map[string]string{
	"get-started":              "Getting started: explore XWorkTech architecture whitepapers, Open Platform solutions, and XWorkmate, XConnect, and XConnect Zero docs.",
	"whitepapers":              "Architecture whitepapers covering cloud-neutral SaaS, multi-cloud platform engineering, Global Mesh, Fluxgate edge gateway, observability, and self-hosted AI bots.",
	"xworkmate":                "XWorkmate product documentation: DeepSeek Harness edition, AI Workspace architecture, A2A Agent Mesh, and SRE Agent workflows.",
	"xconnect":                 "XConnect product documentation: installation, configuration, smart routing, diagnostics, and subscription guides across platforms.",
	"xconnect-zero":            "XConnect Zero product documentation: self-hosted zero-trust overlay network control/data plane architecture, hybrid deployment, and console contracts.",
	"open-platform":            "Open Platform solutions: DevOps and multi-cloud governance, observability and FinOps, IaC/GitOps delivery, and platform operations runbooks.",
	"ai-collaboration-guide":   "Working with AI Reference Guide: six collaboration roles from Chat to Specialist and hybrid commercial/open-weight model routing.",
	"performance-optimization": "Performance & load testing: edge reverse-proxy evolution, low-latency streaming optimization, memory governance, and k6 benchmarks.",
	"reference":                "Cross-product technical reference: Proxy Server deployment patterns, Supabase/Stripe multi-entity architecture, QMD/MCP specs, and metadata contracts.",
	"website":                  "Company & compliance: XWork Technologies LLC homepage, product matrix, and app store review compliance specifications.",
	"design":                   "System design: Console and content-service architecture specs and platform operations center design.",
	"core-concepts":            "Core concepts: information architecture, bilingual organization, and publishing pipeline for XWorkTech documentation.",
	"integrations":             "Integrations: microservice documentation onboarding and automated synchronization workflows.",
	"01-console":               "[Service Reference] Console: unified Web console, user center, subscriptions & orders, admin panel, and operations.",
	"02-accounts":              "[Service Reference] Accounts: unified identity, plan quotas, Stripe billing, and transactional email docs.",
	"03-rag-server":            "[Service Reference] RAG Server: knowledge base ingestion, indexing, retrieval-augmented generation APIs, and operations.",
	"04-postgresql":            "[Service Reference] PostgreSQL: managed database architecture, deployment, migration, backup/recovery, and security runbooks.",
}

var docsCollectionSummaries = map[string]string{
	"get-started":              "入门导航：快速了解 XWorkTech 架构白皮书、Open Platform 解决方案与 XWorkmate、XConnect、XConnect Zero 核心产品文档。",
	"whitepapers":              "架构白皮书系列：云中立 SaaS、多云平台工程、Global Mesh、Fluxgate 边缘网关、可观测性与开源 AI Bot 自建技术白皮书。",
	"xworkmate":                "XWorkmate 核心产品文档：DeepSeek Harness 发行版、AI Workspace 顶层架构、A2A Agent Mesh 与 SRE Agent 闭环实践。",
	"xconnect":                 "XConnect 核心产品文档：跨平台 AI 联网与诊断客户端的安装配置、使用攻略、智能分流、网络排障与订阅开通指南。",
	"xconnect-zero":            "XConnect Zero 核心产品文档：可自托管零信任覆盖网络（xconnect-one）控制面与数据面架构、混合部署与控制台契约。",
	"open-platform":            "Open Platform 开源解决方案系列：DevOps 与多云治理解决方案合集、可观测数据与 FinOps、多云 IaC/GitOps 与平台交付手册。",
	"ai-collaboration-guide":   "《与 AI 协作参考指南》专栏：从 Chat 到 Specialist 的六大角色体系，以及商业闭源与开放权重模型的混合智能路由实践。",
	"performance-optimization": "性能与压测：边缘反向代理演进、低延迟流式传输优化、内存治理与全链路 k6 压测实测报告。",
	"reference":                "跨产品技术参考：Proxy Server 部署形态、Supabase 与 Stripe 多主体架构、QMD 与 MCP 网关规范及内容元数据契约。",
	"website":                  "公司与合规：XWork Technologies LLC 公司主页、产品矩阵与第三方应用商店合规审核规范。",
	"design":                   "系统架构设计：Console 与内容服务架构规范、平台操作中心设计文档。",
	"core-concepts":            "文档基础认知：围绕 XWorkTech 文档体系的信息架构、双语组织与发布流程。",
	"integrations":             "服务集成说明：平台微服务文档接入与自动化同步链路说明。",
	"01-console":               "【平台微服务参考】Console 控制台：统一 Web 控制台、用户中心、订阅与订单、管理后台及部署运维。",
	"02-accounts":              "【平台微服务参考】Accounts 身份与计费服务：统一账号认证、套餐配额、Stripe 结算与事务邮件文档。",
	"03-rag-server":            "【平台微服务参考】RAG Server 知识检索服务：知识库接入、文档索引、检索增强生成接口与部署运维。",
	"04-postgresql":            "【平台微服务参考】PostgreSQL 托管数据服务：数据库架构、部署迁移、备份恢复、安全策略与运维手册。",
}

// isNoisyDocSummary reports summaries that are upstream templates, raw Markdown tables,
// or legacy docs.svc.plus entry descriptions and must not appear on public cards.
func isNoisyDocSummary(desc string) bool {
	d := strings.TrimSpace(desc)
	if d == "" {
		return false
	}
	if strings.Contains(d, "bilingual canonical layer") || strings.Contains(d, "双语规范层") {
		return true
	}
	if strings.Contains(d, "docs.svc.plus") || strings.Contains(d, "svc.plus") {
		return true
	}
	if strings.Contains(d, "![") || strings.Contains(d, "/LICENSE") || strings.Contains(strings.ToLower(d), "license-mitnc") {
		return true
	}
	if strings.HasPrefix(d, "|") || strings.Count(d, "|") >= 3 {
		return true
	}
	if strings.Contains(d, "**多环境") || strings.HasPrefix(d, "**") {
		return true
	}
	return false
}

// internalDocMetaPages are repository housekeeping files that are published for
// reference but should not be indexed by search engines.
var internalDocMetaPages = map[string]bool{
	"AGENTS":            true,
	"DOC_COVERAGE":      true,
	"COMPLETION_REPORT": true,
	"SEO-AUDIT-REPORT":  true,
	"SEO-WORK-SUMMARY":  true,
}

func isInternalDocMetaPage(slugs ...string) bool {
	for _, slug := range slugs {
		if internalDocMetaPages[path.Base(strings.Trim(strings.TrimSpace(slug), "/"))] {
			return true
		}
	}
	return false
}

var nestedImageLinkRe = regexp.MustCompile(`\[(!\[[^\]\n]*\]\([^)\n]+\))\]\([ \t]*(<[^>\n]+>|[^\s)]+)([ \t]+(?:"[^"\n]*"|'[^'\n]*'))?[ \t]*\)`)

func isUnpublishedSourceExt(ext string) bool {
	switch ext {
	case ".py", ".sh", ".go", ".sql", ".yml", ".yaml", ".toml", ".json",
		".ts", ".tsx", ".js", ".jsx", ".tf", ".hcl", ".conf", ".cfg", ".ini", ".mk":
		return true
	default:
		return false
	}
}

// rewriteDocMarkdownLinks resolves both nested image-wrapped links
// ([![alt](img)](target.md)) and regular Markdown/HTML links while preserving
// fenced code blocks and inline code spans. Unresolved links (resolve == "")
// are cleanly unwrapped to readable text so published /docs/ pages emit zero
// relative .md/.py 404 hrefs.
func rewriteDocMarkdownLinks(body []byte, resolve func(string) string) []byte {
	// Pass 1: unwrap or rewrite nested image-wrapped links outside code fences.
	lines := bytes.Split(body, []byte("\n"))
	inFence := false
	for i, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("```")) || bytes.HasPrefix(trimmed, []byte("~~~")) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		lines[i] = nestedImageLinkRe.ReplaceAllFunc(line, func(match []byte) []byte {
			sub := nestedImageLinkRe.FindSubmatch(match)
			if len(sub) < 3 {
				return match
			}
			innerImg := sub[1]
			rawDest := string(sub[2])
			dest := strings.TrimSuffix(strings.TrimPrefix(rawDest, "<"), ">")
			resolved := resolve(dest)
			if resolved == "" {
				return innerImg
			}
			if resolved == dest {
				return match
			}
			if strings.HasPrefix(rawDest, "<") {
				resolved = "<" + resolved + ">"
			}
			var buf bytes.Buffer
			buf.WriteByte('[')
			buf.Write(innerImg)
			buf.WriteString("](")
			buf.WriteString(resolved)
			if len(sub) >= 4 {
				buf.Write(sub[3])
			}
			buf.WriteByte(')')
			return buf.Bytes()
		})
	}
	body = bytes.Join(lines, []byte("\n"))
	// Pass 2: Goldmark-aware standard link & image rewrite (skips code blocks/spans).
	return rewriteLinks(body, resolve)
}
