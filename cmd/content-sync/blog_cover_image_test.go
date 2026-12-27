package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlogCoverImageURLIsAbsoluteWithoutDoublePrefix(t *testing.T) {
	cases := map[string]string{
		"/blogs/media/content/00-global/assets/cover-column.webp": "https://xworktech.com/blogs/media/content/00-global/assets/cover-column.webp",
		"https://xworktech.com/blogs/media/x.webp":                "https://xworktech.com/blogs/media/x.webp",
		"https://cdn.example.com/cover.png":                       "https://cdn.example.com/cover.png",
		"/media/content/cover.webp":                               "/media/content/cover.webp",
		"":                                                        "",
	}
	for in, want := range cases {
		if got := blogImagePublicURL(in, ""); got != want {
			t.Errorf("blogImagePublicURL(%q) = %q, want %q", in, got, want)
		}
	}
	if got := blogImagePublicURL("/blogs/media/a.webp", "https://preview.example.com/"); got != "https://preview.example.com/blogs/media/a.webp" {
		t.Errorf("custom base URL not applied: %q", got)
	}

	repo := t.TempDir()
	writeTestFile(t, repo, "LICENSE", "license\n")
	writeTestFile(t, repo, "content/00-global/assets/cover-column.webp", "RIFF....WEBP")
	writeTestFile(t, repo, "content/00-global/covered.zh.md", "---\ntitle: 带封面的文章\ndate: 2026-12-01\ncover: /content/00-global/assets/cover-column.webp\n---\n\n# 带封面的文章\n\n这是一篇带封面图的正文，用于验证 og:image 使用完整绝对地址。\n")
	writeTestFile(t, repo, "content/00-global/relative.zh.md", "---\ntitle: 相对封面的文章\ndate: 2026-12-02\ncover: assets/cover-column.webp\n---\n\n# 相对封面的文章\n\n这是一篇使用相对路径封面的正文，用于验证相对封面同样转为绝对地址。\n")
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	out := filepath.Join(t.TempDir(), "blogs")
	if _, err := syncKnowledgeBlogs(repo, out); err != nil {
		t.Fatalf("syncKnowledgeBlogs: %v", err)
	}
	found := 0
	err := filepath.WalkDir(filepath.Join(out, "content"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(filepath.Base(p), "article-") {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := string(data)
		if !strings.Contains(text, "\nimages:") {
			t.Errorf("%s: expected images front matter:\n%s", p, text)
			return nil
		}
		found++
		if !strings.Contains(text, "images:\n    - https://xworktech.com/blogs/media/content/00-global/assets/cover-column.webp\n") {
			t.Errorf("%s: cover image is not the absolute public URL:\n%s", p, text)
		}
		if strings.Contains(text, "- /blogs/") {
			t.Errorf("%s: root-relative /blogs/ image would be doubled by Hugo baseURL:\n%s", p, text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found != 2 {
		t.Fatalf("expected 2 generated articles with images, got %d", found)
	}
}
