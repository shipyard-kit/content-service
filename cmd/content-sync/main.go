package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const knowledgeURL = "https://github.com/shipyard-kit/knowledge"

type combinedReport struct {
	Mode              string            `json:"mode"`
	BaseURL           string            `json:"baseUrl"`
	KnowledgeRevision string            `json:"knowledgeRevision,omitempty"`
	EbooksRevision    string            `json:"ebooksRevision,omitempty"`
	Blogs             *buildReport      `json:"blogs,omitempty"`
	Docs              *docsReport       `json:"docs,omitempty"`
	Ebooks            *ebooksReport     `json:"ebooks,omitempty"`
	DocsPages         map[string]string `json:"docsPages,omitempty"`
}

func main() {
	mode := flag.String("mode", "all", "sync mode: all|blogs|docs|ebooks")
	repo := flag.String("repo", "", "knowledge Git checkout")
	ebooksRepo := flag.String("ebooks-repo", "", "optional shipyard-kit/ebooks checkout pinned to catalog.json source.commit")
	out := flag.String("out", "", "new output directory for generated Hugo content, static files, data, and report")
	baseURL := flag.String("base-url", "https://xworktech.com", "canonical base URL")
	flag.Parse()

	if strings.TrimSpace(*repo) == "" || strings.TrimSpace(*out) == "" {
		log.Fatal("both -repo and -out are required")
	}
	base := strings.TrimRight(strings.TrimSpace(*baseURL), "/")
	if base == "" {
		base = "https://xworktech.com"
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("create output directory: %v", err)
	}

	summary := combinedReport{
		Mode:    strings.ToLower(strings.TrimSpace(*mode)),
		BaseURL: base,
	}

	runBlogs := summary.Mode == "all" || summary.Mode == "blogs"
	runDocs := summary.Mode == "all" || summary.Mode == "docs"
	runEbooks := summary.Mode == "all" || summary.Mode == "ebooks"
	if !runBlogs && !runDocs && !runEbooks {
		log.Fatalf("unsupported -mode %q (expected all|blogs|docs|ebooks)", *mode)
	}

	if runBlogs {
		blogsOut := filepath.Join(*out, "blogs")
		report, err := syncKnowledgeBlogs(*repo, blogsOut)
		if err != nil {
			log.Fatalf("sync blogs: %v", err)
		}
		summary.KnowledgeRevision = report.Revision
		summary.Blogs = &report
		log.Printf("blogs: %d zh, %d en, %d pairs, %d assets, %d unresolved",
			report.Articles["zh"], report.Articles["en"], report.Pairs, report.Assets, len(report.Unresolved))
	}

	if runDocs {
		docsOut := filepath.Join(*out, "docs")
		report, err := syncKnowledgeDocs(*repo, docsOut, base)
		if err != nil {
			log.Fatalf("sync docs: %v", err)
		}
		if summary.KnowledgeRevision == "" {
			summary.KnowledgeRevision = report.Revision
		}
		summary.Docs = &report
		summary.DocsPages = report.Pages
		log.Printf("docs: %d collections, %d pages (%d zh, %d en, %d pairs), %d assets",
			report.Collections, report.PageCount, report.ZHPageCount, report.ENPageCount, report.Pairs, report.Assets)
	}

	if runEbooks {
		ebooksOut := filepath.Join(*out, "ebooks")
		report, err := syncEbooks(*repo, *ebooksRepo, ebooksOut, base)
		if err != nil {
			log.Fatalf("sync ebooks: %v", err)
		}
		summary.EbooksRevision = report.EbooksRevision
		summary.Ebooks = &report
		log.Printf("ebooks: %d books (%d en), %d chapters (%d zh, %d en, %d pairs), %d assets (l2=%v)",
			report.BookCount, report.ENBookCount, report.ChapterCount, report.ZHChapterCount, report.ENChapterCount, report.Pairs, report.Assets, report.L2Enabled)
	}

	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		log.Fatalf("marshal report: %v", err)
	}
	reportPath := filepath.Join(*out, "report.json")
	if err := os.WriteFile(reportPath, append(data, '\n'), 0o644); err != nil {
		log.Fatalf("write %s: %v", reportPath, err)
	}
	fmt.Printf("content-sync complete -> %s\n", *out)
}
