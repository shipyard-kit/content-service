package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// The /docs/ sidebar is rendered by OINK from the Hugo content directory tree
// (params.ui.docs_sidebar_root: home). Historically content-sync wrote one
// top-level directory per collection, which produced 17 cluttered top-level
// entries with long SEO titles. reorganizeDocsSidebar regroups those
// directories under four pillars and gives every entry a short linkTitle.
//
// Every generated page carries an explicit `url` in its front matter, so moving
// directories only changes the sidebar tree and never a published URL. Doing it
// here (instead of in knowledge) also covers the four service mirrors
// 01-console..04-postgresql that are re-copied from upstream every day.

type docsSidebarChild struct {
	slug   string // collection slug (directory name before reorganisation)
	zh, en string // short sidebar labels
	weight int
}

type docsSidebarPillar struct {
	dir            string
	url            string
	zhTitle        string
	enTitle        string
	zhDesc, enDesc string
	weight         int
	children       []docsSidebarChild
}

var docsSidebarPillars = []docsSidebarPillar{
	{
		dir: "products", url: "/products/", weight: 20,
		zhTitle: "三个产品", enTitle: "Three Products",
		zhDesc: "XWorkTech 三个核心产品：XWorkmate、XConnect 与 XConnect Zero 的产品文档入口。",
		enDesc: "The three core XWorkTech products: XWorkmate, XConnect and XConnect Zero.",
		children: []docsSidebarChild{
			{slug: "xworkmate", zh: "XWorkmate", en: "XWorkmate", weight: 10},
			{slug: "xconnect", zh: "XConnect", en: "XConnect", weight: 20},
			{slug: "xconnect-zero", zh: "XConnect Zero", en: "XConnect Zero", weight: 30},
		},
	},
	{
		dir: "solution", url: "/solution/", weight: 30,
		zhTitle: "一套解决方案", enTitle: "One Solution",
		zhDesc: "一套解决方案：架构白皮书、性能与压测报告，以及参考资料与平台服务文档。",
		enDesc: "One solution: architecture whitepapers, performance and load-test reports, plus reference and platform service docs.",
		children: []docsSidebarChild{
			{slug: "whitepapers", zh: "架构白皮书", en: "Whitepapers", weight: 10},
			{slug: "performance-optimization", zh: "性能与压测", en: "Performance", weight: 20},
		},
	},
	{
		dir: "columns", url: "/columns/", weight: 40,
		zhTitle: "专栏 / 电子书", enTitle: "Columns & E-books",
		zhDesc: "专栏与电子书：《与 AI 协作参考指南》专栏，以及 XWorkTech 电子书目录。",
		enDesc: "Columns and e-books: the Working with AI guide column and the XWorkTech e-book catalog.",
		children: []docsSidebarChild{
			{slug: "ai-collaboration-guide", zh: "AI 协作指南", en: "AI Collaboration", weight: 10},
		},
	},
	{
		dir: "solutions", url: "/solutions/", weight: 50,
		zhTitle: "解决方案合集", enTitle: "Solution Library",
		zhDesc: "解决方案合集：Open Platform 方案系列、解决方案合集 v1.1 与 Google 2026 年 70 条实用 AI 技巧与提示词。",
		enDesc: "Solution library: the Open Platform solution series, Solutions Collection v1.1 and the Google 2026 AI tips.",
		children: []docsSidebarChild{
			{slug: "open-platform", zh: "Open Platform", en: "Open Platform", weight: 10},
		},
	},
}

// docsSidebarReferenceGroup is the folded second-level group under 一套解决方案.
const docsSidebarReferenceGroupDir = "reference-services"

var docsSidebarReferenceGroupChildren = []docsSidebarChild{
	{slug: "reference", zh: "参考资料", en: "Reference", weight: 10},
	{slug: "core-concepts", zh: "基础认知", en: "Core Concepts", weight: 20},
	{slug: "integrations", zh: "服务集成", en: "Integrations", weight: 30},
	{slug: "website", zh: "公司与合规", en: "Company & Compliance", weight: 40},
	{slug: "design", zh: "架构设计", en: "System Design", weight: 50},
	{slug: "01-console", zh: "Console", en: "Console", weight: 60},
	{slug: "02-accounts", zh: "Accounts", en: "Accounts", weight: 70},
	{slug: "03-rag-server", zh: "RAG Server", en: "RAG Server", weight: 80},
	{slug: "04-postgresql", zh: "PostgreSQL", en: "PostgreSQL", weight: 90},
}

const (
	docsSidebarHomeZHTitle = "XWorkTech 文档中心"
	docsSidebarHomeZHDesc  = "XWorkTech 文档中心：三个产品、一套解决方案、专栏 / 电子书与解决方案合集。"
	docsSidebarHomeENTitle = "XWorkTech Documentation"
)

// docsSidebarLink is a sidebar entry that points at an existing page elsewhere
// (or at /ebooks/) through manual_link without duplicating that page.
type docsSidebarLink struct {
	file       string
	url        string
	manualLink string
	zh, en     string
	zhTitle    string
	enTitle    string
	weight     int
}

var docsSidebarLinks = []docsSidebarLink{
	{
		file: "columns/ebooks-catalog", url: "/columns/ebooks/", manualLink: "https://xworktech.com/ebooks/",
		zh: "电子书目录", en: "E-book Catalog", zhTitle: "电子书目录", enTitle: "E-book Catalog", weight: 20,
	},
	{
		file: "solutions/collection-v1-1", url: "/solutions/collection-v1-1/", manualLink: "/docs/open-platform/solutions/solutions-collection-v1-1/",
		zh: "合集 v1.1", en: "Collection v1.1", zhTitle: "Open Platform 解决方案合集 v1.1", enTitle: "Open Platform Solutions Collection v1.1", weight: 20,
	},
	{
		file: "solutions/google-2026-70-ai-tips", url: "/solutions/google-2026-70-ai-tips/", manualLink: "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
		zh: "Google 70 条 AI 技巧", en: "Google 70 AI Tips", zhTitle: "Google 2026 年 70 条实用 AI 技巧与提示词", enTitle: "Google 2026: 70 Practical AI Tips and Prompts", weight: 30,
	},
}

func reorganizeDocsSidebar(out string) error {
	contentDir := filepath.Join(out, "content")
	if _, err := os.Stat(contentDir); err != nil {
		return err
	}

	// 1. Home pages: replace the legacy English "Cloud-Neutral Toolkit Documentation".
	if err := updateDocsFrontMatter(filepath.Join(contentDir, "_index.zh.md"), func(m map[string]any) {
		m["title"] = docsSidebarHomeZHTitle
		m["linkTitle"] = "文档首页"
		if d, _ := m["description"].(string); strings.TrimSpace(d) == "" || strings.Contains(d, "Cloud-Neutral Toolkit") {
			m["description"] = docsSidebarHomeZHDesc
		}
	}); err != nil {
		return err
	}
	if err := updateDocsFrontMatter(filepath.Join(contentDir, "_index.en.md"), func(m map[string]any) {
		if t, _ := m["title"].(string); strings.TrimSpace(t) == "" || strings.Contains(t, "Cloud-Neutral Toolkit") || strings.TrimSpace(t) == "Documentation" {
			m["title"] = docsSidebarHomeENTitle
		}
		m["linkTitle"] = "Docs Home"
	}); err != nil {
		return err
	}

	// 2. get-started stays at the top level as 快速入门.
	if err := labelDocsCollection(filepath.Join(contentDir, "get-started"), "快速入门", "Get Started", 10); err != nil {
		return err
	}

	// 3. Pillars and their collections.
	placed := map[string]bool{"get-started": true}
	for _, p := range docsSidebarPillars {
		if err := writeDocsSectionIndexes(contentDir, p.dir, p.url, p.zhTitle, p.enTitle, p.zhDesc, p.enDesc, p.weight); err != nil {
			return err
		}
		for _, c := range p.children {
			placed[c.slug] = true
			dst := path.Join(p.dir, c.slug)
			if err := moveDocsCollection(contentDir, c.slug, dst); err != nil {
				return err
			}
			if err := labelDocsCollection(filepath.Join(contentDir, filepath.FromSlash(dst)), c.zh, c.en, c.weight); err != nil {
				return err
			}
		}
	}

	// 4. 参考与服务 group under 一套解决方案; unknown future collections land here too
	// so the top level always stays at the four pillars.
	groupDir := path.Join("solution", docsSidebarReferenceGroupDir)
	if err := writeDocsSectionIndexes(contentDir, groupDir, "/solution/"+docsSidebarReferenceGroupDir+"/",
		"参考与服务", "Reference & Services",
		"参考与服务：参考资料、基础认知、服务集成、公司与合规、架构设计，以及 Console、Accounts、RAG Server、PostgreSQL 平台服务文档。",
		"Reference and services: reference docs, core concepts, integrations, company and compliance, system design, and the Console, Accounts, RAG Server and PostgreSQL service docs.",
		25); err != nil {
		return err
	}
	known := map[string]docsSidebarChild{}
	for _, c := range docsSidebarReferenceGroupChildren {
		known[c.slug] = c
	}
	entries, err := os.ReadDir(contentDir)
	if err != nil {
		return err
	}
	extra := 100
	for _, e := range entries {
		if !e.IsDir() || placed[e.Name()] {
			continue
		}
		switch e.Name() {
		case "products", "solution", "columns", "solutions":
			continue
		}
		slug := e.Name()
		c, ok := known[slug]
		if !ok {
			c = docsSidebarChild{slug: slug, weight: extra}
			extra += 10
		}
		dst := path.Join(groupDir, slug)
		if err := moveDocsCollection(contentDir, slug, dst); err != nil {
			return err
		}
		if err := labelDocsCollection(filepath.Join(contentDir, filepath.FromSlash(dst)), c.zh, c.en, c.weight); err != nil {
			return err
		}
	}

	// 5. Cross-link entries (ebooks catalog, solutions collection v1.1, Google tips).
	for _, l := range docsSidebarLinks {
		target := strings.TrimPrefix(l.manualLink, "https://xworktech.com")
		zhMissing := false
		if strings.HasPrefix(target, "/docs/") {
			zhMissing = !docsRouteExists(contentDir, target)
		}
		for _, lang := range []string{"zh", "en"} {
			link := l.manualLink
			if lang == "en" && strings.HasPrefix(link, "/docs/") && !strings.HasPrefix(link, "/docs/en/") {
				enTarget := "/docs/en/" + strings.TrimPrefix(link, "/docs/")
				if docsRouteExistsForLang(contentDir, enTarget, "en") {
					link = enTarget
				}
			} else if lang == "en" && link == "https://xworktech.com/ebooks/" {
				link = "https://xworktech.com/ebooks/en/"
			}
			meta := map[string]any{
				"type":        "docs",
				"manual_link": link,
				"weight":      l.weight,
			}
			var body string
			if lang == "zh" {
				meta["url"] = l.url
				meta["title"] = l.zhTitle
				meta["linkTitle"] = l.zh
				body = fmt.Sprintf("请前往 [%s](%s)。\n", l.zhTitle, link)
			} else {
				meta["title"] = l.enTitle
				meta["linkTitle"] = l.en
				body = fmt.Sprintf("See [%s](%s).\n", l.enTitle, link)
			}
			if zhMissing {
				meta["toc_hide"] = true
			}
			if err := writeDocsFrontMatter(filepath.Join(contentDir, filepath.FromSlash(l.file)+"."+lang+".md"), meta, []byte(body)); err != nil {
				return err
			}
		}
	}

	// 6. Short link titles for every remaining docs page.
	return assignDocsLinkTitles(contentDir)
}

func moveDocsCollection(contentDir, slug, dst string) error {
	src := filepath.Join(contentDir, slug)
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return nil
	}
	target := filepath.Join(contentDir, filepath.FromSlash(dst))
	if src == target {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.Rename(src, target)
}

// labelDocsCollection sets the short sidebar label and weight on a collection index,
// preserving real EN collection indexes when EN/docs/ content exists and only writing
// a lightweight English stub otherwise.
func labelDocsCollection(dir, zh, en string, weight int) error {
	zhIndex := filepath.Join(dir, "_index.zh.md")
	enIndex := filepath.Join(dir, "_index.en.md")

	zhData, zhErr := os.ReadFile(zhIndex)
	hasZH := zhErr == nil
	if zhErr != nil && !os.IsNotExist(zhErr) {
		return zhErr
	}
	enData, enErr := os.ReadFile(enIndex)
	hasEN := enErr == nil
	if enErr != nil && !os.IsNotExist(enErr) {
		return enErr
	}
	if !hasZH && !hasEN {
		return nil
	}

	if hasZH {
		meta, body, err := splitDocsFrontMatter(zhData)
		if err != nil {
			return err
		}
		if zh == "" {
			t, _ := meta["title"].(string)
			zh = shortenDocLinkTitle(t, containsHan(t))
		}
		meta["linkTitle"] = zh
		meta["weight"] = weight
		if err := writeDocsFrontMatter(zhIndex, meta, body); err != nil {
			return err
		}
	}

	if en == "" {
		if hasEN {
			if meta, _, err := splitDocsFrontMatter(enData); err == nil {
				t, _ := meta["title"].(string)
				en = shortenDocLinkTitle(t, false)
			}
		}
		if en == "" {
			en = zh
		}
	}

	if hasEN {
		meta, body, err := splitDocsFrontMatter(enData)
		if err != nil {
			return err
		}
		meta["linkTitle"] = en
		meta["weight"] = weight
		return writeDocsFrontMatter(enIndex, meta, body)
	}

	// No real EN content exists for this collection yet: emit a sidebar stub without
	// an explicit url so it lives under /docs/en/<pillar>/<col>/ and never collides with zh.
	enMeta := map[string]any{
		"type":      "docs",
		"title":     en,
		"linkTitle": en,
		"weight":    weight,
	}
	return writeDocsFrontMatter(enIndex, enMeta, []byte(en+".\n"))
}

func writeDocsSectionIndexes(contentDir, dir, url, zhTitle, enTitle, zhDesc, enDesc string, weight int) error {
	for _, lang := range []string{"zh", "en"} {
		meta := map[string]any{"type": "docs", "weight": weight}
		if lang == "zh" {
			meta["url"] = url
		}
		var body string
		if lang == "zh" {
			meta["title"] = zhTitle
			meta["linkTitle"] = zhTitle
			meta["description"] = zhDesc
			body = zhDesc + "\n"
		} else {
			meta["title"] = enTitle
			meta["linkTitle"] = enTitle
			meta["description"] = enDesc
			body = enDesc + "\n"
		}
		if err := writeDocsFrontMatter(filepath.Join(contentDir, filepath.FromSlash(dir), "_index."+lang+".md"), meta, []byte(body)); err != nil {
			return err
		}
	}
	return nil
}

// docsRouteExists reports whether a generated zh page declares the given public route.
func docsRouteExists(contentDir, route string) bool {
	return docsRouteExistsForLang(contentDir, route, "zh")
}

func docsRouteExistsForLang(contentDir, route, lang string) bool {
	want := "/" + strings.Trim(strings.TrimPrefix(route, "/docs"), "/") + "/"
	suffix := "." + lang + ".md"
	found := false
	_ = filepath.WalkDir(contentDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found || !strings.HasSuffix(p, suffix) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		meta, _, err := splitDocsFrontMatter(data)
		if err != nil {
			return nil
		}
		if u, _ := meta["url"].(string); u == want {
			found = true
		}
		return nil
	})
	return found
}

func splitDocsFrontMatter(data []byte) (map[string]any, []byte, error) {
	text := string(data)
	if !strings.HasPrefix(text, "---\n") {
		return map[string]any{}, data, nil
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, nil, fmt.Errorf("unterminated front matter")
	}
	meta := map[string]any{}
	if err := yaml.Unmarshal([]byte(rest[:end]), &meta); err != nil {
		return nil, nil, err
	}
	body := rest[end+4:]
	body = strings.TrimPrefix(body, "\n")
	return meta, []byte(body), nil
}

func writeDocsFrontMatter(file string, meta map[string]any, body []byte) error {
	header, err := yaml.Marshal(meta)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	data := append([]byte("---\n"), header...)
	data = append(data, "---\n\n"...)
	data = append(data, body...)
	return os.WriteFile(file, data, 0o644)
}

func updateDocsFrontMatter(file string, fn func(map[string]any)) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	meta, body, err := splitDocsFrontMatter(data)
	if err != nil {
		return err
	}
	fn(meta)
	return writeDocsFrontMatter(file, meta, body)
}

// assignDocsLinkTitles gives every docs page that has no linkTitle yet a short one.
// Duplicate labels are only disambiguated among real sidebar siblings: pages that
// share the same parent URL in the same language. Section index files (_index.*)
// label the parent node itself, so they never collide with their children.
func assignDocsLinkTitles(contentDir string) error {
	type page struct {
		file  string
		meta  map[string]any
		body  []byte
		url   string
		index bool
	}
	var pages []page
	err := filepath.WalkDir(contentDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		meta, body, err := splitDocsFrontMatter(data)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		u, _ := meta["url"].(string)
		pages = append(pages, page{file: p, meta: meta, body: body, url: u, index: strings.HasPrefix(filepath.Base(p), "_index.")})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].file < pages[j].file })

	siblingKey := func(pg page) string {
		lang := "zh"
		if strings.HasSuffix(pg.file, ".en.md") {
			lang = "en"
		}
		if pg.url == "" {
			return lang + "|dir:" + filepath.Dir(pg.file)
		}
		u := "/" + strings.Trim(pg.url, "/")
		if lang == "en" {
			u = strings.TrimPrefix(u, "/en")
			if u == "" {
				u = "/"
			}
		}
		return lang + "|" + path.Dir(u)
	}

	used := map[string]map[string]bool{} // sibling group -> labels
	mark := func(pg page, label string) {
		if pg.index {
			return
		}
		k := siblingKey(pg)
		if used[k] == nil {
			used[k] = map[string]bool{}
		}
		used[k][label] = true
	}
	for _, pg := range pages {
		if lt, ok := pg.meta["linkTitle"]; ok {
			mark(pg, fmt.Sprint(lt))
		}
	}
	for _, pg := range pages {
		if _, ok := pg.meta["linkTitle"]; ok {
			continue
		}
		isEN := strings.HasSuffix(pg.file, ".en.md")
		title, _ := pg.meta["title"].(string)
		zh := !isEN && containsHan(title)
		label := ""
		if v, ok := docsSidebarLinkTitleOverrides[pg.url]; ok && !isEN {
			label = v
		} else {
			label = shortenDocLinkTitle(title, zh)
		}
		if label == "" {
			label = title
		}
		k := siblingKey(pg)
		if used[k] == nil {
			used[k] = map[string]bool{}
		}
		if !pg.index && used[k][label] {
			label = disambiguateDocLinkTitle(label, title, pg.url, zh, used[k])
		}
		mark(pg, label)
		pg.meta["linkTitle"] = label
		if err := writeDocsFrontMatter(pg.file, pg.meta, pg.body); err != nil {
			return err
		}
	}
	return nil
}

// Short sidebar labels for third-level and deeper pages.
//
// The rules are deliberately generic (no per-page tables):
//  1. strip emoji, a leading date, repeated product/service prefixes
//     ("Console 控制台：", "XWorkmate：" ...) and bracketed asides;
//  2. prefer the complete phrase before the first colon / dash separator;
//  3. otherwise keep the leading clauses while they fit the budget;
//  4. only an over-long phrase without punctuation is closed at a natural
//     boundary (space, punctuation or Latin/CJK transition), never inside an
//     English word, never on a dangling connector and never with an unclosed
//     bracket.

var (
	docTitleEmojiPrefix = regexp.MustCompile(`^[\p{So}\p{Sk}\x{FE0F}\x{200D}\s]+`)
	docTitleBackticks   = regexp.MustCompile("`")
	docTitleSpaces      = regexp.MustCompile(`\s+`)
	docTitleDatePrefix  = regexp.MustCompile(`^\d{4}[-./]\d{1,2}[-./]\d{1,2}\s*[:：·—–-]?\s+`)
	docTitleDateSuffix  = regexp.MustCompile(`\s*[—–-]\s*\d{4}-\d{2}-\d{2}\s*$`)
	docTitleBracketPair = regexp.MustCompile(`《([^《》]*)》`)
	docTitleAside       = regexp.MustCompile(`\s*(?:（[^（）]*）|\([^()]*\)|【[^【】]*】|\[[^\[\]]*\])\s*`)
	docTitleLatin       = regexp.MustCompile(`[A-Za-z0-9]$`)
	docTitleLatinStart  = regexp.MustCompile(`^[A-Za-z0-9]`)
)

var docTitleStripPrefixes = []string{
	"Console 控制台：", "Accounts 身份与计费：", "RAG Server 知识检索：", "PostgreSQL 数据服务：",
	"XWorkmate DSH 发行版：", "XConnect Zero Cloud：",
	"Console 控制台:", "Accounts 身份与计费:", "RAG Server 知识检索:", "PostgreSQL 数据服务:",
}

// docTitleProductPrefixes are product names dropped when they open a title as a
// "Product：" prefix.
var docTitleProductPrefixes = []string{"XWorkmate", "XConnect Zero", "XConnect", "XWorkTech", "Open Platform", "Console", "Accounts", "RAG Server", "PostgreSQL"}

// docsSidebarLinkTitleOverrides pins short labels where the generic rule is unclear.
// Keys are the published page URLs (front matter `url`).
var docsSidebarLinkTitleOverrides = map[string]string{
	"/ai-collaboration-guide/overview/":                            "专栏导读与目录",
	"/open-platform/solutions/google-2026-70-ai-tips-and-prompts/": "Google 70 条 AI 技巧",
}

// docLabelBudget is the maximum label width (half-em units) for leaf pages.
const docLabelBudget = 30

// docLabelSoftOverrun is how far an unpunctuated CJK phrase may exceed the
// budget before it is closed; cutting CJK mid-phrase reads worse than a
// slightly longer label.
const docLabelSoftOverrun = 12

var docGenericLeads = map[string]bool{"runbook": true, "案例": true, "issue": true, "howto": true, "tldr": true, "tl;dr": true, "note": true, "draft": true, "wip": true}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// docLabelWidth approximates rendered width in half-em units: CJK = 2, others = 1.
func docLabelWidth(s string) int {
	w := 0
	for _, r := range s {
		if r > 0x2E80 {
			w += 2
		} else {
			w++
		}
	}
	return w
}

var docDanglingSuffixes = []string{"与", "和", "及", "或", "的", "之", "、", "，", ",", "：", ":", "+", "/", "&", "-", "·", "|", "→", "（", "(", "《", "【"}

// docLabelDanglingEnd reports whether a label ends with a connector or an
// unfinished token, e.g. 「总体架构与」, 「XConnect /」, "Account quota and".
func docLabelDanglingEnd(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	for _, suf := range docDanglingSuffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	words := strings.Fields(s)
	if len(words) > 0 {
		switch strings.ToLower(strings.Trim(words[len(words)-1], ".,")) {
		case "and", "or", "of", "the", "for", "to", "with", "in", "on", "a", "an", "vs", "from", "by", "at", "into", "&", "+", "/":
			return true
		}
	}
	return false
}

func docCleanLabel(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, " \t：:—–-·|，,、；;。.")
	return docTitleSpaces.ReplaceAllString(strings.TrimSpace(s), " ")
}

// docBalanceBrackets drops an unmatched opening bracket and anything after it,
// and removes stray closing brackets.
func docBalanceBrackets(s string) string {
	pairs := map[rune]rune{'）': '（', ')': '(', '》': '《', '】': '【', ']': '['}
	opens := map[rune]bool{'（': true, '(': true, '《': true, '【': true, '[': true}
	var stack []int
	runes := []rune(s)
	drop := map[int]bool{}
	for i, r := range runes {
		if opens[r] {
			stack = append(stack, i)
		} else if o, ok := pairs[r]; ok {
			if n := len(stack); n > 0 && runes[stack[n-1]] == o {
				stack = stack[:n-1]
			} else {
				drop[i] = true
			}
		}
	}
	cut := len(runes)
	if len(stack) > 0 {
		cut = stack[0]
	}
	var b strings.Builder
	for i := 0; i < cut; i++ {
		if !drop[i] {
			b.WriteRune(runes[i])
		}
	}
	return docCleanLabel(b.String())
}

// docTrimDangling removes trailing connectors.
func docTrimDangling(s string) string {
	for {
		s = docCleanLabel(s)
		if !docLabelDanglingEnd(s) {
			return s
		}
		trimmed := false
		for _, suf := range docDanglingSuffixes {
			if strings.HasSuffix(s, suf) {
				s = strings.TrimSuffix(s, suf)
				trimmed = true
				break
			}
		}
		if !trimmed {
			words := strings.Fields(s)
			if len(words) <= 1 {
				return s
			}
			s = strings.Join(words[:len(words)-1], " ")
		}
	}
}

func docStripTitleNoise(t string) string {
	t = strings.TrimSpace(t)
	t = docTitleEmojiPrefix.ReplaceAllString(t, "")
	t = docTitleBackticks.ReplaceAllString(t, "")
	t = docTitleDatePrefix.ReplaceAllString(t, "")
	for changed := true; changed; {
		changed = false
		for _, p := range docTitleStripPrefixes {
			if strings.HasPrefix(t, p) && strings.TrimSpace(strings.TrimPrefix(t, p)) != "" {
				t = strings.TrimSpace(strings.TrimPrefix(t, p))
				changed = true
			}
		}
		for _, p := range docTitleProductPrefixes {
			for _, sep := range []string{"：", ": "} {
				if strings.HasPrefix(t, p+sep) && strings.TrimSpace(strings.TrimPrefix(t, p+sep)) != "" {
					t = strings.TrimSpace(strings.TrimPrefix(t, p+sep))
					changed = true
				}
			}
		}
	}
	t = docTitleDatePrefix.ReplaceAllString(t, "")
	t = docTitleBracketPair.ReplaceAllString(t, "$1")
	// Drop bracketed asides, keeping a space between two Latin words.
	for {
		loc := docTitleAside.FindStringIndex(t)
		if loc == nil {
			break
		}
		before, after := t[:loc[0]], t[loc[1]:]
		joiner := ""
		if before != "" && after != "" {
			bl, _ := utf8.DecodeLastRuneInString(before)
			af, _ := utf8.DecodeRuneInString(after)
			if (docTitleLatin.MatchString(before) && docTitleLatinStart.MatchString(after)) ||
				(unicode.Is(unicode.Han, bl) && docTitleLatinStart.MatchString(after)) ||
				(docTitleLatin.MatchString(before) && unicode.Is(unicode.Han, af)) {
				joiner = " "
			}
		}
		t = before + joiner + after
	}
	t = docTitleDateSuffix.ReplaceAllString(t, "")
	return docCleanLabel(docBalanceBrackets(t))
}

var docLeadSeparators = []string{"：", ": ", " — ", " – ", "——", " | ", " - "}
var docClauseSeparators = []string{"、", "，", ", ", "；", "; ", " + ", " / ", " & ", " · "}

// docSplitLead splits at the first separator outside brackets.
func docSplitLead(t string, seps []string) (string, string, bool) {
	best, bestLen := -1, 0
	depth := 0
	runes := []rune(t)
	for i := range runes {
		switch runes[i] {
		case '（', '(', '《', '【', '[':
			depth++
			continue
		case '）', ')', '》', '】', ']':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		rest := string(runes[i:])
		for _, sep := range seps {
			if strings.HasPrefix(rest, sep) && (best < 0 || i < best) {
				best, bestLen = i, len([]rune(sep))
			}
		}
	}
	if best <= 0 {
		return t, "", false
	}
	return string(runes[:best]), string(runes[best+bestLen:]), true
}

func docIsLatinWordRune(r rune) bool {
	return r < 0x2E80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' || r == '/' || r == '+')
}

// docCloseAtBoundary shortens an over-long phrase at a natural boundary.
func docCloseAtBoundary(s string, budget int) string {
	if docLabelWidth(s) <= budget {
		return s
	}
	runes := []rune(s)
	w := 0
	cut := 0
	for i, r := range runes {
		rw := 1
		if r > 0x2E80 {
			rw = 2
		}
		if w+rw > budget {
			break
		}
		w += rw
		cut = i + 1
	}
	if cut <= 0 || cut >= len(runes) {
		return s
	}
	best := -1
	for i := cut; i > 0; i-- {
		prev, next := runes[i-1], runes[i]
		if unicode.IsSpace(prev) || strings.ContainsRune("、，,；;：:。", prev) ||
			unicode.IsSpace(next) || strings.ContainsRune("、，,；;：:。", next) {
			best = i
			break
		}
	}
	if best > 0 && docLabelWidth(strings.TrimSpace(string(runes[:best]))) >= budget/2 {
		cut = best
		// "…面板去 Mock 化": a trailing 去 belongs to the following Latin word.
		trimmed := []rune(strings.TrimSpace(string(runes[:cut])))
		if len(trimmed) > 0 && trimmed[len(trimmed)-1] == '去' {
			end := cut
			for end < len(runes) && (unicode.IsSpace(runes[end]) || docIsLatinWordRune(runes[end])) {
				end++
			}
			if docLabelWidth(string(runes[:end])) <= budget+docLabelSoftOverrun {
				cut = end
			}
		}
	} else if docIsLatinWordRune(runes[cut-1]) || docIsLatinWordRune(runes[cut]) {
		// Latin text: close at the start of the word that crosses the budget.
		for cut > 0 && docIsLatinWordRune(runes[cut-1]) && (cut >= len(runes) || docIsLatinWordRune(runes[cut]) || unicode.Is(unicode.Han, runes[cut])) {
			cut--
		}
		if cut > 0 && docLabelWidth(strings.TrimSpace(string(runes[:cut]))) < budget/2 {
			return s
		}
	} else {
		// Unpunctuated CJK has no reliable word boundary, so keep the
		// complete phrase rather than cutting it mid-phrase. Only very long
		// titles are closed, at a Latin/CJK transition when one is near.
		if docLabelWidth(s) <= budget+docLabelSoftOverrun || !containsHan(s) {
			return s
		}
		limit := cut
		for limit < len(runes) && docLabelWidth(string(runes[:limit+1])) <= budget+docLabelSoftOverrun {
			limit++
		}
		next := -1
		for i := cut; i < limit; i++ {
			if unicode.Is(unicode.Han, runes[i-1]) != unicode.Is(unicode.Han, runes[i]) {
				next = i
				break
			}
		}
		if next < 0 {
			return s
		}
		cut = next
	}
	if cut <= 0 {
		cut = 1
	}
	return docTrimDangling(docBalanceBrackets(string(runes[:cut])))
}

// shortenDocLinkTitle derives a concise sidebar label from a full SEO title.
func shortenDocLinkTitle(title string, zh bool) string {
	// Drop invisible BOM / zero-width characters and a leading ✅ before any other rule.
	title = strings.TrimLeft(title, "\uFEFF\u200B \t\r\n")
	for strings.HasPrefix(title, "✅") {
		title = strings.TrimLeft(strings.TrimPrefix(title, "✅"), "\uFEFF\u200B\uFE0F \t")
	}
	t := docStripTitleNoise(title)
	// A service prefix ("RAG Server 知识检索：") may have hidden the ✅ marker.
	t = strings.TrimLeft(t, "\uFEFF\u200B \t")
	for strings.HasPrefix(t, "✅") {
		t = strings.TrimLeft(strings.TrimPrefix(t, "✅"), "\uFEFF\u200B\uFE0F \t")
	}
	if t == "" {
		t = docCleanLabel(title)
	}
	budget := docLabelBudget
	if !zh && !containsHan(t) {
		budget = docLabelBudget + 6
	}

	if lead, rest, ok := docSplitLead(t, docLeadSeparators); ok {
		lead = docCleanLabel(lead)
		rest = docCleanLabel(rest)
		switch {
		case rest != "" && (docLabelWidth(lead) < 5 || docGenericLeads[strings.ToLower(lead)]) && docLabelWidth(rest) > docLabelWidth(lead):
			// e.g. "P0a：Observability ...", "案例：...": the lead alone says nothing.
			t = rest
		case docLabelWidth(lead) >= 4:
			t = lead
		}
		if l2, _, ok2 := docSplitLead(t, docLeadSeparators); ok2 && docLabelWidth(docCleanLabel(l2)) >= 4 {
			t = docCleanLabel(l2)
		}
	}

	if docLabelWidth(t) > budget {
		if first, _, ok := docSplitLead(t, docClauseSeparators); ok {
			first = docCleanLabel(first)
			if docLabelWidth(first) >= 12 {
				t = first
			}
		}
	}
	t = docCloseAtBoundary(t, budget)
	t = docTrimDangling(docBalanceBrackets(t))
	if t == "" {
		return docCleanLabel(title)
	}
	return t
}

var (
	docSlugSeparators = regexp.MustCompile(`[-_]+`)
	docSlugDatePrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-?`)
)

var docShortSuffixWords = map[string][2]string{
	"overview": {"总览", "Overview"}, "readme": {"总览", "README"}, "index": {"索引", "Index"},
	"quickstart": {"快速开始", "Quickstart"}, "docs": {"文档索引", "Docs"}, "guides": {"指南", "Guides"},
	"guide": {"指南", "Guide"}, "howto": {"操作指南", "How-to"}, "runbook": {"运行手册", "Runbook"},
	"usage": {"使用", "Usage"}, "plan": {"规划", "Plan"}, "zh": {"中文", "ZH"}, "en": {"英文", "EN"},
	"issue": {"问题", "Issue"}, "design": {"设计", "Design"}, "architecture": {"架构", "Architecture"},
}

func docShortenSuffix(s string, zh bool) string {
	s = strings.TrimSpace(s)
	if v, ok := docShortSuffixWords[strings.ToLower(s)]; ok {
		if zh {
			return v[0]
		}
		return v[1]
	}
	return s
}

// docDisambiguationSuffixes returns short semantic suffix candidates for a page,
// never the full long slug.
func docDisambiguationSuffixes(title, url string, zh bool) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || docLabelWidth(s) > 14 || strings.Contains(s, "/") {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, m := range regexp.MustCompile(`[（(]([^（）()]*)[）)]`).FindAllStringSubmatch(title, -1) {
		inner := strings.TrimSpace(m[1])
		if inner != "" && docLabelWidth(inner) <= 12 && !strings.ContainsAny(inner, "，,、；; ") {
			add(inner)
		}
	}
	parts := strings.Split(strings.Trim(url, "/"), "/")
	if len(parts) == 0 {
		return out
	}
	slug := docSlugDatePrefix.ReplaceAllString(parts[len(parts)-1], "")
	segs := docSlugSeparators.Split(slug, -1)
	for _, s := range segs {
		switch strings.ToLower(s) {
		case "ios", "android", "linux", "macos", "windows", "loongarch":
			add(s)
		}
	}
	for i := len(segs) - 1; i >= 0; i-- {
		if len(segs[i]) >= 3 {
			add(docShortenSuffix(segs[i], zh))
			break
		}
	}
	if len(parts) >= 3 {
		add(docShortenSuffix(parts[len(parts)-2], zh))
	}
	return out
}

// disambiguateDocLinkTitle resolves a duplicate sidebar label with a short
// semantic suffix, falling back to a short ordinal.
func disambiguateDocLinkTitle(label, title, url string, zh bool, used map[string]bool) string {
	for _, s := range docDisambiguationSuffixes(title, url, zh) {
		if strings.EqualFold(s, label) {
			continue
		}
		cand := label + " (" + s + ")"
		if zh {
			cand = label + "（" + s + "）"
		}
		if !used[cand] {
			return cand
		}
	}
	for n := 2; n < 100; n++ {
		cand := fmt.Sprintf("%s（%d）", label, n)
		if !zh {
			cand = fmt.Sprintf("%s (%d)", label, n)
		}
		if !used[cand] {
			return cand
		}
	}
	return label
}
