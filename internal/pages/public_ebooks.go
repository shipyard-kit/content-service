package pages

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"time"

	"docs.svc.plus/internal/render"
)

type EbookSource struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Release    string `json:"release"`
}

type EbookRelease struct {
	Version string `json:"version"`
}

type EbookItem struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Version  string `json:"version"`
	Readme   string `json:"readme"`
	Download string `json:"download"`
	SHA256   string `json:"sha256"`
}

type EbookCatalog struct {
	SchemaVersion int          `json:"schemaVersion"`
	Source        EbookSource  `json:"source"`
	Release       EbookRelease `json:"release"`
	Books         []EbookItem  `json:"books"`
}

type ebookCardView struct {
	EbookItem
	ShortSHA string
}

type publicEbooksTemplateData struct {
	Title          string
	Description    string
	CanonicalURL   string
	GeneratedAt    string
	ReleaseVersion string
	SourceRepo     string
	ShortCommit    string
	IntroHTML      template.HTML
	Books          []ebookCardView
	JSONLD         template.JS
}

var publicEbooksTemplate = template.Must(template.New("public-ebooks").Parse(`<!doctype html>
<html lang="zh-CN">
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
      .brand { font-weight: 700; letter-spacing: -0.02em; color: var(--text); }
      .topnav { display: flex; flex-wrap: wrap; gap: 1rem; font-size: 0.92rem; }
      .topnav a.active { font-weight: 700; text-decoration: underline; }
      .hero, .panel {
        background: var(--panel);
        border: 1px solid var(--border);
        border-radius: 1.25rem;
        box-shadow: var(--shadow);
      }
      .hero { padding: 2rem; margin-bottom: 1.5rem; }
      .panel { padding: 1.5rem; margin-bottom: 1.5rem; }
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
        line-height: 1.08;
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
        margin-top: 1rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.86rem;
        color: var(--muted);
      }
      .badge {
        display: inline-block;
        padding: 0.2rem 0.6rem;
        border-radius: 999px;
        background: var(--accent-soft);
        color: var(--accent);
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.78rem;
        font-weight: 600;
      }
      .sidebar-title {
        margin: 0 0 1rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.78rem;
        font-weight: 700;
        letter-spacing: 0.14em;
        text-transform: uppercase;
        color: var(--muted);
      }
      .book-grid {
        display: grid;
        gap: 1rem;
        grid-template-columns: repeat(auto-fit, minmax(19rem, 1fr));
      }
      .card {
        display: flex;
        flex-direction: column;
        justify-content: space-between;
        padding: 1.25rem;
        border: 1px solid var(--border);
        border-radius: 1rem;
        background: rgba(255,255,255,0.94);
      }
      .card:hover { border-color: rgba(31,122,79,0.28); background: #fff; }
      .card h2 {
        margin: 0.6rem 0 0.45rem;
        font-size: 1.15rem;
        line-height: 1.38;
        color: var(--text);
      }
      .slug {
        margin: 0;
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
        font-size: 0.8rem;
        color: var(--muted);
      }
      .checksum {
        margin: 0.75rem 0 0;
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
        font-size: 0.75rem;
        color: var(--muted);
        word-break: break-all;
      }
      .actions {
        display: flex;
        flex-wrap: wrap;
        gap: 0.6rem;
        margin-top: 1rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.88rem;
      }
      .btn {
        display: inline-flex;
        align-items: center;
        padding: 0.5rem 0.9rem;
        border-radius: 0.7rem;
        font-weight: 600;
        border: 1px solid var(--border);
        color: var(--text);
        background: #fff;
      }
      .btn:hover { text-decoration: none; border-color: rgba(31,122,79,0.35); }
      .btn-primary {
        background: var(--accent);
        border-color: var(--accent);
        color: #fff;
      }
      .btn-primary:hover { background: #196340; }
      .prose { font-size: 0.98rem; line-height: 1.75; }
      .prose code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
      .empty {
        padding: 1.5rem;
        border-radius: 1rem;
        border: 1px dashed var(--border);
        font-family: ui-sans-serif, system-ui, sans-serif;
        color: var(--muted);
      }
      footer {
        margin-top: 1.5rem;
        font-family: ui-sans-serif, system-ui, sans-serif;
        font-size: 0.9rem;
        color: var(--muted);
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
          <a href="/blogs/">Blog</a>
          <a href="/ebooks/" class="active">E-books</a>
          <a href="https://console.svc.plus/panel">Console</a>
        </nav>
      </header>
      <section class="hero">
        <p class="eyebrow">XWorkTech E-books</p>
        <h1>开源电子书与工程手册</h1>
        <p class="subheading">{{ .Description }}</p>
        {{ if or .ReleaseVersion .SourceRepo .ShortCommit }}
        <div class="meta-row">
          {{ if .ReleaseVersion }}<span class="badge">Release {{ .ReleaseVersion }}</span>{{ end }}
          {{ if .SourceRepo }}<span>Source: {{ .SourceRepo }}</span>{{ end }}
          {{ if .ShortCommit }}<span>Commit: <code>{{ .ShortCommit }}</code></span>{{ end }}
        </div>
        {{ end }}
      </section>
      {{ if .IntroHTML }}
      <section class="panel">
        <div class="prose">{{ .IntroHTML }}</div>
      </section>
      {{ end }}
      <section class="panel">
        <p class="sidebar-title">Catalog ({{ len .Books }})</p>
        {{ if .Books }}
        <div class="book-grid">
          {{ range .Books }}
          <article class="card">
            <div>
              <span class="badge">{{ .Version }}</span>
              <h2>{{ .Title }}</h2>
              <p class="slug">{{ .Slug }}</p>
              {{ if .SHA256 }}<p class="checksum" title="{{ .SHA256 }}">SHA-256: {{ .ShortSHA }}…</p>{{ end }}
            </div>
            <div class="actions">
              {{ if .Download }}<a class="btn btn-primary" href="{{ .Download }}" rel="noopener noreferrer">Download ZIP</a>{{ end }}
              {{ if .Readme }}<a class="btn" href="{{ .Readme }}" rel="noopener noreferrer">README</a>{{ end }}
            </div>
          </article>
          {{ end }}
        </div>
        {{ else }}
        <div class="empty">No e-books are published in this catalog yet.</div>
        {{ end }}
      </section>
      <footer>XWorkTech E-books · Generated {{ .GeneratedAt }}</footer>
    </div>
  </body>
</html>`))

func LoadEbookCatalog(repoPath string) (EbookCatalog, bool, error) {
	catalogPath := filepath.Join(repoPath, "ebooks", "catalog.json")
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return EbookCatalog{}, false, nil
		}
		return EbookCatalog{}, false, fmt.Errorf("read ebooks catalog: %w", err)
	}
	var catalog EbookCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return EbookCatalog{}, false, fmt.Errorf("parse ebooks catalog: %w", err)
	}
	return catalog, true, nil
}

func LoadEbookIntroMarkdown(repoPath string) string {
	for _, rel := range []string{filepath.Join("ebooks", "index.md"), filepath.Join("ebooks", "README.md")} {
		raw, err := os.ReadFile(filepath.Join(repoPath, rel))
		if err == nil && strings.TrimSpace(string(raw)) != "" {
			return string(raw)
		}
	}
	return ""
}

func RenderPublicEbooksPage(catalog EbookCatalog, introMarkdown, baseURL string) ([]byte, error) {
	canonical := strings.TrimRight(baseURL, "/") + "/ebooks/"
	description := "由 XWorkTech 维护并经 GitOps 静态构建发布的开源电子书、工程规范与出海实战手册，附完整 SHA-256 校验。"

	var introHTML template.HTML
	if strings.TrimSpace(introMarkdown) != "" {
		rendered, _, _, _, err := render.RenderMarkdown(introMarkdown)
		if err != nil {
			return nil, fmt.Errorf("render ebooks intro markdown: %w", err)
		}
		introHTML = template.HTML(rendered)
	}

	cards := make([]ebookCardView, 0, len(catalog.Books))
	for _, book := range catalog.Books {
		shortSHA := book.SHA256
		if len(shortSHA) > 16 {
			shortSHA = shortSHA[:16]
		}
		cards = append(cards, ebookCardView{
			EbookItem: book,
			ShortSHA:  shortSHA,
		})
	}

	releaseVersion := catalog.Release.Version
	if releaseVersion == "" {
		releaseVersion = catalog.Source.Release
	}
	shortCommit := catalog.Source.Commit
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}

	ld := map[string]any{
		"@context":    "https://schema.org",
		"@type":       "CollectionPage",
		"name":        "XWorkTech E-books",
		"description": description,
		"url":         canonical,
		"publisher": map[string]any{
			"@type": "Organization",
			"name":  "XWorkTech",
		},
	}

	var buf bytes.Buffer
	err := publicEbooksTemplate.Execute(&buf, publicEbooksTemplateData{
		Title:          "E-books | XWorkTech",
		Description:    description,
		CanonicalURL:   canonical,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		ReleaseVersion: releaseVersion,
		SourceRepo:     catalog.Source.Repository,
		ShortCommit:    shortCommit,
		IntroHTML:      introHTML,
		Books:          cards,
		JSONLD:         marshalJSONLD(ld),
	})
	if err != nil {
		return nil, fmt.Errorf("execute ebooks template: %w", err)
	}
	return buf.Bytes(), nil
}

func RenderEbooksMarkdown(catalog EbookCatalog, baseURL string) []byte {
	var out strings.Builder
	canonical := strings.TrimRight(baseURL, "/") + "/ebooks/"
	out.WriteString("# XWorkTech E-books\n\n")
	out.WriteString("> Open-source e-books and engineering handbooks published from GitOps.\n\n")
	fmt.Fprintf(&out, "Canonical URL: %s\n", canonical)
	releaseVersion := catalog.Release.Version
	if releaseVersion == "" {
		releaseVersion = catalog.Source.Release
	}
	if releaseVersion != "" {
		fmt.Fprintf(&out, "Release: %s\n", releaseVersion)
	}
	if catalog.Source.Repository != "" {
		fmt.Fprintf(&out, "Source: %s\n", catalog.Source.Repository)
	}
	out.WriteString("\n## Catalog\n\n")
	if len(catalog.Books) == 0 {
		out.WriteString("No e-books are published in this catalog yet.\n")
		return []byte(out.String())
	}
	for _, book := range catalog.Books {
		fmt.Fprintf(&out, "### %s (%s)\n\n", book.Title, book.Version)
		if book.Slug != "" {
			fmt.Fprintf(&out, "- Slug: `%s`\n", book.Slug)
		}
		if book.Download != "" {
			fmt.Fprintf(&out, "- Download: %s\n", book.Download)
		}
		if book.Readme != "" {
			fmt.Fprintf(&out, "- README: %s\n", book.Readme)
		}
		if book.SHA256 != "" {
			fmt.Fprintf(&out, "- SHA-256: `%s`\n", book.SHA256)
		}
		out.WriteByte('\n')
	}
	return []byte(out.String())
}

func RenderEbooksLLMs(catalog EbookCatalog, baseURL string) []byte {
	var out strings.Builder
	canonical := strings.TrimRight(baseURL, "/") + "/ebooks/"
	out.WriteString("# XWorkTech E-books\n\n")
	out.WriteString("> Open-source e-books and engineering handbooks with downloadable ZIP archives and README links.\n\n")
	fmt.Fprintf(&out, "- [E-books Catalog (Markdown)](%sindex.md)\n", canonical)
	out.WriteString("\n## Titles\n\n")
	for _, book := range catalog.Books {
		title := strings.NewReplacer("[", "\\[", "]", "\\]").Replace(strings.TrimSpace(book.Title))
		target := book.Readme
		if target == "" {
			target = book.Download
		}
		if target != "" {
			fmt.Fprintf(&out, "- [%s (%s)](%s)\n", title, book.Version, target)
		} else {
			fmt.Fprintf(&out, "- %s (%s)\n", title, book.Version)
		}
	}
	return []byte(out.String())
}
