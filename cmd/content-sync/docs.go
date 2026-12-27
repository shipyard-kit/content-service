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
		// Collection cards on /docs/ use curated Chinese product summaries so upstream
		// service READMEs (re-copied daily by sync-service-docs.sh) cannot leak template text.
		if summary, ok := docsCollectionSummaries[col.Slug]; ok {
			colMeta["description"] = summary
		}
		if desc, _ := colMeta["description"].(string); isNoisyDocSummary(desc) {
			colMeta["description"] = ""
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
			// Internal repository metadata files stay reachable but are marked
			// noindex and dropped from the sitemap.
			if isInternalDocMetaPage(preferred.Slug, ver.Slug) {
				meta["noindex"] = true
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

// docsCollectionSummaries holds reader-facing Chinese summaries for the /docs/ collection cards.
// They are defined here (not in knowledge/docs/01-console..04-postgresql) because those four
// directories are cleared and re-copied from the upstream service repositories every day.
var docsCollectionSummaries = map[string]string{
	"get-started":              "从这里开始了解 XWorkTech 三个核心产品（XWorkmate、XConnect、XConnect Zero）与 Open Platform 开源解决方案的文档入口与阅读路径。",
	"core-concepts":            "XWorkTech 文档的基础认知：围绕 XWorkmate、XConnect、XConnect Zero 与 Open Platform 的信息架构、双语组织与发布流程。",
	"integrations":             "XWorkmate、XConnect、XConnect Zero 与 Open Platform 相关服务的集成总览、服务文档接入与同步链路说明。",
	"01-console":               "Console 控制台：XWorkTech 产品的统一 Web 控制台，涵盖用户中心、订阅与订单、下载入口、管理后台及部署运维。",
	"02-accounts":              "Accounts 身份与计费服务：统一账号、登录认证、订阅套餐与配额、Stripe 计费结算及事务邮件的接口与运维文档。",
	"03-rag-server":            "RAG Server 知识检索服务：知识库接入、文档索引、检索增强生成（RAG）接口、鉴权配置与部署运维指南。",
	"04-postgresql":            "PostgreSQL 托管数据服务：数据库架构、部署与迁移、备份恢复、性能基准、安全策略与运维手册。",
	"design":                   "AI Workspace 顶层架构与远景设计系列，以及 Console 内容服务、平台操作中心等架构设计文档。",
	"ai-collaboration-guide":   "《与 AI 协作参考指南》专栏：从 Chat 到 Specialist 的六大角色体系，以及商业闭源与开放权重模型的混合智能路由实践。",
	"performance-optimization": "性能与验收：边缘反向代理、内存与日志优化、免费代理上传验收及全链路 k6 压测的分析报告与实测记录。",
	"reference":                "参考资料：云中立 SaaS、平台工程与多云架构白皮书，以及 Proxy Server 部署形态、内容规范与覆盖矩阵。",
	"website":                  "公司与合规：XWork Technologies LLC 公司主页、XWorkmate、XConnect、XConnect Zero 产品矩阵与第三方合规审核规范。",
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
	if strings.Contains(d, "docs.svc.plus") {
		return true
	}
	if strings.HasPrefix(d, "|") || strings.Count(d, "|") >= 3 {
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
