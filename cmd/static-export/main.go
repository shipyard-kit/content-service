package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"docs.svc.plus/internal/content"
	"docs.svc.plus/internal/pages"
)

type exportManifest struct {
	ContentHash string `json:"contentHash"`
	GeneratedAt string `json:"generatedAt"`
	DocCount    int    `json:"docCount"`
	BlogCount   int    `json:"blogCount"`
	EbookCount  int    `json:"ebookCount"`
	BaseURL     string `json:"baseUrl"`
}

func main() {
	repoPath := flag.String("repo", "", "path to local knowledge repository checkout")
	outDir := flag.String("out", "", "output directory for Cloudflare Pages static bundle")
	baseURL := flag.String("base-url", "https://xworktech.com", "canonical base URL for exported HTML")
	flag.Parse()

	if strings.TrimSpace(*repoPath) == "" || strings.TrimSpace(*outDir) == "" {
		log.Fatalf("both -repo and -out flags are required")
	}

	manifest, err := exportStaticSite(*repoPath, *outDir, *baseURL)
	if err != nil {
		log.Fatalf("static export failed: %v", err)
	}
	log.Printf("exported %d docs, %d blogs, and %d ebooks to %s (hash=%s)", manifest.DocCount, manifest.BlogCount, manifest.EbookCount, *outDir, manifest.ContentHash)
}

const xworktechAnalyticsSnippet = `    <script async src="https://www.googletagmanager.com/gtag/js?id=G-8VDD1HV3XP"></script>
    <script>window.dataLayer=window.dataLayer||[];function gtag(){dataLayer.push(arguments);}gtag('js',new Date());gtag('config','G-8VDD1HV3XP');</script>
    <script defer src="https://static.cloudflareinsights.com/beacon.min.js" data-cf-beacon='{"token":"cfd8cbf91d9a43dfb4ff560dbda82a4d"}'></script>
`

func injectAnalytics(html []byte, baseURL string) []byte {
	if !strings.Contains(strings.ToLower(baseURL), "xworktech.com") || bytes.Contains(html, []byte("G-8VDD1HV3XP")) {
		return html
	}
	return bytes.Replace(html, []byte("</head>"), []byte(xworktechAnalyticsSnippet+"  </head>"), 1)
}

func exportStaticSite(repoPath, outDir, baseURL string) (exportManifest, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://xworktech.com"
	}

	snapshot, err := content.NewIndexer(repoPath).Build()
	if err != nil {
		return exportManifest{}, fmt.Errorf("build snapshot: %w", err)
	}

	docsHomeHTML, err := pages.RenderPublicDocsHome(snapshot, baseURL, "default")
	if err != nil {
		return exportManifest{}, fmt.Errorf("render docs home: %w", err)
	}
	if err := writeDocPage(outDir, "/docs", injectAnalytics(docsHomeHTML, baseURL), "XWorkTech Documentation", ""); err != nil {
		return exportManifest{}, err
	}

	exportedDocs := make(map[string]struct{})
	docVersions := make(map[string]string)
	for _, col := range snapshot.Collections {
		if col.DefaultVersionSlug != "" {
			if page, ok := snapshot.PagesByKey[col.Slug+"::"+col.DefaultVersionSlug]; ok {
				html, renderErr := pages.RenderPublicDocPage(snapshot, page, baseURL, "default")
				if renderErr != nil {
					return exportManifest{}, fmt.Errorf("render collection %s default page: %w", col.Slug, renderErr)
				}
				if err := writeDocPage(outDir, "/docs/"+col.Slug, injectAnalytics(html, baseURL), page.Version.Title, page.Version.Markdown); err != nil {
					return exportManifest{}, err
				}
			}
		}

		for _, ver := range col.Versions {
			key := col.Slug + "::" + ver.Slug
			if _, seen := exportedDocs[key]; seen {
				continue
			}
			page, ok := snapshot.PagesByKey[key]
			if !ok {
				continue
			}
			exportedDocs[key] = struct{}{}

			html, renderErr := pages.RenderPublicDocPage(snapshot, page, baseURL, "default")
			if renderErr != nil {
				return exportManifest{}, fmt.Errorf("render doc %s/%s: %w", col.Slug, ver.Slug, renderErr)
			}
			route := "/docs/" + col.Slug + "/" + ver.Slug
			docVersions[route] = ver.Title
			if err := writeDocPage(outDir, route, injectAnalytics(html, baseURL), ver.Title, page.Version.Markdown); err != nil {
				return exportManifest{}, err
			}
		}
	}

	if err := exportDocIndexes(outDir, baseURL, snapshot.Collections, docVersions); err != nil {
		return exportManifest{}, err
	}

	blogsHTML, err := pages.RenderPublicBlogList(snapshot, baseURL, "default")
	if err != nil {
		return exportManifest{}, fmt.Errorf("render blogs index: %w", err)
	}
	if err := writeArtifact(filepath.Join(outDir, "blogs", "index.html"), injectAnalytics(blogsHTML, baseURL)); err != nil {
		return exportManifest{}, err
	}

	exportedBlogs := make(map[string]struct{})
	for _, post := range snapshot.Blogs {
		if post.Slug == "" {
			continue
		}
		if _, seen := exportedBlogs[post.Slug]; seen {
			continue
		}
		exportedBlogs[post.Slug] = struct{}{}

		html, renderErr := pages.RenderPublicBlogPost(snapshot, post, baseURL)
		if renderErr != nil {
			return exportManifest{}, fmt.Errorf("render blog %s: %w", post.Slug, renderErr)
		}
		target := filepath.Join(outDir, "blogs", filepath.FromSlash(post.Slug), "index.html")
		if err := writeArtifact(target, injectAnalytics(html, baseURL)); err != nil {
			return exportManifest{}, err
		}
	}

	catalog, _, err := pages.LoadEbookCatalog(repoPath)
	if err != nil {
		return exportManifest{}, fmt.Errorf("load ebooks catalog: %w", err)
	}
	introMD := pages.LoadEbookIntroMarkdown(repoPath)
	ebooksHTML, err := pages.RenderPublicEbooksPage(catalog, introMD, baseURL)
	if err != nil {
		return exportManifest{}, fmt.Errorf("render ebooks page: %w", err)
	}
	discoveryLinks := "    <link rel=\"alternate\" type=\"text/markdown\" href=\"/ebooks/index.md\">\n    <link rel=\"describedby\" type=\"text/plain\" href=\"/ebooks/llms.txt\">\n"
	ebooksHTML = bytes.Replace(ebooksHTML, []byte("</head>"), []byte(discoveryLinks+"  </head>"), 1)
	if err := writeArtifact(filepath.Join(outDir, "ebooks", "index.html"), injectAnalytics(ebooksHTML, baseURL)); err != nil {
		return exportManifest{}, err
	}
	if err := writeArtifact(filepath.Join(outDir, "ebooks", "index.md"), pages.RenderEbooksMarkdown(catalog, baseURL)); err != nil {
		return exportManifest{}, err
	}
	if err := writeArtifact(filepath.Join(outDir, "ebooks", "llms.txt"), pages.RenderEbooksLLMs(catalog, baseURL)); err != nil {
		return exportManifest{}, err
	}

	redirects := strings.Join([]string{
		"/ /docs 302",
		"/blog /blogs/ 301",
		"/blog/* /blogs/:splat 301",
		"",
	}, "\n")
	if err := writeArtifact(filepath.Join(outDir, "_redirects"), []byte(redirects)); err != nil {
		return exportManifest{}, err
	}

	headers := "/*\n  Cache-Control: public, max-age=60, s-maxage=300, stale-while-revalidate=86400\n  X-Content-Type-Options: nosniff\n  X-Served-By: content-service-cf-pages\n"
	if err := writeArtifact(filepath.Join(outDir, "_headers"), []byte(headers)); err != nil {
		return exportManifest{}, err
	}

	manifest := exportManifest{
		ContentHash: snapshot.ContentHash,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		DocCount:    len(exportedDocs),
		BlogCount:   len(exportedBlogs),
		EbookCount:  len(catalog.Books),
		BaseURL:     baseURL,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return exportManifest{}, fmt.Errorf("marshal manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := writeArtifact(filepath.Join(outDir, "manifest.json"), manifestBytes); err != nil {
		return exportManifest{}, err
	}
	return manifest, nil
}

func writeArtifact(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
