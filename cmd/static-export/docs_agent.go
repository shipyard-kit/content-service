package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"docs.svc.plus/internal/content"
)

func writeDocPage(outDir, route string, rendered []byte, title, markdown string) error {
	routeURL := (&url.URL{Path: route + "/index.md"}).EscapedPath()
	link := fmt.Sprintf("    <link rel=\"alternate\" type=\"text/markdown\" href=\"%s\">\n", html.EscapeString(routeURL))
	link += "    <link rel=\"describedby\" type=\"text/plain\" href=\"/docs/llms.txt\">\n"
	htmlWithDiscovery := bytes.Replace(rendered, []byte("</head>"), []byte(link+"  </head>"), 1)
	dir := filepath.Join(outDir, filepath.FromSlash(strings.TrimPrefix(route, "/")))
	if err := writeArtifact(filepath.Join(dir, "index.html"), htmlWithDiscovery); err != nil {
		return err
	}
	body := strings.TrimSpace(markdown)
	if !strings.HasPrefix(body, "# ") {
		body = "# " + title + "\n\n" + body
	}
	return writeArtifact(filepath.Join(dir, "index.md"), []byte(body+"\n"))
}

func docsMarkdownIndex(baseURL string, pages map[string]string, description string) []byte {
	type sectionDef struct {
		title    string
		prefixes []string
	}
	sections := []sectionDef{
		{title: "Architecture Whitepapers", prefixes: []string{"/docs/whitepapers"}},
		{title: "XWorkmate", prefixes: []string{"/docs/xworkmate"}},
		{title: "XConnect", prefixes: []string{"/docs/xconnect"}},
		{title: "XConnect Zero", prefixes: []string{"/docs/xconnect-zero"}},
		{title: "Open Platform Solutions", prefixes: []string{"/docs/open-platform"}},
		{title: "Get Started", prefixes: []string{"/docs/get-started"}},
		{title: "Guides & Reference", prefixes: []string{"/docs/ai-collaboration-guide", "/docs/performance-optimization", "/docs/reference", "/docs/website", "/docs/design", "/docs/core-concepts", "/docs/integrations"}},
		{title: "Platform Microservices Reference", prefixes: []string{"/docs/01-console", "/docs/02-accounts", "/docs/03-rag-server", "/docs/04-postgresql"}},
	}
	grouped := make([][]string, len(sections)+1)
	for route := range pages {
		matched := false
		for idx, sec := range sections {
			for _, pref := range sec.prefixes {
				if route == pref || strings.HasPrefix(route, pref+"/") {
					grouped[idx] = append(grouped[idx], route)
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			grouped[len(sections)] = append(grouped[len(sections)], route)
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# XWorkTech Documentation\n\n> %s\n", description)
	writeSection := func(heading string, routes []string) {
		if len(routes) == 0 {
			return
		}
		slices.Sort(routes)
		fmt.Fprintf(&out, "\n## %s\n\n", heading)
		for _, route := range routes {
			address := (&url.URL{Path: route + "/index.md"}).EscapedPath()
			address = strings.NewReplacer("(", "%28", ")", "%29").Replace(address)
			title := strings.Join(strings.Fields(pages[route]), " ")
			title = strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(title)
			fmt.Fprintf(&out, "- [%s](%s%s)\n", title, baseURL, address)
		}
	}
	for idx, sec := range sections {
		writeSection(sec.title, grouped[idx])
	}
	writeSection("Documentation", grouped[len(sections)])
	return []byte(out.String())
}

func exportDocIndexes(outDir, baseURL string, collections []content.DocCollection, versions map[string]string) error {
	index := map[string]string{}
	for _, collection := range collections {
		if collection.DefaultVersionSlug != "" {
			index["/docs/"+collection.Slug] = collection.Title
		}
	}
	home := docsMarkdownIndex(baseURL, index, "Browse the public product documentation by collection.")
	if err := writeArtifact(filepath.Join(outDir, "docs", "index.md"), home); err != nil {
		return err
	}
	llms := docsMarkdownIndex(baseURL, versions, "Markdown copies of the public product documentation.")
	if err := writeArtifact(filepath.Join(outDir, "docs", "llms.txt"), llms); err != nil {
		return err
	}
	type sitemapURL struct {
		Location string `xml:"loc"`
	}
	sitemap := struct {
		XMLName xml.Name     `xml:"urlset"`
		XMLNS   string       `xml:"xmlns,attr"`
		URLs    []sitemapURL `xml:"url"`
	}{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9", URLs: []sitemapURL{{baseURL + "/docs"}}}
	for route := range versions {
		address := (&url.URL{Path: route}).EscapedPath()
		sitemap.URLs = append(sitemap.URLs, sitemapURL{baseURL + address})
	}
	slices.SortFunc(sitemap.URLs, func(a, b sitemapURL) int { return strings.Compare(a.Location, b.Location) })
	body, err := xml.MarshalIndent(sitemap, "", "  ")
	if err != nil {
		return err
	}
	return writeArtifact(filepath.Join(outDir, "docs", "sitemap.xml"), append([]byte(xml.Header), body...))
}
