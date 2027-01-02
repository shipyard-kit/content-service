package content

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"docs.svc.plus/internal/render"
	"gopkg.in/yaml.v3"
)

type Indexer struct {
	RepoPath string
}

func NewIndexer(repoPath string) *Indexer {
	return &Indexer{RepoPath: repoPath}
}

func (i *Indexer) Build() (*Snapshot, error) {
	docsNavigation, err := i.buildDocsNavigation()
	if err != nil {
		return nil, err
	}
	collections, pagesByKey, err := i.buildDocs()
	if err != nil {
		return nil, err
	}
	blogs, blogMap, categories, err := i.buildBlogs()
	if err != nil {
		return nil, err
	}
	products, productMap, err := i.buildWebsiteProducts()
	if err != nil {
		return nil, err
	}
	homepageByLang := i.buildWebsiteHomepage()
	sourceHashes, contentHash, err := i.buildSourceHashes()
	if err != nil {
		return nil, err
	}

	return &Snapshot{
		DocsHomeByLang:            i.buildDocsHome(),
		DocsNavigationByLang:      docsNavigation,
		Collections:               collections,
		CollectionsBySlug:         mapCollections(collections),
		PagesByKey:                pagesByKey,
		Blogs:                     blogs,
		BlogsBySlug:               blogMap,
		BlogCategories:            categories,
		WebsiteProducts:           products,
		WebsiteProductsBySlugLang: productMap,
		WebsiteHomepageByLang:     homepageByLang,
		SourceHashes:              sourceHashes,
		ContentHash:               contentHash,
	}, nil
}

// buildSourceHashes creates a deterministic content fingerprint without storing
// content outside the in-memory snapshot. It is used for observability,
// conditional reloads, and proving that an unchanged content revision remains
// unchanged across reloads.
func (i *Indexer) buildSourceHashes() (map[string]string, string, error) {
	hashes := make(map[string]string)
	for _, rootName := range []string{"CN/docs", "EN/docs", "CN/content", "EN/content", "docs", "content"} {
		root := filepath.Join(i.RepoPath, filepath.FromSlash(rootName))
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, "", fmt.Errorf("stat %s: %w", rootName, err)
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !isHashableSource(path) {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(i.RepoPath, path)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(raw)
			hashes[filepath.ToSlash(relative)] = hex.EncodeToString(digest[:])
			return nil
		})
		if err != nil {
			return nil, "", fmt.Errorf("hash %s: %w", rootName, err)
		}
	}

	paths := make([]string, 0, len(hashes))
	for path := range hashes {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	combined := sha256.New()
	for _, path := range paths {
		_, _ = combined.Write([]byte(path))
		_, _ = combined.Write([]byte{0})
		_, _ = combined.Write([]byte(hashes[path]))
		_, _ = combined.Write([]byte{0})
	}
	return hashes, hex.EncodeToString(combined.Sum(nil)), nil
}

func isHashableSource(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".mdx" || ext == ".yaml" || ext == ".yml"
}

func (i *Indexer) buildDocsNavigation() (map[string]DocsNavigation, error) {
	result := map[string]DocsNavigation{}
	files := DocsNavPaths(i.RepoPath)
	for lang, rel := range files {
		raw, err := os.ReadFile(filepath.Join(i.RepoPath, filepath.FromSlash(rel)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var nav DocsNavigation
		if err := yaml.Unmarshal(raw, &nav); err != nil {
			return nil, err
		}
		result[lang] = nav
	}
	return result, nil
}

func (i *Indexer) buildDocsHome() map[string]DocsHome {
	result := map[string]DocsHome{}
	candidates := map[string][]string{
		"zh":      {"CN/docs/index.md", "CN/docs/README.md", "docs/zh/README.md"},
		"en":      {"EN/docs/index.md", "EN/docs/README.md", "docs/en/README.md"},
		"default": {"CN/docs/index.md", "docs/index.md"},
	}
	for lang, rels := range candidates {
		for _, rel := range rels {
			content, err := os.ReadFile(filepath.Join(i.RepoPath, filepath.FromSlash(rel)))
			if err != nil {
				continue
			}
			meta, body := parseFrontmatter(string(content))
			html, _, title, excerpt, renderErr := render.RenderMarkdown(body)
			if renderErr != nil {
				continue
			}
			result[lang] = DocsHome{
				Title:       pickString(meta, "title", title, "Documentation"),
				Description: pickString(meta, "description", excerpt, ""),
				HTML:        html,
			}
			break
		}
	}
	if _, ok := result["default"]; !ok {
		result["default"] = DocsHome{Title: "Documentation"}
	}
	return result
}

func (i *Indexer) buildDocs() ([]DocCollection, map[string]DocPage, error) {
	roots := ContentRoots(i.RepoPath, "docs")
	if len(roots) == 0 {
		return []DocCollection{}, map[string]DocPage{}, nil
	}
	ignoreRules := LoadIgnoreRules(i.RepoPath)
	colMap := make(map[string]*DocCollection)
	pages := make(map[string]DocPage)
	for _, lr := range roots {
		root := filepath.Join(i.RepoPath, filepath.FromSlash(lr.RelDir))
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, nil, fmt.Errorf("read docs root %s: %w", lr.RelDir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == "zh" || name == "en" || strings.HasPrefix(name, ".") {
				continue
			}
			collectionPath := filepath.Join(root, name)
			versions := make([]DocVersion, 0)
			err = filepath.WalkDir(collectionPath, func(path string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				relToCol, _ := filepath.Rel(collectionPath, path)
				relSlash := filepath.ToSlash(relToCol)
				if d.IsDir() {
					if relSlash != "." && isExcludedDocDir(d.Name()) {
						return filepath.SkipDir
					}
					return nil
				}
				if !isMarkdown(path) {
					return nil
				}
				repoRel, _ := filepath.Rel(i.RepoPath, path)
				repoRelSlash := filepath.ToSlash(repoRel)
				if isExcludedDocFile(relSlash) || ignoreRules.IsExcluded(repoRelSlash) {
					return nil
				}
				version, page, skip, buildErr := buildDocVersion(i.RepoPath, lr.RelDir, lr.Lang, name, path)
				if buildErr == nil && !skip && ignoreRules.IsNoindex(repoRelSlash) {
					version.Noindex = true
					page.Version.Noindex = true
				}
				if buildErr != nil {
					return buildErr
				}
				if skip {
					return nil
				}
				versions = append(versions, version)
				if version.Language != "" {
					lkey := pageKeyWithLang(name, version.Language, version.Slug)
					if existing, exists := pages[lkey]; !exists || preferDocPage(page, existing) {
						pages[lkey] = page
					}
				}
				key := pageKey(name, version.Slug)
				if existing, exists := pages[key]; !exists || preferDocPage(page, existing) {
					pages[key] = page
				}
				return nil
			})
			if err != nil {
				return nil, nil, err
			}
			if len(versions) == 0 {
				continue
			}
			col, exists := colMap[name]
			if !exists {
				col = &DocCollection{
					Slug:  name,
					Title: humanize(strings.TrimPrefix(name, "0")),
				}
				colMap[name] = col
			}
			col.Versions = append(col.Versions, versions...)
		}
	}
	collections := make([]DocCollection, 0, len(colMap))
	for _, col := range colMap {
		sortDocVersions(col.Versions)
		primary := col.Versions[0]
		defaultSlug := primary.Slug
		for _, version := range col.Versions {
			if version.Slug == "overview" {
				defaultSlug = version.Slug
				primary = version
				break
			}
		}
		if preferred, ok := pages[pageKey(col.Slug, defaultSlug)]; ok {
			primary = preferred.Version
		}
		col.Description = primary.Description
		col.UpdatedAt = primary.UpdatedAt
		col.Tags = CollectTags(col.Versions)
		col.DefaultVersionSlug = defaultSlug
		collections = append(collections, *col)
	}
	slices.SortFunc(collections, func(a, b DocCollection) int {
		return strings.Compare(a.Slug, b.Slug)
	})
	for idx := range collections {
		collection := collections[idx]
		for _, version := range collection.Versions {
			if page, ok := pages[pageKey(collection.Slug, version.Slug)]; ok {
				page.Collection = collection
				pages[pageKey(collection.Slug, version.Slug)] = page
			}
			if version.Language != "" {
				lkey := pageKeyWithLang(collection.Slug, version.Language, version.Slug)
				if page, ok := pages[lkey]; ok {
					page.Collection = collection
					pages[lkey] = page
				}
			}
		}
	}
	return collections, pages, nil
}

func (i *Indexer) buildBlogs() ([]BlogPost, map[string]BlogPost, []BlogCategory, error) {
	roots := ContentRoots(i.RepoPath, "content")
	if len(roots) == 0 {
		return []BlogPost{}, map[string]BlogPost{}, []BlogCategory{}, nil
	}
	posts := make([]BlogPost, 0)
	postMap := make(map[string]BlogPost)
	categoryMap := make(map[string]BlogCategory)
	for _, lr := range roots {
		root := filepath.Join(i.RepoPath, filepath.FromSlash(lr.RelDir))
		cats, err := discoverBlogCategories(root)
		if err != nil {
			return nil, nil, nil, err
		}
		for k, v := range cats {
			if _, exists := categoryMap[k]; !exists {
				categoryMap[k] = v
			}
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !isMarkdown(path) {
				return nil
			}
			relative, _ := filepath.Rel(root, path)
			relSlash := filepath.ToSlash(relative)
			if strings.HasPrefix(relSlash, "website/") || relSlash == "website" {
				return nil
			}
			post, err := buildBlogPost(lr.RelDir, lr.Lang, root, path)
			if err != nil {
				return err
			}
			posts = append(posts, post)
			if post.Language != "" {
				postMap[post.Slug+":"+post.Language] = post
			}
			if existing, exists := postMap[post.Slug]; !exists || (existing.Language != "zh" && post.Language == "zh") {
				postMap[post.Slug] = post
			}
			if post.Category != nil {
				categoryMap[post.Category.Key] = *post.Category
			}
			return nil
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}
	slices.SortFunc(posts, func(a, b BlogPost) int {
		return strings.Compare(b.Date, a.Date)
	})
	categories := make([]BlogCategory, 0, len(categoryMap))
	for _, category := range categoryMap {
		categories = append(categories, category)
	}
	slices.SortFunc(categories, func(a, b BlogCategory) int {
		return strings.Compare(a.Key, b.Key)
	})
	return posts, postMap, categories, nil
}

// discoverBlogCategories seeds the category list from the content directory
// layout. This keeps empty categories visible in the API and lets a newly
// added top-level knowledge directory appear without a Portal code change.
func discoverBlogCategories(root string) (map[string]BlogCategory, error) {
	categoryMap := make(map[string]BlogCategory)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Name() == "website" {
			continue
		}
		if entry.Name() == "00-global" {
			children, err := os.ReadDir(filepath.Join(root, entry.Name()))
			if err != nil {
				return nil, err
			}
			for _, child := range children {
				if !child.IsDir() || strings.HasPrefix(child.Name(), ".") {
					continue
				}
				if category := resolveBlogCategory([]string{entry.Name(), child.Name()}); category != nil {
					categoryMap[category.Key] = *category
				}
			}
			continue
		}
		if category := resolveBlogCategory([]string{entry.Name()}); category != nil {
			categoryMap[category.Key] = *category
		}
	}
	return categoryMap, nil
}

type rawProductFrontmatter struct {
	Hero      WebsiteHero            `yaml:"hero"`
	Wizard    *WebsiteWizard         `yaml:"wizard,omitempty"`
	Showcases []WebsiteShowcase      `yaml:"showcases"`
	Solutions []WebsiteSolutionGroup `yaml:"solutions,omitempty"`
}

func (i *Indexer) buildWebsiteProducts() ([]WebsiteProduct, map[string]WebsiteProduct, error) {
	root := filepath.Join(i.RepoPath, "content", "website", "product")
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return []WebsiteProduct{}, map[string]WebsiteProduct{}, nil
	} else if err != nil {
		return nil, nil, err
	}

	products := make([]WebsiteProduct, 0)
	productMap := make(map[string]WebsiteProduct)

	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, fmt.Errorf("read website product root: %w", err)
	}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		slug := entry.Name()
		productDir := filepath.Join(root, slug)

		_ = filepath.WalkDir(productDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !isMarkdown(path) {
				return nil
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			stat, _ := os.Stat(path)

			frontmatterBytes, _ := extractFrontmatterRaw(string(raw))
			var rawData rawProductFrontmatter
			if len(frontmatterBytes) > 0 {
				_ = yaml.Unmarshal(frontmatterBytes, &rawData)
			}

			if strings.TrimSpace(rawData.Hero.Title) == "" {
				rawData.Hero.Title = humanize(slug)
			}
			if strings.TrimSpace(rawData.Hero.CTA.Href) == "" {
				rawData.Hero.CTA.Href = "/download"
			}
			if strings.TrimSpace(rawData.Hero.CTA.Label) == "" {
				rawData.Hero.CTA.Label = "Download"
			}

			rel, _ := filepath.Rel(productDir, path)
			parts := strings.Split(filepath.ToSlash(rel), "/")
			lang := "zh"
			if len(parts) >= 2 && (parts[0] == "zh" || parts[0] == "en") {
				lang = parts[0]
			}

			var updatedAt string
			if stat != nil {
				updatedAt = stat.ModTime().UTC().Format(time.RFC3339)
			}

			sourcePath, _ := filepath.Rel(i.RepoPath, path)

			prod := WebsiteProduct{
				Slug:       slug,
				Language:   lang,
				Hero:       rawData.Hero,
				Wizard:     rawData.Wizard,
				Showcases:  rawData.Showcases,
				Solutions:  rawData.Solutions,
				SourcePath: filepath.ToSlash(sourcePath),
				UpdatedAt:  updatedAt,
			}

			products = append(products, prod)
			productMap[slug+":"+lang] = prod
			if lang == "zh" {
				if _, exists := productMap[slug]; !exists {
					productMap[slug] = prod
				}
			}
			return nil
		})
	}

	slices.SortFunc(products, func(a, b WebsiteProduct) int {
		return strings.Compare(a.Slug, b.Slug)
	})

	return products, productMap, nil
}

func (i *Indexer) buildWebsiteHomepage() map[string]map[string]any {
	result := map[string]map[string]any{}
	files := map[string]string{
		"zh":      filepath.Join(i.RepoPath, "content", "website", "homepage", "zh", "marketing.md"),
		"en":      filepath.Join(i.RepoPath, "content", "website", "homepage", "en", "marketing.md"),
		"default": filepath.Join(i.RepoPath, "content", "website", "homepage", "zh", "marketing.md"),
	}
	for lang, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		meta, _ := parseFrontmatter(string(raw))
		if len(meta) > 0 {
			result[lang] = meta
		}
	}
	return result
}

func buildDocVersion(repoPath, rootRelDir, rootLang, collection, absolutePath string) (DocVersion, DocPage, bool, error) {
	docsRoot := filepath.Join(repoPath, filepath.FromSlash(rootRelDir))
	raw, err := os.ReadFile(absolutePath)
	if err != nil {
		return DocVersion{}, DocPage{}, false, err
	}
	stat, err := os.Stat(absolutePath)
	if err != nil {
		return DocVersion{}, DocPage{}, false, err
	}
	meta, body := parseFrontmatter(string(raw))
	if isDraftMeta(meta) || isPlaceholderDoc(body) {
		return DocVersion{}, DocPage{}, true, nil
	}
	html, toc, title, excerpt, err := render.RenderMarkdownWithLinks(body, func(destination string) string {
		return resolveDocLink(docsRoot, rootLang, absolutePath, destination)
	})
	if err != nil {
		return DocVersion{}, DocPage{}, false, err
	}
	relative, _ := filepath.Rel(filepath.Join(docsRoot, collection), absolutePath)
	slug := pickString(meta, "slug", docSlug(relative), "overview")
	language := rootLang
	if language == "" {
		language = pickString(meta, "lang", "", "")
		if language == "" {
			lower := strings.ToLower(absolutePath)
			if strings.HasSuffix(lower, ".en.md") || strings.HasSuffix(lower, ".en.mdx") {
				language = "en"
			} else if strings.HasSuffix(lower, ".zh.md") || strings.HasSuffix(lower, ".zh.mdx") {
				language = "zh"
			}
		}
	}
	urlPrefix := "/docs"
	if rootLang == "en" {
		urlPrefix = "/docs/en"
	}
	version := DocVersion{
		Slug:        slug,
		Label:       pickString(meta, "version", filepath.Base(slug), "latest"),
		Title:       pickString(meta, "title", title, humanize(filepath.Base(slug))),
		Description: pickString(meta, "description", excerpt, ""),
		Language:    language,
		UpdatedAt:   stat.ModTime().UTC().Format(time.RFC3339),
		Tags:        stringSlice(meta["tags"]),
		Markdown:    body,
		Plaintext:   render.ToPlaintext(body),
		SourcePath:  filepath.ToSlash(filepath.Join(filepath.FromSlash(rootRelDir), collection, relative)),
		Noindex:     pickBool(meta, "noindex"),
		Canonical:   pickString(meta, "canonical", "", ""),
		Entity:      pickString(meta, "entity", "", ""),
		DocType:     pickString(meta, "doc_type", "", ""),
		HTML:        html,
		TOC:         mapTOC(toc),
		Category:    pickString(meta, "category", "", ""),
	}
	page := DocPage{
		Version: version,
		Breadcrumbs: []Crumb{
			{Label: "Documentation", Href: urlPrefix},
			{Label: humanize(strings.TrimPrefix(collection, "0")), Href: urlPrefix + "/" + collection},
			{Label: version.Title, Href: urlPrefix + "/" + collection + "/" + slug},
		},
	}
	return version, page, false, nil
}

// resolveDocLink maps only existing source documents to their exported routes.
func resolveDocLink(docsRoot, rootLang, source, destination string) string {
	u, err := url.Parse(destination)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") || !isMarkdown(u.Path) {
		return destination
	}
	target := filepath.Clean(filepath.Join(filepath.Dir(source), filepath.FromSlash(u.Path)))
	rel, err := filepath.Rel(docsRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return destination
	}
	parts := strings.SplitN(filepath.ToSlash(rel), "/", 2)
	if len(parts) != 2 || parts[0] == "en" || parts[0] == "zh" || strings.HasPrefix(parts[0], ".") {
		return destination
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		// Fall back to localized sibling documents (e.g. foo.zh.md / foo.en.md)
		// when a guide links to foo.md without the language suffix.
		stem := strings.TrimSuffix(target, filepath.Ext(target))
		candidates := []string{stem + ".zh.md", stem + ".en.md"}
		if strings.HasSuffix(strings.ToLower(source), ".en.md") || rootLang == "en" {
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
	rel, err = filepath.Rel(docsRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return destination
	}
	parts = strings.SplitN(filepath.ToSlash(rel), "/", 2)
	if len(parts) != 2 {
		return destination
	}
	meta, _ := parseFrontmatter(string(raw))
	urlPrefix := "/docs/"
	if rootLang == "en" {
		urlPrefix = "/docs/en/"
	}
	u.Path = urlPrefix + parts[0] + "/" + pickString(meta, "slug", docSlug(parts[1]), "overview")
	u.RawPath = ""
	return u.String()
}

func buildBlogPost(rootRelDir, rootLang, contentRoot, absolutePath string) (BlogPost, error) {
	raw, err := os.ReadFile(absolutePath)
	if err != nil {
		return BlogPost{}, err
	}
	stat, err := os.Stat(absolutePath)
	if err != nil {
		return BlogPost{}, err
	}
	meta, body := parseFrontmatter(string(raw))
	html, toc, title, excerpt, err := render.RenderMarkdown(body)
	if err != nil {
		return BlogPost{}, err
	}
	relative, _ := filepath.Rel(contentRoot, absolutePath)
	slug := strings.TrimSuffix(filepath.ToSlash(relative), filepath.Ext(relative))
	category := resolveBlogCategory(strings.Split(slug, "/"))
	date := pickString(meta, "date", stat.ModTime().UTC().Format(time.RFC3339), "")
	author := pickString(meta, "author", "", "")
	lang := rootLang
	if lang == "" {
		lang = "en"
		if containsCJK(title + " " + body) {
			lang = "zh"
		}
	}
	return BlogPost{
		Slug:       slug,
		Title:      pickString(meta, "title", title, humanize(filepath.Base(slug))),
		Author:     author,
		Date:       date,
		Tags:       stringSlice(meta["tags"]),
		Excerpt:    pickString(meta, "excerpt", excerpt, ""),
		HTML:       html,
		TOC:        mapTOC(toc),
		Category:   category,
		Language:   lang,
		SourcePath: filepath.ToSlash(filepath.Join(filepath.FromSlash(rootRelDir), relative)),
		Plaintext:  render.ToPlaintext(body),
	}, nil
}

func extractFrontmatterRaw(raw string) ([]byte, string) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return nil, raw
	}
	rest := strings.TrimPrefix(normalized, "---\n")
	idx := strings.Index(rest, "\n---\n")
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			return []byte(strings.TrimSuffix(rest, "\n---")), ""
		}
		return nil, raw
	}
	return []byte(rest[:idx]), rest[idx+5:]
}

var fmMissingSpaceRe = regexp.MustCompile(`(?m)^(title|description|author|slug|lang|category|date):([^\s])`)

func parseFrontmatter(raw string) (map[string]any, string) {
	frontmatterBytes, body := extractFrontmatterRaw(raw)
	if len(frontmatterBytes) == 0 {
		return map[string]any{}, body
	}
	meta := map[string]any{}
	if err := yaml.Unmarshal(frontmatterBytes, &meta); err != nil {
		repaired := fmMissingSpaceRe.ReplaceAll(frontmatterBytes, []byte("$1: $2"))
		meta = map[string]any{}
		if repairErr := yaml.Unmarshal(repaired, &meta); repairErr != nil {
			// Strip malformed frontmatter block so raw YAML never leaks into rendered summaries.
			return map[string]any{}, body
		}
	}
	return meta, body
}

func isDraftMeta(meta map[string]any) bool {
	raw, ok := meta["draft"]
	if !ok || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func isExcludedDocDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "tasks", "plans", "issues", "audits", "incidents", "10-tasks-archive":
		return true
	default:
		return false
	}
}

func isExcludedDocFile(relSlash string) bool {
	lower := strings.ToLower(relSlash)
	base := strings.ToLower(filepath.Base(relSlash))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if strings.HasSuffix(stem, "-xhs") || strings.HasSuffix(stem, "_xhs") || strings.Contains(stem, "-xhs-") {
		return true
	}
	for _, seg := range strings.Split(lower, "/") {
		if isExcludedDocDir(seg) {
			return true
		}
	}
	return false
}

func isPlaceholderDoc(body string) bool {
	trimmed := strings.TrimSpace(body)
	if len(trimmed) == 0 {
		return true
	}
	if len(trimmed) < 600 {
		if strings.Contains(trimmed, "TODO:") || strings.Contains(trimmed, "TODO：") {
			return true
		}
	}
	if len(trimmed) < 260 {
		if strings.Contains(trimmed, "概览（已迁移）") || strings.Contains(trimmed, "（已迁移）") || strings.Contains(trimmed, "(Legacy)") {
			return true
		}
	}
	return false
}

func docPagePriority(p DocPage) int {
	score := 0
	lang := strings.ToLower(strings.TrimSpace(p.Version.Language))
	src := strings.ToLower(p.Version.SourcePath)
	switch {
	case lang == "zh" || strings.HasSuffix(src, ".zh.md"):
		score += 100
	case lang == "" && containsCJK(p.Version.Title):
		score += 60
	case lang == "":
		score += 40
	case lang == "en" || strings.HasSuffix(src, ".en.md"):
		score += 10
	}
	base := strings.ToLower(filepath.Base(src))
	if base == "readme.md" || base == "overview.zh.md" {
		score += 20
	} else if base == "overview.md" || base == "index.md" {
		score += 10
	}
	return score
}

func preferDocPage(candidate, existing DocPage) bool {
	return docPagePriority(candidate) > docPagePriority(existing)
}

func pickString(meta map[string]any, key string, fallback string, defaultValue string) string {
	if raw, ok := meta[key]; ok {
		if value, ok := raw.(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	if strings.TrimSpace(fallback) != "" {
		return strings.TrimSpace(fallback)
	}
	return defaultValue
}

func stringSlice(value any) []string {
	switch typed := value.(type) {
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, ok := item.(string); ok && strings.TrimSpace(str) != "" {
				out = append(out, strings.TrimSpace(str))
			}
		}
		return out
	case []string:
		return typed
	default:
		return []string{}
	}
}

func pickBool(meta map[string]any, key string) bool {
	raw, ok := meta[key]
	if !ok || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func docSlug(relative string) string {
	slug := strings.TrimSuffix(filepath.ToSlash(relative), filepath.Ext(relative))
	slug = strings.TrimSuffix(slug, ".zh")
	slug = strings.TrimSuffix(slug, ".en")
	slug = strings.TrimSuffix(slug, "/README")
	slug = strings.TrimSuffix(slug, "/index")
	if slug == "README" || slug == "index" || slug == "" {
		return "overview"
	}
	return slug
}

func humanize(value string) string {
	value = strings.Trim(value, "-_/")
	value = regexp.MustCompile(`^\d+[-_]*`).ReplaceAllString(value, "")
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == '-' || r == '_' || r == '/'
	})
	for i := range parts {
		if parts[i] == "" {
			continue
		}
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, " ")
}

func isMarkdown(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".mdx"
}

func sortDocVersions(versions []DocVersion) {
	slices.SortFunc(versions, func(a, b DocVersion) int {
		if a.Slug == "overview" {
			return -1
		}
		if b.Slug == "overview" {
			return 1
		}
		return strings.Compare(a.Slug, b.Slug)
	})
}

// CollectTags returns deduplicated tags across doc versions in encounter order.
func CollectTags(versions []DocVersion) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, version := range versions {
		for _, tag := range version.Tags {
			if _, ok := seen[tag]; ok {
				continue
			}
			seen[tag] = struct{}{}
			out = append(out, tag)
		}
	}
	return out
}

func mapCollections(collections []DocCollection) map[string]DocCollection {
	out := make(map[string]DocCollection, len(collections))
	for _, collection := range collections {
		out[collection.Slug] = collection
	}
	return out
}

func PageKey(collection, slug string) string {
	return pageKey(collection, slug)
}

func PageKeyWithLang(collection, lang, slug string) string {
	return pageKeyWithLang(collection, lang, slug)
}

func pageKey(collection, slug string) string {
	return collection + "::" + slug
}

func pageKeyWithLang(collection, lang, slug string) string {
	return collection + ":" + lang + "::" + slug
}

func mapTOC(items []render.TOCItem) []TOCItem {
	out := make([]TOCItem, 0, len(items))
	for _, item := range items {
		out = append(out, TOCItem{Level: item.Level, Title: item.Title, Anchor: item.Anchor})
	}
	return out
}

func containsCJK(value string) bool {
	for _, r := range value {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

func resolveBlogCategory(segments []string) *BlogCategory {
	if len(segments) == 0 {
		return nil
	}
	switch segments[0] {
	case "04-infra-platform":
		return &BlogCategory{Key: "infra-cloud", Label: "Infra & Cloud"}
	case "03-observability":
		return &BlogCategory{Key: "observability", Label: "Observability"}
	case "01-id-security":
		return &BlogCategory{Key: "identity", Label: "ID & Security"}
	case "02-iac-devops":
		return &BlogCategory{Key: "iac-devops", Label: "IaC & DevOps"}
	case "05-data-ai":
		return &BlogCategory{Key: "data-ai", Label: "Data & AI"}
	case "06-workshops":
		return &BlogCategory{Key: "workshops", Label: "Workshops"}
	case "07-product-updates":
		return &BlogCategory{Key: "product-updates", Label: "Product Updates"}
	case "00-global":
		if len(segments) > 1 && segments[1] == "essays" {
			return &BlogCategory{Key: "essays", Label: "随笔&观察"}
		}
		return &BlogCategory{Key: "insight", Label: "资讯"}
	default:
		// Preserve newly added knowledge directories as categories. Known
		// domains above keep their editorial labels while unknown domains use
		// a deterministic humanized label.
		key := regexp.MustCompile(`^\d+[-_]*`).ReplaceAllString(segments[0], "")
		if key == "" {
			return nil
		}
		return &BlogCategory{Key: key, Label: humanize(key)}
	}
}
