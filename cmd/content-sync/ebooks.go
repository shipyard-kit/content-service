package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"docs.svc.plus/internal/content"
	"gopkg.in/yaml.v3"
)

type ebookSource struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Release    string `json:"release"`
}

type ebookRelease struct {
	Version string `json:"version"`
}

// ebookCover holds catalog-relative cover paths, e.g. "covers/<slug>-light.webp".
// They are published under /ebooks/covers/.
type ebookCover struct {
	Light string `json:"light,omitempty"`
	Dark  string `json:"dark,omitempty"`
}

type ebookItem struct {
	Slug     string      `json:"slug"`
	Title    string      `json:"title"`
	Version  string      `json:"version"`
	Readme   string      `json:"readme"`
	Download string      `json:"download"`
	SHA256   string      `json:"sha256"`
	Cover    *ebookCover `json:"cover,omitempty"`
}

type ebookCatalog struct {
	SchemaVersion int          `json:"schemaVersion"`
	Lang          string       `json:"lang,omitempty"`
	Source        ebookSource  `json:"source"`
	Release       ebookRelease `json:"release"`
	Books         []ebookItem  `json:"books"`
}

type ebooksReport struct {
	EbooksRevision string            `json:"ebooksRevision,omitempty"`
	L2Enabled      bool              `json:"l2Enabled"`
	BookCount      int               `json:"bookCount"`
	ENBookCount    int               `json:"enBookCount"`
	ChapterCount   int               `json:"chapterCount"`
	ZHChapterCount int               `json:"zhChapterCount"`
	ENChapterCount int               `json:"enChapterCount"`
	Pairs          int               `json:"pairs"`
	Assets         int               `json:"assets"`
	Books          map[string]int    `json:"chaptersByBook"`
	SkippedAssets  []string          `json:"skippedAssets,omitempty"`
	Routes         map[string]string `json:"routes"`
}

type bookYAML struct {
	Title    string   `yaml:"title"`
	Subtitle string   `yaml:"subtitle"`
	Version  string   `yaml:"version"`
	Author   string   `yaml:"author"`
	Chapters []string `yaml:"chapters"`
}

type chapterEntry struct {
	Slug   string
	Title  string
	Body   []byte
	SrcDir string
	Weight int
}

func syncEbooks(knowledgeRepo, ebooksRepo, out, baseURL string) (ebooksReport, error) {
	report := ebooksReport{
		Books:  map[string]int{},
		Routes: map[string]string{},
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return report, err
	}

	catalogRel := content.EbooksCatalogPath(knowledgeRepo, "zh", false)
	if catalogRel == "" {
		return report, nil
	}
	catalogPath := filepath.Join(knowledgeRepo, filepath.FromSlash(catalogRel))
	rawCatalog, err := os.ReadFile(catalogPath)
	if err != nil {
		if os.IsNotExist(err) {
			return report, nil
		}
		return report, fmt.Errorf("read %s: %w", catalogPath, err)
	}
	var catalog ebookCatalog
	if err := json.Unmarshal(rawCatalog, &catalog); err != nil {
		return report, fmt.Errorf("parse %s: %w", catalogPath, err)
	}

	if err := writeFile(out, "data/ebooks/catalog.json", rawCatalog); err != nil {
		return report, err
	}

	// Optional EN catalog (EN/ebooks/catalog.json).
	var enCatalog *ebookCatalog
	enBooksBySlug := map[string]ebookItem{}
	if enCatRel := content.EbooksCatalogPath(knowledgeRepo, "en", false); enCatRel != "" {
		if rawEN, readErr := os.ReadFile(filepath.Join(knowledgeRepo, filepath.FromSlash(enCatRel))); readErr == nil {
			var parsed ebookCatalog
			if err := json.Unmarshal(rawEN, &parsed); err != nil {
				return report, fmt.Errorf("parse %s: %w", enCatRel, err)
			}
			enCatalog = &parsed
			for _, item := range parsed.Books {
				enBooksBySlug[item.Slug] = item
			}
			if err := writeFile(out, "data/ebooks/catalog_en.json", rawEN); err != nil {
				return report, err
			}
		}
	}

	// Publish shared covers from knowledge/ebooks/covers/*.webp (or CN/ebooks/covers) as /ebooks/covers/*.webp.
	if coversDir := content.EbooksCoversDir(knowledgeRepo); coversDir != "" {
		if err := copyEbookCovers(coversDir, out, &report); err != nil {
			return report, err
		}
	}

	introZH := loadOptionalMarkdown(
		filepath.Join(knowledgeRepo, "CN", "ebooks", "index.md"),
		filepath.Join(knowledgeRepo, "CN", "ebooks", "README.md"),
		filepath.Join(knowledgeRepo, "ebooks", "index.md"),
		filepath.Join(knowledgeRepo, "ebooks", "README.md"),
	)
	introZH = stripDuplicateH1(introZH, "XWorkTech E-books Catalog")
	// The shelf template renders the page <h1>; demote the intro's own H1 so each
	// home keeps exactly one <h1> while the heading keeps its h1 appearance.
	introZH = demoteMarkdownH1(introZH)

	introEN := loadOptionalMarkdown(
		filepath.Join(knowledgeRepo, "EN", "ebooks", "index.md"),
		filepath.Join(knowledgeRepo, "EN", "ebooks", "README.md"),
	)
	if len(bytes.TrimSpace(introEN)) > 0 {
		introEN = stripDuplicateH1(introEN, "XWorkTech E-books Catalog")
		introEN = demoteMarkdownH1(introEN)
	} else {
		introEN = []byte(ebooksEnglishIntro)
	}

	for _, lang := range []string{"zh", "en"} {
		title := "开源电子书与工程手册"
		desc := "围绕 XWorkmate、XConnect、XConnect Zero 与 Open Platform 沉淀的开源电子书、架构白皮书与工程实战手册，支持在线阅读与 SHA-256 校验包下载。"
		body := introZH
		if lang == "en" {
			title = "Open-Source E-books"
			desc = "Open-source e-books and engineering handbooks maintained around XWorkmate, XConnect, XConnect Zero, and Open Platform, published via GitOps with online reading and SHA-256 verified Release downloads."
			body = introEN
		}
		meta := map[string]any{
			"type":        "book",
			"title":       title,
			"description": desc,
		}
		if err := writeMarkdown(out, "content/_index."+lang+".md", meta, body); err != nil {
			return report, err
		}
	}

	zhBooksRoot := ""
	enBooksRoot := ""
	if strings.TrimSpace(ebooksRepo) != "" {
		for _, candidate := range []string{
			filepath.Join(ebooksRepo, "CN", "books"),
			filepath.Join(ebooksRepo, "books"),
		} {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				zhBooksRoot = candidate
				break
			}
		}
		if candidate := filepath.Join(ebooksRepo, "EN", "books"); func() bool {
			info, err := os.Stat(candidate)
			return err == nil && info.IsDir()
		}() {
			enBooksRoot = candidate
		}
		if zhBooksRoot != "" || enBooksRoot != "" {
			report.L2Enabled = true
			if rev, err := exec.Command("git", "-C", ebooksRepo, "rev-parse", "HEAD").Output(); err == nil {
				report.EbooksRevision = strings.TrimSpace(string(rev))
			}
		}
	}

	writeBook := func(lang string, idx int, book ebookItem, booksRoot string) ([]chapterEntry, error) {
		relPrefix := "/"
		routePrefix := "/ebooks/"
		if lang == "en" {
			relPrefix = "/en/"
			routePrefix = "/ebooks/en/"
		}
		bookRoute := routePrefix + book.Slug + "/"
		report.Routes[bookRoute] = book.Title
		bookDir := ""
		if booksRoot != "" {
			candidate := filepath.Join(booksRoot, book.Slug)
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				bookDir = candidate
			}
		}

		var rootBody []byte
		if bookDir != "" {
			if readmeRaw, err := os.ReadFile(filepath.Join(bookDir, "README.md")); err == nil {
				_, body, _ := splitFrontMatter(readmeRaw)
				rootBody = body
			}
		}
		rootBody = appendBookDownloadBoxForLang(rootBody, book, lang)
		rootBody = normalizeColonFences(rootBody)
		rootBody = rewriteBookAssets(rootBody, book.Slug, bookDir, out, &report)
		rootBody = stripDuplicateH1(rootBody, book.Title)
		// Book README bodies may carry their own H1; the book template renders the
		// page <h1>, so demote the rest.
		rootBody = demoteMarkdownH1(rootBody)
		rootBody = escapeUnsafeRawHTMLOutsideCode(rootBody)

		rel := catalog.Release.Version
		commit := catalog.Source.Commit
		if lang == "en" && enCatalog != nil {
			if enCatalog.Release.Version != "" {
				rel = enCatalog.Release.Version
			}
			if enCatalog.Source.Commit != "" {
				commit = enCatalog.Source.Commit
			}
		}
		bookMeta := map[string]any{
			"type":           "book",
			"title":          book.Title,
			"description":    fmt.Sprintf("%s (%s)", book.Title, book.Version),
			"weight":         (idx + 1) * 10,
			"url":            relPrefix + book.Slug + "/",
			"translationKey": book.Slug,
			"params": map[string]any{
				"slug":     book.Slug,
				"version":  book.Version,
				"download": book.Download,
				"readme":   book.Readme,
				"sha256":   book.SHA256,
				"release":  rel,
				"commit":   commit,
			},
		}
		if book.Cover != nil {
			bookMeta["params"].(map[string]any)["cover"] = map[string]any{
				"light": book.Cover.Light,
				"dark":  book.Cover.Dark,
			}
			if cover := ebookCoverPublicURL(book.Cover.Light, baseURL); cover != "" {
				bookMeta["images"] = []string{cover}
			}
		}
		if err := writeMarkdown(out, path.Join("content", book.Slug, "_index."+lang+".md"), bookMeta, rootBody); err != nil {
			return nil, err
		}

		if bookDir == "" {
			return nil, nil
		}

		chapters := extractBookChapters(bookDir, book.Title)
		for _, ch := range chapters {
			chBody := normalizeColonFences(ch.Body)
			chBody = rewriteBookAssets(chBody, book.Slug, ch.SrcDir, out, &report)
			chBody = stripDuplicateH1(chBody, ch.Title)
			chBody = escapeHugoShortcodes(chBody)
			chBody = escapeUnsafeRawHTMLOutsideCode(chBody)
			chURL := relPrefix + book.Slug + "/" + ch.Slug + "/"
			report.Routes["/ebooks"+chURL] = ch.Title
			report.ChapterCount++
			if lang == "en" {
				report.ENChapterCount++
			} else {
				report.ZHChapterCount++
				report.Books[book.Slug]++
			}

			chMeta := map[string]any{
				"type":           "book",
				"title":          ch.Title,
				"weight":         ch.Weight,
				"url":            chURL,
				"translationKey": book.Slug + "/" + ch.Slug,
			}
			chFile := path.Join("content", book.Slug, fmt.Sprintf("ch-%03d-%s.%s.md", ch.Weight, sanitizeDocFilename(ch.Slug), lang))
			if err := writeMarkdown(out, chFile, chMeta, chBody); err != nil {
				return nil, fmt.Errorf("write ebook chapter %s: %w", chURL, err)
			}
		}
		return chapters, nil
	}

	for idx, book := range catalog.Books {
		report.BookCount++
		report.Books[book.Slug] = 0
		zhChapters, err := writeBook("zh", idx, book, zhBooksRoot)
		if err != nil {
			return report, err
		}

		enItem, hasENCatalogItem := enBooksBySlug[book.Slug]
		hasENSourceDir := false
		if enBooksRoot != "" {
			if info, statErr := os.Stat(filepath.Join(enBooksRoot, book.Slug)); statErr == nil && info.IsDir() {
				hasENSourceDir = true
			}
		}
		if hasENCatalogItem || hasENSourceDir {
			if !hasENCatalogItem {
				enItem = book
			}
			// Inherit shared metadata from ZH catalog when EN catalog omits a field.
			if enItem.Version == "" {
				enItem.Version = book.Version
			}
			if enItem.Download == "" {
				enItem.Download = book.Download
			}
			if enItem.Readme == "" {
				enItem.Readme = book.Readme
			}
			if enItem.SHA256 == "" {
				enItem.SHA256 = book.SHA256
			}
			if enItem.Cover == nil {
				enItem.Cover = book.Cover
			}
			enChapters, err := writeBook("en", idx, enItem, enBooksRoot)
			if err != nil {
				return report, err
			}
			report.ENBookCount++
			zhSlugs := map[string]bool{}
			for _, ch := range zhChapters {
				zhSlugs[ch.Slug] = true
			}
			for _, ch := range enChapters {
				if zhSlugs[ch.Slug] {
					report.Pairs++
				}
			}
		}
	}

	_ = baseURL
	return report, nil
}

// copyEbookCovers copies top-level .webp cover images from knowledge/ebooks/covers
// into <out>/static/covers, which Hugo publishes at /ebooks/covers/.
// A missing covers directory is not an error (older catalogs have no covers).
func copyEbookCovers(srcDir, out string, report *ebooksReport) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read %s: %w", srcDir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".webp") {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		if err != nil {
			return fmt.Errorf("read cover %s: %w", e.Name(), err)
		}
		if len(data) == 0 {
			report.SkippedAssets = append(report.SkippedAssets, "covers/"+e.Name()+" (empty)")
			continue
		}
		if err := writeFile(out, path.Join("static", "covers", e.Name()), data); err != nil {
			return fmt.Errorf("write cover %s: %w", e.Name(), err)
		}
		report.Assets++
	}
	return nil
}

func appendBookDownloadBox(body []byte, book ebookItem) []byte {
	return appendBookDownloadBoxForLang(body, book, "zh")
}

func appendBookDownloadBoxForLang(body []byte, book ebookItem, lang string) []byte {
	var buf bytes.Buffer
	buf.Write(bytes.TrimSpace(body))
	if lang == "en" {
		buf.WriteString("\n\n---\n\n## Download & Verification\n\n")
		if book.Version != "" {
			fmt.Fprintf(&buf, "- **Version**: `%s`\n", book.Version)
		}
		if book.Download != "" {
			fmt.Fprintf(&buf, "- **Offline bundle (ZIP)**: [Download ZIP](%s)\n", book.Download)
		}
		if book.Readme != "" {
			fmt.Fprintf(&buf, "- **Source repository**: [View README](%s)\n", book.Readme)
		}
		if book.SHA256 != "" {
			fmt.Fprintf(&buf, "- **SHA-256**: `%s`\n", book.SHA256)
		}
		buf.WriteByte('\n')
		return buf.Bytes()
	}
	buf.WriteString("\n\n---\n\n## 下载与校验\n\n")
	if book.Version != "" {
		fmt.Fprintf(&buf, "- **版本**：`%s`\n", book.Version)
	}
	if book.Download != "" {
		fmt.Fprintf(&buf, "- **离线包（ZIP）**：[下载 ZIP](%s)\n", book.Download)
	}
	if book.Readme != "" {
		fmt.Fprintf(&buf, "- **源码仓库**：[查看 README](%s)\n", book.Readme)
	}
	if book.SHA256 != "" {
		fmt.Fprintf(&buf, "- **SHA-256**：`%s`\n", book.SHA256)
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}

// extractBookChapters handles all 4 verified layouts in shipyard-kit/ebooks@922b8f22f19a
// deterministically without executing any Python build scripts.
func extractBookChapters(bookDir, fallbackTitle string) []chapterEntry {
	// Pattern 1: Structured book.yml (e.g. it-history)
	if rawYML, err := os.ReadFile(filepath.Join(bookDir, "book.yml")); err == nil {
		var cfg bookYAML
		if yaml.Unmarshal(rawYML, &cfg) == nil && len(cfg.Chapters) > 0 {
			var out []chapterEntry
			weight := 10
			for _, rel := range []string{"front/preface.md", "front/about.md"} {
				p := filepath.Join(bookDir, filepath.FromSlash(rel))
				if ch, ok := readChapterFile(p, strings.TrimSuffix(path.Base(rel), ".md"), weight); ok {
					out = append(out, ch)
					weight += 10
				}
			}
			weight = 100
			for _, chDir := range cfg.Chapters {
				p := filepath.Join(bookDir, "chapters", chDir, "chapter.md")
				if ch, ok := readChapterFile(p, chDir, weight); ok {
					out = append(out, ch)
					weight += 10
				}
			}
			weight = 900
			for _, rel := range []string{"appendix/errata.md", "appendix/gaps.md"} {
				p := filepath.Join(bookDir, filepath.FromSlash(rel))
				if ch, ok := readChapterFile(p, "appendix-"+strings.TrimSuffix(path.Base(rel), ".md"), weight); ok {
					out = append(out, ch)
					weight += 10
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	// Pattern 3: Numbered article series (e.g. indie-observer)
	if _, err := os.Stat(filepath.Join(bookDir, "book", "intro.md")); err == nil {
		var out []chapterEntry
		weight := 10
		for _, rel := range []string{"book/intro.md", "book/reading-notes.md"} {
			p := filepath.Join(bookDir, filepath.FromSlash(rel))
			if ch, ok := readChapterFile(p, strings.TrimSuffix(path.Base(rel), ".md"), weight); ok {
				out = append(out, ch)
				weight += 10
			}
		}
		var drafts []string
		srcContent := filepath.Join(bookDir, "src", "content")
		_ = filepath.WalkDir(srcContent, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if filepath.Base(p) == "article_draft.md" {
				drafts = append(drafts, p)
			}
			return nil
		})
		slices.Sort(drafts)
		weight = 100
		for _, p := range drafts {
			slug := filepath.Base(filepath.Dir(p))
			if ch, ok := readChapterFile(p, slug, weight); ok {
				out = append(out, ch)
				weight += 10
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// Pattern 2: Single compiled manuscript
	for _, rel := range []string{
		"src/book.md",
		"book-chapters.md",
		filepath.Base(bookDir) + ".md",
	} {
		p := filepath.Join(bookDir, filepath.FromSlash(rel))
		if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			_, body, _ := splitFrontMatter(raw)
			chs := splitManuscriptChapters(body, filepath.Dir(p), fallbackTitle)
			if len(chs) > 0 {
				return chs
			}
		}
	}

	// Pattern 4: sources/*.md supplemental chapters (e.g. ai-native, chuhai-first-step)
	sourcesDir := filepath.Join(bookDir, "sources")
	if entries, err := os.ReadDir(sourcesDir); err == nil {
		var out []chapterEntry
		weight := 10
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			slug := "src-" + sanitizeDocFilename(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			if ch, ok := readChapterFile(filepath.Join(sourcesDir, e.Name()), slug, weight); ok {
				out = append(out, ch)
				weight += 10
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// Pattern 5: source/*.md single manuscript (e.g. cloud-neutral-saas)
	sourceDir := filepath.Join(bookDir, "source")
	if entries, err := os.ReadDir(sourceDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			p := filepath.Join(sourceDir, e.Name())
			if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
				_, body, _ := splitFrontMatter(raw)
				if chs := splitManuscriptChapters(body, sourceDir, fallbackTitle); len(chs) > 0 {
					return chs
				}
			}
		}
	}

	// Pattern 6: Multi-volume sub-books (e.g. devops-solutions/01-iac/src/book.md)
	if entries, err := os.ReadDir(bookDir); err == nil {
		var out []chapterEntry
		weight := 10
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
				continue
			}
			for _, rel := range []string{"src/book.md", "src/manuscript.md"} {
				p := filepath.Join(bookDir, e.Name(), filepath.FromSlash(rel))
				if ch, ok := readChapterFile(p, sanitizeDocFilename(e.Name()), weight); ok {
					out = append(out, ch)
					weight += 10
					break
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// Pattern 7: Root *.md chapter files (e.g. agent-teams-9grid, google-2026-70-tips)
	if entries, err := os.ReadDir(bookDir); err == nil {
		var rootMds []string
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			lower := strings.ToLower(e.Name())
			if lower == "readme.md" || lower == "index.md" || strings.HasPrefix(lower, "fact-check") || lower == "v4-notes.md" || lower == "quickstart-plan.md" || strings.Contains(lower, "xhs") {
				continue
			}
			rootMds = append(rootMds, e.Name())
		}
		slices.Sort(rootMds)
		if len(rootMds) == 1 {
			p := filepath.Join(bookDir, rootMds[0])
			if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
				_, body, _ := splitFrontMatter(raw)
				if chs := splitManuscriptChapters(body, bookDir, fallbackTitle); len(chs) > 0 {
					return chs
				}
			}
		} else if len(rootMds) > 1 {
			var out []chapterEntry
			weight := 10
			for _, name := range rootMds {
				slug := sanitizeDocFilename(strings.TrimSuffix(name, filepath.Ext(name)))
				if ch, ok := readChapterFile(filepath.Join(bookDir, name), slug, weight); ok {
					out = append(out, ch)
					weight += 10
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	return nil
}

func readChapterFile(filePath, slug string, weight int) (chapterEntry, bool) {
	raw, err := os.ReadFile(filePath)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return chapterEntry{}, false
	}
	meta, body, _ := splitFrontMatter(raw)
	title, _ := markdownMetadata(body)
	if t, ok := meta["title"].(string); ok && strings.TrimSpace(t) != "" {
		title = strings.TrimSpace(t)
	}
	lowerTitle := strings.ToLower(strings.TrimSpace(title))
	if title == "" || lowerTitle == strings.ToLower(slug) || lowerTitle == strings.ToLower(wordSpace.ReplaceAllString(slug, " ")) {
		switch strings.ToLower(slug) {
		case "intro":
			title = "引言"
		case "reading-notes":
			title = "阅读指南"
		default:
			if title == "" {
				title = wordSpace.ReplaceAllString(slug, " ")
			}
		}
	}
	return chapterEntry{
		Slug:   slug,
		Title:  title,
		Body:   body,
		SrcDir: filepath.Dir(filePath),
		Weight: weight,
	}, true
}

func splitManuscriptChapters(body []byte, srcDir, fallbackTitle string) []chapterEntry {
	h1 := splitByHeadingLevel(body, "# ")
	parts := h1
	if len(parts) < 2 {
		h2 := splitByHeadingLevel(body, "## ")
		if len(h2) >= 2 {
			parts = h2
		}
	}
	if len(parts) == 0 {
		title, _ := markdownMetadata(body)
		if title == "" {
			title = fallbackTitle
		}
		return []chapterEntry{{
			Slug:   "ch-01",
			Title:  title,
			Body:   body,
			SrcDir: srcDir,
			Weight: 10,
		}}
	}
	out := make([]chapterEntry, 0, len(parts))
	for i, part := range parts {
		title := part.title
		if title == "" {
			title = fmt.Sprintf("第 %d 章", i+1)
		}
		out = append(out, chapterEntry{
			Slug:   fmt.Sprintf("ch-%02d", i+1),
			Title:  title,
			Body:   part.body,
			SrcDir: srcDir,
			Weight: (i + 1) * 10,
		})
	}
	return out
}

type mdSection struct {
	title string
	body  []byte
}

func splitByHeadingLevel(body []byte, prefix string) []mdSection {
	lines := bytes.Split(body, []byte("\n"))
	var sections []mdSection
	var curTitle string
	var curLines [][]byte
	inFence := false
	inColonBlock := false
	flush := func() {
		joined := bytes.TrimSpace(bytes.Join(curLines, []byte("\n")))
		if len(joined) > 0 || curTitle != "" {
			sections = append(sections, mdSection{title: curTitle, body: joined})
		}
	}
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("```")) || bytes.HasPrefix(trimmed, []byte("~~~")) {
			inFence = !inFence
		} else if !inFence && bytes.HasPrefix(trimmed, []byte(":::")) {
			if inColonBlock && len(trimmed) == 3 {
				inColonBlock = false
			} else if !inColonBlock && len(trimmed) > 3 {
				inColonBlock = true
			}
		}
		if !inFence && !inColonBlock && bytes.HasPrefix(line, []byte(prefix)) {
			if len(curLines) > 0 && (curTitle != "" || len(bytes.TrimSpace(bytes.Join(curLines, []byte("\n")))) > 80) {
				flush()
			}
			curTitle = strings.TrimSpace(strings.TrimPrefix(string(line), prefix))
			curLines = [][]byte{}
			continue
		}
		curLines = append(curLines, line)
	}
	flush()
	return sections
}

func rewriteBookAssets(body []byte, slug, srcDir, out string, report *ebooksReport) []byte {
	if srcDir == "" {
		return body
	}
	return rewriteMarkdownDestinations(body, func(dest string) string {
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
		if !isWebImageExt(ext) {
			return dest
		}
		candidate := filepath.Clean(filepath.Join(srcDir, filepath.FromSlash(u.Path)))
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			report.SkippedAssets = append(report.SkippedAssets, slug+":"+dest)
			return ""
		}
		if info.Size() > 5*1024*1024 {
			report.SkippedAssets = append(report.SkippedAssets, slug+":"+dest+" (oversized)")
			return ""
		}
		rel := sanitizeDocFilename(strings.TrimSuffix(path.Base(u.Path), ext)) + ext
		destRel := path.Join("book-assets", slug, rel)
		data, err := os.ReadFile(candidate)
		if err != nil {
			return ""
		}
		if err := writeFile(out, path.Join("static", destRel), data); err != nil {
			return ""
		}
		report.Assets++
		return "/ebooks" + escapedPath(destRel)
	})
}

func loadOptionalMarkdown(paths ...string) []byte {
	for _, p := range paths {
		if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			_, body, _ := splitFrontMatter(raw)
			return body
		}
	}
	return nil
}

func stripDuplicateH1(body []byte, title string) []byte {
	leading := bytes.TrimLeft(body, "\r\n")
	first, rest, _ := bytes.Cut(leading, []byte("\n"))
	if bytes.HasPrefix(first, []byte("# ")) && !bytes.Contains(first, []byte("{#")) {
		heading, _ := markdownMetadata(first)
		if strings.TrimSpace(heading) == strings.TrimSpace(title) {
			return bytes.TrimLeft(rest, "\r\n")
		}
	}
	return body
}

var mdDestPattern = regexp.MustCompile(`(!?\[[^\]]*\])\(([^)\s]+)(\s+"[^"]*")?\)`)

func rewriteMarkdownDestinations(body []byte, fn func(string) string) []byte {
	return mdDestPattern.ReplaceAllFunc(body, func(match []byte) []byte {
		sub := mdDestPattern.FindSubmatch(match)
		if len(sub) < 3 {
			return match
		}
		dest := string(sub[2])
		next := fn(dest)
		if next == "" && bytes.HasPrefix(sub[1], []byte("!")) {
			// Drop broken image syntax cleanly rather than emitting a 404 <img> tag.
			return []byte{}
		}
		if next == "" {
			return match
		}
		var buf bytes.Buffer
		buf.Write(sub[1])
		buf.WriteByte('(')
		buf.WriteString(next)
		if len(sub) >= 4 {
			buf.Write(sub[3])
		}
		buf.WriteByte(')')
		return buf.Bytes()
	})
}

var unsafeScriptRe = regexp.MustCompile(`(?is)<\s*/?\s*(script|iframe|object|embed)\b[^>]*>`)

// escapeHugoShortcodes neutralizes literal {{< / {{% delimiters (common in Go/Helm/HTML docs)
// so Hugo renders them literally instead of attempting to execute missing shortcodes.
func escapeHugoShortcodes(body []byte) []byte {
	body = bytes.ReplaceAll(body, []byte("{{<"), []byte("{{</*"))
	body = bytes.ReplaceAll(body, []byte(">}}"), []byte("*/>}}"))
	body = bytes.ReplaceAll(body, []byte("{{%"), []byte("{{%/*"))
	body = bytes.ReplaceAll(body, []byte("%}}"), []byte("*/%}}"))
	return body
}

func escapeUnsafeRawHTMLOutsideCode(body []byte) []byte {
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
		lines[i] = unsafeScriptRe.ReplaceAllFunc(line, func(m []byte) []byte {
			return []byte(strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(string(m)))
		})
	}
	return bytes.Join(lines, []byte("\n"))
}

// ebooksEnglishIntro is the English counterpart of knowledge/ebooks/README.md,
// used as the /ebooks/en/ intro. Its heading is an <h2 class="h1"> so the page
// keeps a single <h1> (the shelf masthead) with the same visual weight.
const ebooksEnglishIntro = "<h2 class=\"h1\">XWorkTech Open-Source E-books</h2>\n" + `
This section collects 14 open-source e-books, architecture whitepapers, and engineering handbooks that **XWorkTech (XWork Technologies LLC)** maintains around its **three core products and one open-source solution suite**. Every title supports online chapter reading and offline PDF downloads verified with SHA-256.

- **AI workspace and agent practice (XWorkmate)**: the Agent Skills engineering specification, illustrated AI Agent principles, the 9-grid multi-agent pipeline, and the AI-Native solo builder methodology.
- **Platform engineering and cloud-neutral infrastructure (Open Platform · XConnect · XConnect Zero)**: illustrated IT history, illustrated platform engineering, data infrastructure, cloud-neutral SaaS architecture, DevOps IaC/GitOps solutions, and hands-on AI observability SaaS.
- **Indie development and going global**: the compliance workflow for one-person companies, AI tool registration and subscription guides, cross-border payment routes, and practical AI workflow tips.

## License

- E-book text is licensed under **CC BY-SA 4.0** (attribution: Haitao Pan / XWork Technologies LLC), and build scripts are licensed under **MIT**; original content additionally carries the **NO CLAUDE License ("MITNC-1.0")**.
`

// ebookCoverPublicURL turns a catalog cover path such as "covers/<slug>-light.webp"
// into the absolute public URL https://xworktech.com/ebooks/covers/<slug>-light.webp.
func ebookCoverPublicURL(cover, baseURL string) string {
	cover = strings.TrimSpace(cover)
	if cover == "" {
		return ""
	}
	if strings.HasPrefix(cover, "https://") || strings.HasPrefix(cover, "http://") {
		return cover
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://xworktech.com"
	}
	cover = strings.TrimPrefix(cover, "/")
	cover = strings.TrimPrefix(cover, "ebooks/")
	return base + "/ebooks/" + cover
}

var atxH1Pattern = regexp.MustCompile("^ {0,3}#[ \\t]+(.*?)(?:[ \\t]+#+)?[ \\t]*$")

// demoteMarkdownH1 rewrites every ATX level-1 heading outside fenced code blocks
// as <h2 class="h1">…</h2>. The element is no longer an <h1>, but Bootstrap's
// .h1 class keeps the original heading appearance.
func demoteMarkdownH1(body []byte) []byte {
	lines := bytes.Split(body, []byte("\n"))
	inFence := false
	var fence byte
	for i, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') && bytes.Count(trimmed[:3], trimmed[:1]) == 3 {
			if !inFence {
				inFence, fence = true, trimmed[0]
			} else if trimmed[0] == fence {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		m := atxH1Pattern.FindSubmatch(line)
		if m == nil {
			continue
		}
		text := strings.TrimSpace(string(m[1]))
		if text == "" {
			continue
		}
		lines[i] = []byte("<h2 class=\"h1\">" + html.EscapeString(text) + "</h2>")
	}
	return bytes.Join(lines, []byte("\n"))
}
