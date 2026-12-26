package main

import (
	"crypto/sha256"
	"encoding/hex"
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

	// Copy docs/assets into static/doc-assets so relative image references keep working cleanly.
	assetsRoot := filepath.Join(repo, "docs", "assets")
	if info, err := os.Stat(assetsRoot); err == nil && info.IsDir() {
		count, err := copyStaticTree(assetsRoot, filepath.Join(out, "static", "doc-assets"), 5*1024*1024)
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

	docsRoot := filepath.Join(repo, "docs")
	exportedRoutes := map[string]struct{}{}
	assetMap := map[string]string{}

	for colIdx, col := range snapshot.Collections {
		report.Collections++
		defaultSlug := col.DefaultVersionSlug
		var defaultPage content.DocPage
		hasDefault := false
		if defaultSlug != "" {
			if p, ok := snapshot.PagesByKey[col.Slug+"::"+defaultSlug]; ok {
				defaultPage = p
				hasDefault = true
			}
		}

		colWeight := 1000 + (colIdx+1)*10
		if w, ok := colWeights[col.Slug]; ok {
			colWeight = w
		}
		colMeta := map[string]any{
			"type":        "docs",
			"title":       col.Title,
			"description": col.Description,
			"weight":      colWeight,
			"url":         "/" + col.Slug + "/",
		}
		colBody := []byte(col.Description + "\n")
		if hasDefault {
			colMeta["title"] = defaultPage.Version.Title
			if strings.TrimSpace(defaultPage.Version.Description) != "" {
				colMeta["description"] = defaultPage.Version.Description
			}
			colBody = prepareDocBody(docsRoot, repo, out, defaultPage.Version, &report, assetMap)
			report.Collection["/docs/"+col.Slug] = defaultPage.Version.Title
		}
		if err := writeMarkdown(out, path.Join("content", col.Slug, "_index.zh.md"), colMeta, colBody); err != nil {
			return report, err
		}

		versions := slices.Clone(col.Versions)
		slices.SortFunc(versions, func(a, b content.DocVersion) int {
			return strings.Compare(a.Slug, b.Slug)
		})

		seenKey := map[string]bool{}
		for verIdx, ver := range versions {
			key := col.Slug + "::" + ver.Slug
			if seenKey[key] {
				continue
			}
			seenKey[key] = true
			page, ok := snapshot.PagesByKey[key]
			if !ok {
				continue
			}
			preferred := page.Version

			route := "/docs/" + col.Slug + "/" + preferred.Slug
			if _, dup := exportedRoutes[route]; dup {
				continue
			}
			exportedRoutes[route] = struct{}{}
			report.Pages[route] = preferred.Title
			report.PageCount++

			weight := (verIdx + 1) * 10
			if w, ok := navWeights[route]; ok {
				weight = w
			} else if preferred.Slug == defaultSlug {
				weight = 1
			}

			dateVal := preferred.UpdatedAt
			if _, err := time.Parse(time.RFC3339, dateVal); err != nil {
				dateVal = time.Now().UTC().Format(time.RFC3339)
			}

			docURL := "/" + col.Slug + "/" + preferred.Slug + "/"
			meta := map[string]any{
				"type":        "docs",
				"title":       preferred.Title,
				"description": preferred.Description,
				"weight":      weight,
				"date":        dateVal,
				"tags":        preferred.Tags,
				"url":         docURL,
			}
			if preferred.Category != "" {
				meta["categories"] = []string{preferred.Category}
			}

			body := prepareDocBody(docsRoot, repo, out, page.Version, &report, assetMap)
			// Sanitize filename to avoid Hugo leaf-bundle collisions (e.g. index.md / README.md).
			safeSlug := sanitizeDocFilename(ver.Slug)
			targetFile := path.Join("content", col.Slug, "doc-"+safeSlug+".zh.md")
			if err := writeMarkdown(out, targetFile, meta, body); err != nil {
				return report, fmt.Errorf("write doc %s: %w", route, err)
			}
		}
	}

	_ = baseURL
	return report, nil
}

func prepareDocBody(docsRoot, repo, out string, ver content.DocVersion, report *docsReport, assetMap map[string]string) []byte {
	srcAbs := filepath.Join(repo, filepath.FromSlash(ver.SourcePath))
	body := rewriteMarkdownDestinations([]byte(ver.Markdown), func(dest string) string {
		if strings.HasPrefix(strings.ToLower(dest), "file:") {
			return "#"
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") ||
			strings.HasPrefix(dest, "mailto:") || strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "/") {
			return dest
		}
		u, err := url.Parse(dest)
		if err != nil || u.Path == "" {
			return dest
		}
		ext := strings.ToLower(path.Ext(u.Path))
		if ext == ".md" || ext == ".mdx" {
			return resolveDocSiblingURL(docsRoot, srcAbs, dest)
		}
		if isWebImageExt(ext) {
			candidate := filepath.Clean(filepath.Join(filepath.Dir(srcAbs), filepath.FromSlash(u.Path)))
			if rel, err := filepath.Rel(docsRoot, candidate); err == nil && !strings.HasPrefix(rel, "..") {
				if mapped, ok := assetMap[candidate]; ok {
					return mapped
				}
				if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() && info.Size() <= 5*1024*1024 {
					destRel := path.Join("doc-assets", filepath.ToSlash(rel))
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

func resolveDocSiblingURL(docsRoot, source, destination string) string {
	u, err := url.Parse(destination)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" {
		return destination
	}
	target := filepath.Clean(filepath.Join(filepath.Dir(source), filepath.FromSlash(u.Path)))
	raw, err := os.ReadFile(target)
	if err != nil {
		stem := strings.TrimSuffix(target, filepath.Ext(target))
		candidates := []string{stem + ".zh.md", stem + ".en.md"}
		if strings.HasSuffix(strings.ToLower(source), ".en.md") {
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
			return destination
		}
	}
	rel, err := filepath.Rel(docsRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return destination
	}
	parts := strings.SplitN(filepath.ToSlash(rel), "/", 2)
	if len(parts) != 2 || parts[0] == "en" || parts[0] == "zh" || strings.HasPrefix(parts[0], ".") {
		return destination
	}
	meta, _, _ := splitFrontMatter(raw)
	slug := strings.TrimSuffix(parts[1], path.Ext(parts[1]))
	slug = strings.TrimSuffix(slug, "/README")
	slug = strings.TrimSuffix(slug, "/index")
	if slug == "README" || slug == "index" || slug == "" {
		slug = "overview"
	}
	if s, ok := meta["slug"].(string); ok && strings.TrimSpace(s) != "" {
		slug = strings.TrimSpace(s)
	}
	u.Path = "/docs/" + parts[0] + "/" + slug + "/"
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
