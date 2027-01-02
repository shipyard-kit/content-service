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
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"docs.svc.plus/internal/content"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

type localized struct{ zh, en string }

func (s localized) forLang(lang string) string {
	if lang == "en" {
		return s.en
	}
	return s.zh
}

type column struct {
	key                string
	title, description localized
}

var columns = []column{
	{"00-global", localized{"全局观察", "Global Perspectives"}, localized{"围绕 XWorkmate、XConnect、XConnect Zero 与 Open Platform 的产品演进、AI 工作方式与行业观察。", "Product perspectives on XWorkmate, XConnect, XConnect Zero, Open Platform, and AI engineering."}},
	{"01-id-security", localized{"身份与安全", "Identity & Security"}, localized{"零信任身份认证、Vault 凭据治理与多云安全实践。", "Zero-trust authentication, Vault credential governance, and multi-cloud security."}},
	{"02-iac-devops", localized{"IaC 与 DevOps", "IaC & DevOps"}, localized{"Open Platform 自主部署、基础设施即代码、GitOps 与持续交付实践。", "Open Platform self-hosting, infrastructure as code, GitOps, and continuous delivery."}},
	{"03-observability", localized{"可观测性", "Observability"}, localized{"指标、日志、链路追踪与 AI 时代 SaaS 可靠性实践。", "Metrics, logs, traces, and reliability practices for AI-era SaaS."}},
	{"04-infra-platform", localized{"基础设施与平台", "Infrastructure & Platforms"}, localized{"XConnect 跨平台加速、XConnect Zero 零信任互联与云中立平台工程。", "XConnect acceleration, XConnect Zero overlay networking, and cloud-neutral platform engineering."}},
	{"05-data-ai", localized{"数据与 AI", "Data & AI"}, localized{"数据底座、多模型路由与智能体工作空间工程实践。", "Data infrastructure, multi-model routing, and agent workspace engineering."}},
	{"06-workshops", localized{"工作坊", "Workshops"}, localized{"面向自主部署与云原生工程的实战工作坊。", "Hands-on workshops for self-hosted cloud-neutral engineering."}},
	{"07-product-updates", localized{"产品动态", "Product Updates"}, localized{"围绕 XWorkmate、XConnect、AI Workspace 与 Open Platform 的产品发布、版本更新与功能动态。", "Product releases, version updates, and feature news for XWorkmate, XConnect, AI Workspace, and Open Platform."}},
}

type article struct {
	file, stem, lang, route string
	hasLangRoot             bool
	hadLangSuffix           bool
	legacySuffix            string
	explicitSlug            string
	body                    []byte
	meta                    map[string]any
}

type buildReport struct {
	Revision   string            `json:"revision"`
	Articles   map[string]int    `json:"articles"`
	Pairs      int               `json:"pairs"`
	Assets     int               `json:"assets"`
	Legacy     map[string]string `json:"legacy"`
	Pages      map[string]string `json:"pages"`
	Unresolved []string          `json:"unresolvedSourceLinks"`
}

func syncKnowledgeBlogs(repo, out string) (buildReport, error) {
	revision, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	report := buildReport{Revision: strings.TrimSpace(string(revision)), Articles: map[string]int{}, Legacy: map[string]string{}, Pages: map[string]string{}}
	if err != nil {
		return report, fmt.Errorf("read knowledge revision: %w", err)
	}
	ignoreRules := content.LoadIgnoreRules(repo)
	files := os.DirFS(repo)
	articles := map[string]*article{}
	translations := map[string]map[string]*article{}
	roots := content.ContentRoots(repo, "content")
	for _, lr := range roots {
		err = fs.WalkDir(files, lr.RelDir, func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			_, subRel, _ := content.SplitLangRoot(file)
			if (subRel == "content/website" || file == "content/website") && entry.IsDir() {
				return fs.SkipDir
			}
			if !entry.Type().IsRegular() || !strings.EqualFold(path.Ext(file), ".md") {
				return nil
			}
			if isExcludedBlogFile(file) || ignoreRules.IsExcluded(file) {
				return nil
			}
			raw, err := fs.ReadFile(files, file)
			if err != nil {
				return err
			}
			post, skip, err := readArticle(file, raw)
			if err != nil {
				return err
			}
			if skip {
				return nil
			}
			if ignoreRules.IsNoindex(file) {
				post.meta["noindex"] = true
			}
			if translations[post.stem] == nil {
				translations[post.stem] = map[string]*article{}
			}
			if previous := translations[post.stem][post.lang]; previous != nil {
				return fmt.Errorf("duplicate %s article %s and %s", post.lang, previous.file, file)
			}
			translations[post.stem][post.lang] = post
			articles[file] = post
			return nil
		})
		if err != nil {
			return report, err
		}
	}

	columnLanguages := map[string]map[string]int{}
	pageByRel := map[string]string{}
	for stem, variants := range translations {
		column, _, _ := strings.Cut(stem, "/")
		if columnLanguages[column] == nil {
			columnLanguages[column] = map[string]int{}
		}
		if len(variants) == 2 {
			report.Pairs++
		}
		for lang, post := range variants {
			// Preserve exact live URLs so zero 404s occur during CN/EN migration:
			// 1. Legacy flat content/ files keep their exact filename slug.
			// 2. CN/EN files with explicit legacy_suffix (e.g. unpaired *.zh.md) keep it.
			// 3. CN/EN files that retained a .zh/.en suffix or are paired keep .zh/.en.
			// 4. CN/EN files with explicit slug keep that slug.
			// 5. Otherwise clean stem route.
			if !post.hasLangRoot {
				_, subRel, _ := content.SplitLangRoot(post.file)
				legacySlug := strings.TrimSuffix(strings.TrimPrefix(subRel, "content/"), path.Ext(subRel))
				post.route = blogPath(legacySlug)
			} else if post.legacySuffix != "" {
				post.route = blogPath(post.stem + "." + post.legacySuffix)
			} else if post.explicitSlug != "" {
				slugDir := path.Dir(post.stem)
				if slugDir == "." {
					post.route = blogPath(post.explicitSlug)
				} else {
					post.route = blogPath(path.Join(slugDir, post.explicitSlug))
				}
			} else if post.hadLangSuffix || (lang == "en" && len(variants) == 2) {
				post.route = blogPath(post.stem + "." + lang)
			} else {
				post.route = blogPath(post.stem)
			}
			report.Articles[lang]++
			columnLanguages[column][lang]++
			report.Pages[post.file] = post.route
			pageByRel[post.file] = post.route
			_, subRel, _ := content.SplitLangRoot(post.file)
			if subRel != "" {
				if _, exists := pageByRel[subRel]; !exists || lang == "zh" {
					pageByRel[subRel] = post.route
				}
				// Also allow links targeting legacy .zh.md/.en.md names.
				subNoExt := strings.TrimSuffix(subRel, path.Ext(subRel))
				suffixed := subNoExt + "." + lang + path.Ext(subRel)
				if _, exists := pageByRel[suffixed]; !exists {
					pageByRel[suffixed] = post.route
				}
			}
		}
		if preferred := variants["zh"]; preferred != nil && blogPath(stem) != preferred.route {
			report.Legacy[blogPath(stem)] = preferred.route
		} else if preferred := variants["en"]; variants["zh"] == nil && preferred != nil && blogPath(stem) != preferred.route {
			report.Legacy[blogPath(stem)] = preferred.route
		}
	}

	dates, err := gitDates(repo)
	if err != nil {
		return report, err
	}
	if err := os.Mkdir(out, 0o755); err != nil {
		return report, fmt.Errorf("create new output directory: %w", err)
	}
	for _, lang := range []string{"zh", "en"} {
		if err := writeIndexes(out, lang, columnLanguages); err != nil {
			return report, err
		}
	}
	sync := sourceLinks{files: files, out: out, report: &report, assets: map[string]bool{}, pageByRel: pageByRel}
	for _, file := range sortedKeys(articles) {
		post := articles[file]
		if _, exists := post.meta["date"]; !exists {
			if date := dates[post.file]; date != "" {
				post.meta["date"] = date
			} else {
				return report, fmt.Errorf("%s: no publication date in source or Git history", post.file)
			}
		}
		sourceURL := knowledgeURL + "/blob/" + report.Revision + escapedPath(post.file)
		// Hugo expects the decoded filename in front matter and escapes its public permalink.
		post.meta["url"], err = url.PathUnescape(strings.TrimPrefix(post.route, "/blogs"))
		if err != nil {
			return report, err
		}
		post.meta["translationKey"] = post.stem
		resolve := func(destination string) string {
			return sync.resolve(post.file, destination)
		}
		var images []string
		for _, image := range metadataImages(post.meta) {
			if resolved := resolve(image); resolved != "" {
				images = append(images, blogImagePublicURL(resolved, ""))
			}
		}
		body := rewriteLinks(post.body, resolve)
		images = preferSpecificBlogImages(images, body)
		for i := range images {
			images[i] = blogImagePublicURL(images[i], "")
		}
		if len(images) > 0 {
			post.meta["images"] = images
		} else {
			delete(post.meta, "images")
		}
		body = stripLeadingDuplicateCoverImage(body, images)
		sourceLabel := (localized{"查看原文", "View source"}).forLang(post.lang)
		body = fmt.Appendf(body, "\n\n---\n\n[%s](%s)\n", sourceLabel, sourceURL)
		// Prefix the filename so Hugo never treats an original index.md as a leaf bundle.
		// The public URL remains the original (case-sensitive) filename via url above.
		name := path.Join("content", path.Dir(post.stem), "article-"+path.Base(post.stem)+"."+post.lang+".md")
		if err := writeMarkdown(out, name, post.meta, body); err != nil {
			return report, fmt.Errorf("%s: %w", post.file, err)
		}
	}
	license, err := fs.ReadFile(files, "LICENSE")
	if err != nil {
		return report, fmt.Errorf("read knowledge license: %w", err)
	}
	if err := writeFile(out, "static/knowledge-license.txt", license); err != nil {
		return report, err
	}
	if sync.err != nil {
		return report, sync.err
	}
	report.Assets = len(sync.assets)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return report, err
	}
	return report, os.WriteFile(filepath.Join(out, "report.json"), append(data, '\n'), 0o644)
}

var filenameDate = regexp.MustCompile(`^(20[0-9]{2})(?:-([0-9]{2})-([0-9]{2}))?[-_.]`)
var wordSpace = regexp.MustCompile(`[-_]+`)

func isExcludedBlogFile(file string) bool {
	_, subRel, _ := content.SplitLangRoot(file)
	if subRel == "" {
		subRel = file
	}
	lower := strings.ToLower(subRel)
	base := strings.ToLower(path.Base(subRel))
	stem := strings.TrimSuffix(base, ".md")
	stem = strings.TrimSuffix(stem, ".zh")
	stem = strings.TrimSuffix(stem, ".en")
	switch stem {
	case "article_draft", "wechat-draft", "xhs-draft", "sources":
		return true
	}
	if strings.Contains(stem, ".template") || strings.Contains(lower, "/sources/") {
		return true
	}
	if strings.HasSuffix(lower, "/assets/readme.md") {
		return true
	}
	// The APISIX radar stub ("captures cloud-neutral radar coverage") is longer
	// than the short-stub threshold, so exclude it by path. Other series README
	// pages, including serverless-edge-cloud/README, stay published.
	if lower == "content/04-infra-platform/apisix/readme.md" {
		return true
	}
	if base == "readme.md" && (strings.Contains(lower, "/records/") || strings.Contains(lower, "/examples/")) {
		return true
	}
	return isNonCoreSocialOrSupportFile(lower, stem)
}

// isNonCoreSocialOrSupportFile filters social-distribution copies and editorial support
// material so /blogs/ stays focused on product docs, long-form blogs and solutions.
// Note: wechat.md is intentionally NOT excluded by name, because for several series
// (for example guance series-v3) the wechat.md file is the canonical long-form article.
func isNonCoreSocialOrSupportFile(lower, stem string) bool {
	for _, seg := range strings.Split(lower, "/") {
		switch seg {
		case "xhs", "xiaohongshu", "threads", "thread", "x-threads", "tweets", "twitter":
			return true
		}
	}
	switch stem {
	case "xhs", "xiaohongshu", "xhs-draft", "x-thread", "x-threads", "thread", "threads",
		"tweet", "tweets", "twitter", "twitter-thread",
		"fact-sheet", "outline", "diagrams-readme", "notes-discrepancies", "evidence-and-followups",
		"quarterly-plan":
		return true
	}
	for _, suffix := range []string{"-xhs", "_xhs", "-xiaohongshu", "-x-thread", "-thread", "-tweet", "-template", "_template", ".template"} {
		if strings.HasSuffix(stem, suffix) {
			return true
		}
	}
	if strings.Contains(stem, "-xhs-") || strings.Contains(stem, "-x-thread-") {
		return true
	}
	return false
}

func isBlogDraftOrReserved(source map[string]any, title string) bool {
	if raw, ok := source["draft"]; ok && raw != nil {
		switch v := raw.(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if strings.EqualFold(strings.TrimSpace(v), "true") {
				return true
			}
		}
	}
	if raw, ok := source["status"]; ok && raw != nil {
		if s, ok := raw.(string); ok {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "draft", "planning", "review-draft", "research", "fact-review", "outline":
				return true
			}
		}
	}
	if strings.Contains(title, "预留案例") || strings.HasSuffix(strings.TrimSpace(title), "Reserved") {
		return true
	}
	return false
}

// isNonCoreBlogBody detects placeholder, stub and internal-only pages that are not
// product blogs, long-form articles or solutions.
func isNonCoreBlogBody(body string) bool {
	trimmed := strings.TrimSpace(body)
	if isHeadingOnlyStub(trimmed) {
		return true
	}
	if strings.Contains(trimmed, "内部，不发布") || strings.Contains(trimmed, "内部,不发布") {
		return true
	}
	if len(trimmed) < 400 {
		for _, marker := range []string{
			"[Content to be added", "[内容待补充", "captures cloud-neutral radar coverage",
			"本主题已整理为完整", "Weekly radar notes that span all domains", "是素材归档",
		} {
			if strings.Contains(trimmed, marker) {
				return true
			}
		}
	}
	return false
}

func readArticle(file string, raw []byte) (*article, bool, error) {
	rootLang, subRel, hasLangRoot := content.SplitLangRoot(file)
	stem := strings.TrimSuffix(strings.TrimPrefix(subRel, "content/"), path.Ext(subRel))
	var lang string
	hadLangSuffix := false
	for _, code := range []string{"zh", "en"} {
		if strings.HasSuffix(stem, "."+code) {
			stem = strings.TrimSuffix(stem, "."+code)
			lang = code
			hadLangSuffix = true
			break
		}
	}
	if hasLangRoot && rootLang != "" {
		lang = rootLang
	}
	source, body, err := splitFrontMatter(raw)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", file, err)
	}
	if err := validateSourceHTML(body); err != nil {
		return nil, false, fmt.Errorf("%s: %w", file, err)
	}
	title, description := markdownMetadata(body)
	if isVagueBlogTitle(title) {
		title = ""
	}
	if authored, ok := source["title"].(string); ok && strings.TrimSpace(authored) != "" {
		title = authored
	}
	if title == "" {
		title = wordSpace.ReplaceAllString(path.Base(stem), " ")
	}
	if isBlogDraftOrReserved(source, title) {
		return nil, true, nil
	}
	if isNonCoreBlogBody(string(body)) {
		return nil, true, nil
	}
	if authored, ok := source["description"].(string); ok && strings.TrimSpace(authored) != "" {
		_, description = markdownMetadata([]byte(authored))
		if description == "" {
			description = authored
		}
		description = cleanPublicSummary(description)
		if description == "" || isBoilerplateSummary(description) || isNoisyDocSummary(description) {
			_, description = markdownMetadata(body)
			description = cleanPublicSummary(description)
		}
	} else {
		description = cleanPublicSummary(description)
	}
	if lang == "" {
		if authored, ok := source["lang"].(string); ok && (authored == "zh" || authored == "en") {
			lang = authored
		}
	}
	if lang == "" {
		lang = detectLanguage(title + " " + string(body))
	}

	meta := map[string]any{"title": title, "description": description, "type": "blog", "tags": []string{}}
	for _, key := range []string{"date", "updated", "tags", "author", "authors", "images", "image", "cover", "canonical", "noindex", "entity", "doc_type"} {
		if value, ok := source[key]; ok && value != nil {
			meta[key] = value
		}
	}
	if date, ok := meta["date"].(string); ok && strings.TrimSpace(date) == "" {
		delete(meta, "date")
	}
	if _, exists := meta["date"]; !exists {
		if match := filenameDate.FindStringSubmatch(path.Base(stem)); match != nil && match[2] != "" {
			candidate := strings.Join(match[1:], "-")
			if _, err := time.Parse(time.DateOnly, candidate); err == nil {
				meta["date"] = candidate
			}
		} else if match != nil {
			// Keep a year-only filename as a year hint. Git supplies the actual day.
			meta["source_year"] = match[1]
		}
	}
	key, _, _ := strings.Cut(stem, "/")
	var directoryCategory string
	for _, col := range columns {
		if col.key == key {
			directoryCategory = col.title.forLang(lang)
			break
		}
	}
	if directoryCategory == "" {
		directoryCategory = wordSpace.ReplaceAllString(key, " ")
	}
	// The directory decides the article's primary column. Authored
	// `categories` add further column membership without moving the file,
	// so the public URL stays unchanged.
	categories := []string{directoryCategory}
	for _, extra := range authoredBlogCategories(source["categories"], lang) {
		duplicate := false
		for _, existing := range categories {
			if existing == extra {
				duplicate = true
				break
			}
		}
		if !duplicate {
			categories = append(categories, extra)
		}
	}
	meta["categories"] = categories
	// Hugo supplies the page H1 from front matter. A matching source H1
	// would otherwise appear twice in the article and in the Markdown output.
	leading := bytes.TrimLeft(body, "\r\n")
	first, rest, _ := bytes.Cut(leading, []byte("\n"))
	if bytes.HasPrefix(first, []byte("# ")) && !bytes.Contains(first, []byte("{#")) {
		if heading, _ := markdownMetadata(first); heading == title {
			body = bytes.TrimLeft(rest, "\r\n")
		}
	}
	legacySuffix := ""
	if ls, ok := source["legacy_suffix"].(string); ok {
		ls = strings.ToLower(strings.TrimSpace(ls))
		if ls == "zh" || ls == "en" {
			legacySuffix = ls
		}
	}
	explicitSlug := ""
	if s, ok := source["slug"].(string); ok {
		s = strings.Trim(strings.TrimSpace(s), "/")
		// Only honor explicit slug when it preserves a legacy language suffix
		// so existing un-suffixed blog routes are never accidentally broken.
		if strings.HasSuffix(s, ".zh") || strings.HasSuffix(s, ".en") {
			explicitSlug = s
		}
	}
	return &article{
		file:          file,
		stem:          stem,
		lang:          lang,
		hasLangRoot:   hasLangRoot,
		hadLangSuffix: hadLangSuffix,
		legacySuffix:  legacySuffix,
		explicitSlug:  explicitSlug,
		body:          body,
		meta:          meta,
	}, false, nil
}

var legacyScalar = regexp.MustCompile(`(?m)^(?:title|description|author): [^\n]+$`)

func splitFrontMatter(raw []byte) (map[string]any, []byte, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	lines := bytes.SplitAfter(raw, []byte("\n"))
	meta := map[string]any{}
	if string(bytes.TrimSpace(lines[0])) != "---" {
		return meta, raw, nil
	}
	for i, line := range lines[1:] {
		if string(bytes.TrimSpace(line)) != "---" && string(bytes.TrimSpace(line)) != "..." {
			continue
		}
		header := bytes.Join(lines[1:i+1], nil)
		if err := yaml.Unmarshal(header, &meta); err != nil {
			// Some older entries used an unquoted colon in a plain description.
			// Quote those scalar values and let YAML validate the rest.
			repaired := legacyScalar.ReplaceAllFunc(header, func(line []byte) []byte {
				key, value, _ := bytes.Cut(line, []byte(": "))
				if !bytes.Contains(value, []byte(": ")) || bytes.ContainsAny(value[:1], "'\"|>") {
					return line
				}
				quoted, _ := json.Marshal(string(value))
				return append(append(bytes.Clone(key), ": "...), quoted...)
			})
			meta = map[string]any{}
			if repairErr := yaml.Unmarshal(repaired, &meta); repairErr != nil {
				return nil, nil, err
			}
		}
		return meta, bytes.Join(lines[i+2:], nil), nil
	}
	// A Markdown horizontal rule can also start a document.
	return meta, raw, nil
}

func markdownMetadata(body []byte) (title, description string) {
	tree := goldmark.DefaultParser().Parse(text.NewReader(body))
	_ = ast.Walk(tree, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch element := node.(type) {
		case *ast.Heading:
			if element.Level == 1 && title == "" {
				title = plainMarkdown(element, body)
			}
		case *ast.Paragraph:
			if description == "" {
				paragraph := plainMarkdown(element, body)
				if paragraph != "" && element.FirstChild() != nil && element.FirstChild().Kind() != ast.KindImage && !isBoilerplateSummary(paragraph) {
					description = paragraph
				}
			}
		}
		return ast.WalkContinue, nil
	})
	if utf8.RuneCountInString(description) > 220 {
		description = string([]rune(description)[:219]) + "…"
	}
	return
}

func isVagueBlogTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "概述", "简介", "总览", "前言", "引言", "目录", "背景", "overview", "summary", "introduction", "readme", "index":
		return true
	default:
		return false
	}
}

func isBoilerplateSummary(p string) bool {
	trimmed := strings.TrimSpace(p)
	for _, prefix := range []string{"记录日期：", "记录日期:", "统一入口：", "统一流程：", "本任务是复盘", "本任务为复盘", "最后更新：", "更新日期：", "核验日期：", "title:", "description:"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// Extract link labels and formatted text without leaking Markdown destinations into summaries.
func plainMarkdown(node ast.Node, source []byte) string {
	var plain strings.Builder
	_ = ast.Walk(node, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch value := child.(type) {
		case *ast.Text:
			plain.Write(value.Value(source))
			if value.SoftLineBreak() || value.HardLineBreak() {
				plain.WriteByte(' ')
			}
		case *ast.String:
			plain.Write(value.Value)
		case *ast.AutoLink:
			plain.Write(value.Label(source))
		}
		return ast.WalkContinue, nil
	})
	return strings.Join(strings.Fields(html.UnescapeString(plain.String())), " ")
}

func detectLanguage(body string) string {
	var han, latin int
	for _, r := range body {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	if han == 0 && latin > 0 || han*5 < latin {
		return "en"
	}
	return "zh"
}

func gitDates(repo string) (map[string]string, error) {
	pathspecs := []string{}
	for _, rel := range []string{"CN/content", "EN/content", "content"} {
		if info, err := os.Stat(filepath.Join(repo, filepath.FromSlash(rel))); err == nil && info.IsDir() {
			pathspecs = append(pathspecs, rel)
		}
	}
	if len(pathspecs) == 0 {
		return map[string]string{}, nil
	}
	args := append([]string{"-C", repo, "-c", "core.quotePath=false", "log", "--diff-filter=AM", "--no-renames", "--format=%x00%aI", "--name-only", "--"}, pathspecs...)
	data, err := exec.Command("git", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("read knowledge history: %w", err)
	}
	dates := map[string]string{}
	for _, commit := range bytes.Split(data, []byte{0}) {
		lines := strings.Split(strings.TrimSpace(string(commit)), "\n")
		if len(lines) < 2 {
			continue
		}
		if _, err := time.Parse(time.RFC3339, lines[0]); err != nil {
			continue
		}
		for _, file := range lines[1:] {
			if strings.HasPrefix(file, "CN/content/") || strings.HasPrefix(file, "EN/content/") || strings.HasPrefix(file, "content/") {
				// git log visits older commits last. Prefer the earliest recorded date.
				dates[file] = lines[0]
			}
		}
	}
	return dates, nil
}

func blogPath(stem string) string {
	return "/blogs" + escapedPath(stem) + "/"
}

func escapedPath(value string) string {
	return (&url.URL{Path: "/" + value}).EscapedPath()
}

func writeIndexes(out, lang string, columnLanguages map[string]map[string]int) error {
	home := map[string]any{
		"type":              "blog",
		"title":             (localized{"工程博客", "Engineering Blog"}).forLang(lang),
		"description":       (localized{"来自 XWorkTech 的工程实践与技术观察，记录 XWorkmate、XConnect、XConnect Zero 与 Open Platform 背后的云基础设施、安全、可观测性与智能体架构。", "Engineering notes from XWorkTech covering cloud infrastructure, security, observability, and agent architecture behind XWorkmate, XConnect, XConnect Zero, and Open Platform."}).forLang(lang),
		"toc_taxonomies":    false,
		"page_width":        "full",
		"sidebar_enabled":   false,
		"page_context_menu": false,
		"layout_label":      (localized{"布局", "Layout"}).forLang(lang),
		"columns_heading":   (localized{"知识专栏", "Knowledge columns"}).forLang(lang),
		"read_article":      (localized{"阅读全文", "Read article"}).forLang(lang),
		"all_articles":      (localized{"全部文章", "All articles"}).forLang(lang),
		"latest_heading":    (localized{"最新文章", "Latest articles"}).forLang(lang),
	}
	if err := writeMarkdown(out, "content/_index."+lang+".md", home, []byte(home["description"].(string)+"\n")); err != nil {
		return err
	}
	for i, col := range columns {
		meta := map[string]any{"title": col.title.forLang(lang), "description": col.description.forLang(lang), "type": "blog", "weight": (i + 1) * 10}
		name := path.Join("content", col.key, "_index."+lang+".md")
		description := col.description.forLang(lang) + "\n"
		available := columnLanguages[col.key]
		if available[lang] == 0 {
			switch {
			case lang == "zh" && available["en"] > 0:
				description += "\n本专栏目前可[用英文阅读](/blogs/en/" + col.key + "/)。\n"
			case lang == "en" && available["zh"] > 0:
				description += "\nThis column is currently [available in Chinese](/blogs/" + col.key + "/).\n"
			}
		}
		if err := writeMarkdown(out, name, meta, []byte(description)); err != nil {
			return err
		}
	}
	if lang == "zh" {
		tagsMeta := map[string]any{
			"title":       "标签",
			"linkTitle":   "标签",
			"description": "按标签浏览 XWorkTech 工程博客文章。",
			"type":        "blog",
		}
		if err := writeMarkdown(out, "content/tags/_index.zh.md", tagsMeta, []byte("按标签浏览文章。\n")); err != nil {
			return err
		}
	} else if lang == "en" {
		tagsMeta := map[string]any{
			"title":       "Tags",
			"linkTitle":   "Tags",
			"description": "Browse XWorkTech engineering blog posts by tag.",
			"type":        "blog",
		}
		if err := writeMarkdown(out, "content/tags/_index.en.md", tagsMeta, []byte("Browse posts by tag.\n")); err != nil {
			return err
		}
	}
	return nil
}

func writeMarkdown(out, file string, meta map[string]any, body []byte) error {
	header, err := yaml.Marshal(meta)
	if err != nil {
		return err
	}
	data := append([]byte("---\n"), header...)
	data = append(data, "---\n\n"...)
	data = append(data, body...)
	return writeFile(out, file, data)
}

func writeFile(root, file string, data []byte) error {
	target := filepath.Join(root, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

// isHeadingOnlyStub reports a body that contains only Markdown headings (and blank
// lines or horizontal rules), such as the 78-byte shell
// content/00-global/news/Cloud-Neutral-Radar-Platform-Foundation-k3s.md.
// Any prose, list, table, image, link or code line keeps the article.
func isHeadingOnlyStub(body string) bool {
	headings := 0
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			return false
		}
		if t == "---" || t == "***" || t == "___" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			headings++
			continue
		}
		return false
	}
	return headings > 0
}

// blogImagePublicURL turns a site-root blog image path such as
// "/blogs/media/content/<column>/assets/cover.webp" into the absolute public URL
// https://xworktech.com/blogs/media/content/<column>/assets/cover.webp.
//
// The blogs Hugo site uses baseURL https://xworktech.com/blogs/, so a root-relative
// "/blogs/..." entry in front matter "images:" is absolutized against that base
// path and ends up as https://xworktech.com/blogs/blogs/media/... in og:image and
// twitter:image. Absolute URLs are emitted unchanged. Other values (external URLs,
// paths that do not start with /blogs/) are returned as-is.
func blogImagePublicURL(image, baseURL string) string {
	image = strings.TrimSpace(image)
	if image == "" || !strings.HasPrefix(image, "/blogs/") {
		return image
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://xworktech.com"
	}
	return base + image
}

// authoredBlogCategories reads the optional source `categories` list (or a
// single string). Column titles are localized, so an English article may name
// a column by its Chinese title or directory key; those are normalized to the
// title of the article's language. Values that name no declared column are ignored.
func authoredBlogCategories(value any, lang string) []string {
	var raw []string
	switch v := value.(type) {
	case string:
		raw = append(raw, v)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				raw = append(raw, s)
			}
		}
	case []string:
		raw = append(raw, v...)
	}
	var out []string
	for _, item := range raw {
		name := strings.TrimSpace(item)
		if name == "" {
			continue
		}
		known := false
		for _, col := range columns {
			if name == col.key || name == col.title.zh || name == col.title.en {
				name = col.title.forLang(lang)
				known = true
				break
			}
		}
		// Only declared columns add membership; other authored values keep
		// the previous behavior of not producing category pages.
		if known {
			out = append(out, name)
		}
	}
	return out
}
