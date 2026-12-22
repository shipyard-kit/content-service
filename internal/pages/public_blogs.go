package pages

import (
	"bytes"
	"html/template"
	"strings"
	"time"

	"docs.svc.plus/internal/content"
)

type publicBlogsTemplateData struct {
	Title        string
	Description  string
	CanonicalURL string
	GeneratedAt  string
	Eyebrow      string
	Heading      string
	Subheading   string
	IsPost       bool
	Post         content.BlogPost
	ArticleHTML  template.HTML
	Posts        []content.BlogPost
	Categories   []content.BlogCategory
	JSONLD       template.JS
}

var publicBlogsTemplate = template.Must(template.New("public-blogs").Parse(`<!doctype html>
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
        font-size: clamp(2rem, 5vw, 3.25rem);
        line-height: 1.05;
        letter-spacing: -0.04em;
      }
      .subheading {
        margin: 1rem 0 0;
        max-width: 54rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 1rem;
        line-height: 1.7;
        color: var(--muted);
      }
      .meta-row {
        display: flex;
        flex-wrap: wrap;
        gap: 0.75rem;
        margin-top: 0.9rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.88rem;
        color: var(--muted);
      }
      .badge {
        display: inline-block;
        padding: 0.2rem 0.55rem;
        border-radius: 999px;
        background: var(--accent-soft);
        color: var(--accent);
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.78rem;
        font-weight: 600;
      }
      .post-grid {
        display: grid;
        gap: 1rem;
        grid-template-columns: repeat(auto-fit, minmax(18rem, 1fr));
      }
      .card {
        display: flex;
        flex-direction: column;
        justify-content: space-between;
        padding: 1.2rem;
        border: 1px solid var(--border);
        border-radius: 1rem;
        background: rgba(255,255,255,0.92);
      }
      .card:hover {
        border-color: rgba(31,122,79,0.28);
        background: #fff;
        text-decoration: none;
      }
      .card h2 {
        margin: 0.5rem 0 0.45rem;
        font-size: 1.18rem;
        line-height: 1.35;
        color: var(--text);
      }
      .card p {
        margin: 0;
        font-family: ui-sans-serif, system-ui, sans-serif;
        color: var(--muted);
        line-height: 1.6;
        font-size: 0.94rem;
      }
      .layout {
        display: grid;
        gap: 1.5rem;
        grid-template-columns: minmax(0, 1fr);
      }
      .layout article, .layout aside { min-width: 0; }
      .panel { padding: 1.5rem; }
      .breadcrumbs {
        display: flex;
        flex-wrap: wrap;
        gap: 0.6rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.9rem;
        color: var(--muted);
        margin-bottom: 1rem;
      }
      .breadcrumbs span::after {
        content: "›";
        margin-left: 0.6rem;
        color: rgba(83,98,88,0.5);
      }
      .breadcrumbs span:last-child::after { content: ""; margin: 0; }
      .prose { font-size: 1rem; line-height: 1.8; }
      .prose h1, .prose h2, .prose h3 { line-height: 1.2; letter-spacing: -0.04em; }
      .prose img { max-width: 100%; border-radius: 0.9rem; }
      .prose pre {
        overflow: auto;
        padding: 1rem;
        border-radius: 1rem;
        background: #0f1f18;
        color: #edf7f0;
      }
      .prose code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
      .sidebar-title {
        margin: 0 0 0.9rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.78rem;
        font-weight: 700;
        letter-spacing: 0.14em;
        text-transform: uppercase;
        color: var(--muted);
      }
      .toc {
        display: grid;
        gap: 0.6rem;
      }
      .toc a {
        display: block;
        padding: 0.7rem 0.85rem;
        border-radius: 0.85rem;
        background: rgba(31,122,79,0.05);
        font-family: ui-sans-serif, system-ui, sans-serif;
        color: var(--text);
      }
      .toc a:hover {
        background: var(--accent-soft);
        text-decoration: none;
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
          <a href="/docs/">Docs</a>
          <a href="/blogs/" class="active">Blog</a>
          <a href="/ebooks/">E-books</a>
          <a href="https://console.svc.plus/panel">Console</a>
        </nav>
      </header>
      <section class="hero">
        <p class="eyebrow">{{ .Eyebrow }}</p>
        <h1>{{ .Heading }}</h1>
        <p class="subheading">{{ .Subheading }}</p>
        {{ if .IsPost }}
        <div class="meta-row">
          {{ if .Post.Category }}<span class="badge">{{ .Post.Category.Label }}</span>{{ end }}
          {{ if .Post.Author }}<span>By {{ .Post.Author }}</span>{{ end }}
          {{ if .Post.Date }}<span>{{ .Post.Date }}</span>{{ end }}
          {{ range .Post.Tags }}<span class="badge">#{{ . }}</span>{{ end }}
        </div>
        {{ end }}
      </section>
      {{ if .IsPost }}
      <div class="layout">
        <article class="panel">
          <nav class="breadcrumbs" aria-label="Breadcrumb">
            <span><a href="https://xworktech.com/">Home</a></span>
            <span><a href="/blogs/">Blog</a></span>
            <span>{{ .Post.Title }}</span>
          </nav>
          <div class="prose">{{ .ArticleHTML }}</div>
        </article>
        <aside class="panel">
          {{ if .Post.TOC }}
          <p class="sidebar-title">On this page</p>
          <nav class="toc">
            {{ range .Post.TOC }}
            <a href="#{{ .Anchor }}">{{ .Title }}</a>
            {{ end }}
          </nav>
          {{ end }}
          <p class="sidebar-title" style="{{ if .Post.TOC }}margin-top: 1.25rem;{{ end }}">Explore</p>
          <nav class="toc">
            <a href="/blogs/">All blog posts</a>
            <a href="/docs/">Documentation</a>
            <a href="/ebooks/">E-books</a>
          </nav>
        </aside>
      </div>
      {{ else }}
      <section class="panel">
        <p class="sidebar-title">Latest articles ({{ len .Posts }})</p>
        <div class="post-grid">
          {{ range .Posts }}
          <a class="card" href="/blogs/{{ .Slug }}">
            <div>
              {{ if .Category }}<span class="badge">{{ .Category.Label }}</span>{{ end }}
              <h2>{{ .Title }}</h2>
              <p>{{ .Excerpt }}</p>
            </div>
            <div class="meta-row" style="margin-top: 0.9rem;">
              {{ if .Author }}<span>{{ .Author }}</span>{{ end }}
              {{ if .Date }}<span>{{ .Date }}</span>{{ end }}
            </div>
          </a>
          {{ end }}
        </div>
      </section>
      {{ end }}
      <footer>XWorkTech Blog · Generated {{ .GeneratedAt }}</footer>
    </div>
  </body>
</html>`))

func RenderPublicBlogList(snapshot *content.Snapshot, baseURL, lang string) ([]byte, error) {
	posts := filterPublicBlogPosts(snapshot, lang)
	var categories []content.BlogCategory
	if snapshot != nil {
		categories = snapshot.BlogCategories
	}
	canonical := strings.TrimRight(baseURL, "/") + "/blogs/"
	description := "Engineering notes, release announcements, and AI workspace guides from XWorkTech."
	return executePublicBlogsTemplate(publicBlogsTemplateData{
		Title:        "Blog | XWorkTech",
		Description:  description,
		CanonicalURL: canonical,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Eyebrow:      "XWorkTech Blog",
		Heading:      "Engineering Blog & Insights",
		Subheading:   description,
		IsPost:       false,
		Posts:        posts,
		Categories:   categories,
		JSONLD: marshalJSONLD(map[string]any{
			"@context":    "https://schema.org",
			"@type":       "Blog",
			"name":        "XWorkTech Blog",
			"description": description,
			"url":         canonical,
			"publisher": map[string]any{
				"@type": "Organization",
				"name":  "XWorkTech",
			},
		}),
	})
}

func RenderPublicBlogPost(snapshot *content.Snapshot, post content.BlogPost, baseURL string) ([]byte, error) {
	canonical := strings.TrimRight(baseURL, "/") + "/blogs/" + post.Slug
	ld := map[string]any{
		"@context":    "https://schema.org",
		"@type":       "BlogPosting",
		"headline":    post.Title,
		"description": post.Excerpt,
		"url":         canonical,
		"publisher": map[string]any{
			"@type": "Organization",
			"name":  "XWorkTech",
		},
	}
	if post.Date != "" {
		ld["datePublished"] = post.Date
	}
	if post.Author != "" {
		ld["author"] = map[string]any{
			"@type": "Person",
			"name":  post.Author,
		}
	}
	return executePublicBlogsTemplate(publicBlogsTemplateData{
		Title:        post.Title + " | XWorkTech Blog",
		Description:  post.Excerpt,
		CanonicalURL: canonical,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Eyebrow:      "XWorkTech Blog",
		Heading:      post.Title,
		Subheading:   post.Excerpt,
		IsPost:       true,
		Post:         post,
		ArticleHTML:  template.HTML(post.HTML),
		JSONLD:       marshalJSONLD(ld),
	})
}

func executePublicBlogsTemplate(data publicBlogsTemplateData) ([]byte, error) {
	var buf bytes.Buffer
	if err := publicBlogsTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func filterPublicBlogPosts(snapshot *content.Snapshot, lang string) []content.BlogPost {
	if snapshot == nil {
		return nil
	}
	posts := make([]content.BlogPost, 0, len(snapshot.Blogs))
	seen := make(map[string]struct{}, len(snapshot.Blogs))
	for _, post := range snapshot.Blogs {
		if lang != "" && lang != "default" && post.Language != "" && post.Language != lang {
			continue
		}
		if _, ok := seen[post.Slug]; ok {
			continue
		}
		seen[post.Slug] = struct{}{}
		posts = append(posts, post)
	}
	return posts
}
