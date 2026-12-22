package pages

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
	"time"

	"docs.svc.plus/internal/content"
)

type publicDocsTemplateData struct {
	Title             string
	Description       string
	CanonicalURL      string
	GeneratedAt       string
	Eyebrow           string
	Heading           string
	Subheading        string
	IntroHTML         template.HTML
	ArticleHTML       template.HTML
	Collections       []content.DocCollection
	Navigation        content.DocsNavigation
	Breadcrumbs       []content.Crumb
	TOC               []content.TOCItem
	CurrentCollection string
	CurrentPath       string
	JSONLD            template.JS
}

var publicDocsTemplate = template.Must(template.New("public-docs").Parse(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>{{ .Title }}</title>
    <meta name="description" content="{{ .Description }}">
    <link rel="canonical" href="{{ .CanonicalURL }}">
    {{ if .JSONLD }}<script type="application/ld+json">{{ .JSONLD }}</script>{{ end }}
    <style>
      :root {
        color-scheme: light;
        --bg: #f5f7f4;
        --panel: rgba(255,255,255,0.92);
        --border: rgba(14,24,19,0.10);
        --text: #14211a;
        --muted: #536258;
        --accent: #1f7a4f;
        --accent-soft: rgba(31,122,79,0.10);
        --shadow: 0 20px 48px rgba(9, 19, 13, 0.08);
      }
      * { box-sizing: border-box; }
      body {
        margin: 0;
        font-family: ui-serif, Georgia, Cambria, "Times New Roman", Times, serif;
        background:
          radial-gradient(circle at top left, rgba(166, 214, 190, 0.28), transparent 28rem),
          linear-gradient(180deg, #f9fbf8 0%, var(--bg) 100%);
        color: var(--text);
      }
      a { color: var(--accent); text-decoration: none; }
      a:hover { text-decoration: underline; }
      .shell { max-width: 1200px; margin: 0 auto; padding: 1.5rem 1.25rem 4rem; }
      .topbar {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        justify-content: space-between;
        gap: 1rem;
        margin-bottom: 1.25rem;
        padding: 0.85rem 1.25rem;
        background: var(--panel);
        border: 1px solid var(--border);
        border-radius: 1rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
      }
      .brand {
        font-weight: 700;
        letter-spacing: -0.02em;
        color: var(--text);
      }
      .topnav {
        display: flex;
        flex-wrap: wrap;
        gap: 1rem;
        font-size: 0.92rem;
      }
      .topnav a.active {
        font-weight: 700;
        text-decoration: underline;
      }
      .hero, .panel {
        background: var(--panel);
        border: 1px solid var(--border);
        border-radius: 1.25rem;
        box-shadow: var(--shadow);
      }
      .hero { padding: 2rem; margin-bottom: 1.5rem; }
      .eyebrow {
        margin: 0 0 0.75rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.75rem;
        font-weight: 700;
        letter-spacing: 0.18em;
        text-transform: uppercase;
        color: var(--muted);
      }
      h1 {
        margin: 0;
        font-size: clamp(2rem, 5vw, 3.5rem);
        line-height: 1;
        letter-spacing: -0.05em;
      }
      .subheading {
        margin: 1rem 0 0;
        max-width: 54rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 1rem;
        line-height: 1.7;
        color: var(--muted);
      }
      .content {
        display: grid;
        gap: 1.5rem;
      }
      .home-grid {
        display: grid;
        gap: 1rem;
        grid-template-columns: repeat(auto-fit, minmax(16rem, 1fr));
      }
      .card {
        display: block;
        padding: 1.1rem 1.2rem;
        border: 1px solid var(--border);
        border-radius: 1rem;
        background: rgba(255,255,255,0.92);
      }
      .card:hover {
        border-color: rgba(31,122,79,0.28);
        background: #fff;
      }
      .card h2, .card h3 {
        margin: 0 0 0.45rem;
        font-size: 1.1rem;
        line-height: 1.35;
      }
      .card p, .meta, .breadcrumbs {
        margin: 0;
        font-family: ui-sans-serif, system-ui, sans-serif;
        color: var(--muted);
      }
      .layout {
        display: grid;
        gap: 1.5rem;
        grid-template-columns: minmax(0, 1fr);
      }
      .layout article,
      .layout aside {
        min-width: 0;
      }
      .panel { padding: 1.5rem; }
      .breadcrumbs {
        display: flex;
        flex-wrap: wrap;
        gap: 0.6rem;
        font-size: 0.9rem;
        margin-bottom: 1rem;
      }
      .breadcrumbs span::after {
        content: "›";
        margin-left: 0.6rem;
        color: rgba(83,98,88,0.5);
      }
      .breadcrumbs span:last-child::after {
        content: "";
        margin: 0;
      }
      .prose {
        font-size: 1rem;
        line-height: 1.8;
      }
      .prose h1, .prose h2, .prose h3 {
        line-height: 1.2;
        letter-spacing: -0.04em;
      }
      .prose img { max-width: 100%; border-radius: 0.9rem; }
      .prose pre {
        overflow: auto;
        padding: 1rem;
        border-radius: 1rem;
        background: #0f1f18;
        color: #edf7f0;
      }
      .prose code {
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      }
      .sidebar-title {
        margin: 0 0 0.9rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.78rem;
        font-weight: 700;
        letter-spacing: 0.14em;
        text-transform: uppercase;
        color: var(--muted);
      }
      .toc, .collection-list, .nav-sections {
        display: grid;
        gap: 0.6rem;
      }
      .toc a, .collection-list a, .nav-item {
        display: block;
        padding: 0.7rem 0.85rem;
        border-radius: 0.85rem;
        background: rgba(31,122,79,0.05);
        font-family: ui-sans-serif, system-ui, sans-serif;
        color: var(--text);
      }
      .toc a:hover, .collection-list a:hover, .nav-item:hover {
        background: var(--accent-soft);
        text-decoration: none;
      }
      .collection-list a.active, .nav-item.active {
        background: var(--accent-soft);
        border: 1px solid rgba(31,122,79,0.18);
      }
      .nav-section {
        display: grid;
        gap: 0.45rem;
        padding-left: 0.9rem;
        border-left: 1px solid rgba(20, 33, 26, 0.08);
      }
      .nav-section + .nav-section {
        margin-top: 1.2rem;
      }
      .nav-section-title {
        margin: 0 0 0.2rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.82rem;
        font-weight: 700;
        color: var(--text);
      }
      footer {
        margin-top: 1.5rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.9rem;
        color: var(--muted);
      }
      @media (min-width: 980px) {
        .layout {
          grid-template-columns: minmax(0, 1fr) 18rem;
        }
      }
    </style>
  </head>
  <body>
    <div class="shell">
      <header class="topbar">
        <a class="brand" href="https://xworktech.com/">XWorkTech</a>
        <nav class="topnav" aria-label="Primary">
          <a href="https://xworktech.com/">Home</a>
          <a href="/docs/" class="active">Docs</a>
          <a href="/blogs/">Blog</a>
          <a href="/ebooks/">E-books</a>
          <a href="https://console.svc.plus/panel">Console</a>
        </nav>
      </header>
      <section class="hero">
        <p class="eyebrow">{{ .Eyebrow }}</p>
        <h1>{{ .Heading }}</h1>
        <p class="subheading">{{ .Subheading }}</p>
      </section>
      {{ if .ArticleHTML }}
      <div class="layout">
        <article class="panel">
          {{ if .Breadcrumbs }}
          <nav class="breadcrumbs" aria-label="Breadcrumb">
            {{ range .Breadcrumbs }}
            <span><a href="{{ .Href }}">{{ .Label }}</a></span>
            {{ end }}
          </nav>
          {{ end }}
          <div class="prose">{{ .ArticleHTML }}</div>
        </article>
        <aside class="panel">
          {{ if .TOC }}
          <p class="sidebar-title">On this page</p>
          <nav class="toc">
            {{ range .TOC }}
            <a href="#{{ .Anchor }}">{{ .Title }}</a>
            {{ end }}
          </nav>
          {{ end }}
          {{ if .Navigation.Sections }}
          <p class="sidebar-title" style="margin-top: 1.25rem;">Browse docs</p>
          <nav class="nav-sections">
            {{ range .Navigation.Sections }}
            <section class="nav-section">
              <p class="nav-section-title">{{ .Title }}</p>
              {{ range .Items }}
              <a href="{{ .Href }}" class="nav-item{{ if eq $.CurrentPath .Href }} active{{ end }}">{{ .Title }}</a>
              {{ end }}
            </section>
            {{ end }}
          </nav>
          {{ else if .Collections }}
          <p class="sidebar-title" style="margin-top: 1.25rem;">Collections</p>
          <nav class="collection-list">
            {{ range .Collections }}
            <a href="/docs/{{ .Slug }}/{{ .DefaultVersionSlug }}" class="{{ if eq $.CurrentCollection .Slug }}active{{ end }}">{{ .Title }}</a>
            {{ end }}
          </nav>
          {{ end }}
        </aside>
      </div>
      {{ else }}
      <section class="panel">
        {{ if .IntroHTML }}
        <div class="prose">{{ .IntroHTML }}</div>
        {{ end }}
      </section>
      <section class="panel">
        {{ if .Navigation.Sections }}
        <p class="sidebar-title">Browse docs</p>
        <div class="home-grid">
          {{ range .Navigation.Sections }}
          <section class="card">
            <h2>{{ .Title }}</h2>
            <div class="nav-sections">
              <div class="nav-section" style="border-left: none; padding-left: 0;">
                {{ range .Items }}
                <a href="{{ .Href }}" class="nav-item">{{ .Title }}</a>
                {{ end }}
              </div>
            </div>
          </section>
          {{ end }}
        </div>
        {{ else }}
        <p class="sidebar-title">Browse collections</p>
        <div class="home-grid">
          {{ range .Collections }}
          <a class="card" href="/docs/{{ .Slug }}/{{ .DefaultVersionSlug }}">
            <h2>{{ .Title }}</h2>
            <p>{{ .Description }}</p>
            <p class="meta" style="margin-top: 0.85rem;">{{ len .Versions }} article(s)</p>
          </a>
          {{ end }}
        </div>
        {{ end }}
      </section>
      {{ end }}
      <footer>XWorkTech Documentation · Generated {{ .GeneratedAt }}</footer>
    </div>
  </body>
</html>`))

func RenderPublicDocsHome(snapshot *content.Snapshot, baseURL, lang string) ([]byte, error) {
	home := content.DocsHome{Title: "Documentation"}
	if snapshot != nil {
		if h, ok := snapshot.DocsHomeByLang[lang]; ok {
			home = h
		} else if h, ok := snapshot.DocsHomeByLang["default"]; ok {
			home = h
		}
	}
	canonical := strings.TrimRight(baseURL, "/") + "/docs"
	var collections []content.DocCollection
	if snapshot != nil {
		collections = filterCollectionsByLang(snapshot.Collections, lang)
	}
	return executePublicDocsTemplate(publicDocsTemplateData{
		Title:        home.Title + " | XWorkTech Docs",
		Description:  home.Description,
		CanonicalURL: canonical,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Eyebrow:      "XWorkTech Docs",
		Heading:      home.Title,
		Subheading:   home.Description,
		IntroHTML:    template.HTML(home.HTML),
		Collections:  collections,
		Navigation:   pickDocsNavigation(snapshot, lang),
		CurrentPath:  "/docs",
		JSONLD: marshalJSONLD(map[string]any{
			"@context":    "https://schema.org",
			"@type":       "CollectionPage",
			"name":        home.Title,
			"description": home.Description,
			"url":         canonical,
		}),
	})
}

func RenderPublicDocPage(snapshot *content.Snapshot, page content.DocPage, baseURL, lang string) ([]byte, error) {
	path := "/docs/" + page.Collection.Slug + "/" + page.Version.Slug
	canonical := strings.TrimRight(baseURL, "/") + path
	var collections []content.DocCollection
	if snapshot != nil {
		collections = filterCollectionsByLang(snapshot.Collections, lang)
	}
	ld := map[string]any{
		"@context":    "https://schema.org",
		"@type":       "TechArticle",
		"headline":    page.Version.Title,
		"description": page.Version.Description,
		"url":         canonical,
		"publisher": map[string]any{
			"@type": "Organization",
			"name":  "XWorkTech",
		},
	}
	if page.Version.UpdatedAt != "" {
		ld["dateModified"] = page.Version.UpdatedAt
	}
	return executePublicDocsTemplate(publicDocsTemplateData{
		Title:             page.Version.Title + " | XWorkTech Docs",
		Description:       page.Version.Description,
		CanonicalURL:      canonical,
		GeneratedAt:       time.Now().UTC().Format(time.RFC3339),
		Eyebrow:           "XWorkTech Docs",
		Heading:           page.Version.Title,
		Subheading:        page.Version.Description,
		ArticleHTML:       template.HTML(page.Version.HTML),
		Collections:       collections,
		Navigation:        pickDocsNavigation(snapshot, lang),
		Breadcrumbs:       page.Breadcrumbs,
		TOC:               page.Version.TOC,
		CurrentCollection: page.Collection.Slug,
		CurrentPath:       path,
		JSONLD:            marshalJSONLD(ld),
	})
}

func executePublicDocsTemplate(data publicDocsTemplateData) ([]byte, error) {
	var buf bytes.Buffer
	if err := publicDocsTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func marshalJSONLD(value any) template.JS {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return template.JS(raw)
}

func pickDocsNavigation(snapshot *content.Snapshot, lang string) content.DocsNavigation {
	if snapshot == nil {
		return content.DocsNavigation{}
	}
	if lang != "" && lang != "default" {
		if nav, ok := snapshot.DocsNavigationByLang[lang]; ok {
			return nav
		}
	}
	if nav, ok := snapshot.DocsNavigationByLang["default"]; ok {
		return nav
	}
	return content.DocsNavigation{}
}

func filterCollectionsByLang(collections []content.DocCollection, lang string) []content.DocCollection {
	if lang == "" || lang == "default" {
		return collections
	}

	filtered := make([]content.DocCollection, 0, len(collections))
	for _, collection := range collections {
		bySlug := make(map[string]content.DocVersion)
		order := make([]string, 0, len(collection.Versions))
		for _, version := range collection.Versions {
			if version.Language != "" && version.Language != lang {
				continue
			}
			if _, exists := bySlug[version.Slug]; !exists {
				order = append(order, version.Slug)
			}
			if existing, exists := bySlug[version.Slug]; exists && existing.Language == lang {
				continue
			}
			bySlug[version.Slug] = version
		}
		if len(bySlug) == 0 {
			filtered = append(filtered, collection)
			continue
		}
		versions := make([]content.DocVersion, 0, len(order))
		for _, slug := range order {
			versions = append(versions, bySlug[slug])
		}
		next := collection
		next.Versions = versions
		next.Tags = collectCollectionTags(versions)
		for _, version := range versions {
			if version.Slug == collection.DefaultVersionSlug {
				filtered = append(filtered, next)
				goto nextCollection
			}
		}
		next.DefaultVersionSlug = versions[0].Slug
		filtered = append(filtered, next)
	nextCollection:
	}
	return filtered
}

func collectCollectionTags(versions []content.DocVersion) []string {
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
