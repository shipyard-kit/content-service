package mcp

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	kebabFileRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z]{2})?\.md$`)
	cjkRe       = regexp.MustCompile(`[\p{Han}]`)
)

var allowedContentRoots = []string{"docs/", "content/", "ebooks/"}

// normalizeRepoRel cleans a repository-relative path and rejects traversal or invalid characters.
func normalizeRepoRel(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("path is required")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", errors.New("path contains null byte")
	}
	if strings.Contains(trimmed, "\\") {
		return "", errors.New("path must use forward slashes")
	}
	if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) {
		return "", errors.New("path must be relative to repository root")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", errors.New("path traversal ('..') is not allowed")
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "../") || cleaned == ".." {
		return "", errors.New("invalid repository path")
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", errors.New("access to .git is forbidden")
	}
	return cleaned, nil
}

// resolveSafeRepoPath resolves a validated repo-relative path inside repoRoot,
// ensuring symlinks cannot escape repoRoot.
func resolveSafeRepoPath(repoRoot, rel string) (string, string, error) {
	cleanRel, err := normalizeRepoRel(rel)
	if err != nil {
		return "", "", err
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo root: %w", err)
	}
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = realRoot
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", "", fmt.Errorf("resolve target path: %w", err)
	}
	if !isWithinRoot(absRoot, absTarget) {
		return "", "", errors.New("path escapes repository root")
	}

	// If target or its nearest existing ancestor is a symlink, verify its resolved path stays inside absRoot.
	probe := absTarget
	for {
		if _, statErr := os.Lstat(probe); statErr == nil {
			realProbe, evalErr := filepath.EvalSymlinks(probe)
			if evalErr != nil {
				return "", "", fmt.Errorf("evaluate symlink: %w", evalErr)
			}
			if !isWithinRoot(absRoot, realProbe) {
				return "", "", errors.New("symlink target escapes repository root")
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}

	return absTarget, cleanRel, nil
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// validateArticlePath ensures an article write targets docs/, content/, or ebooks/ and is a markdown file.
func validateArticlePath(cleanRel string) error {
	allowed := false
	for _, prefix := range allowedContentRoots {
		if strings.HasPrefix(cleanRel, prefix) {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("article path %q must be under docs/, content/, or ebooks/", cleanRel)
	}
	if strings.HasPrefix(cleanRel, "content/website/") {
		return errors.New("content/website/ is frozen for portal CMS contract; do not write articles there via content-mcp")
	}
	ext := strings.ToLower(path.Ext(cleanRel))
	if ext != ".md" && ext != ".mdx" {
		return fmt.Errorf("article path %q must end with .md or .mdx", cleanRel)
	}
	return nil
}

// sectionOfPath returns "docs", "blogs", "ebooks", or "other".
func sectionOfPath(cleanRel string) string {
	switch {
	case strings.HasPrefix(cleanRel, "docs/"):
		return "docs"
	case strings.HasPrefix(cleanRel, "content/") && !strings.HasPrefix(cleanRel, "content/website/"):
		return "blogs"
	case strings.HasPrefix(cleanRel, "ebooks/"):
		return "ebooks"
	default:
		return "other"
	}
}

// detectLangFromPath infers language ("zh" or "en") from filename suffix or frontmatter.
func detectLangFromPath(cleanRel string, meta map[string]any) string {
	if meta != nil {
		if v := strings.ToLower(strings.TrimSpace(asString(meta["lang"]))); v == "zh" || v == "en" {
			return v
		}
		if v := strings.ToLower(strings.TrimSpace(asString(meta["language"]))); v == "zh" || v == "en" {
			return v
		}
	}
	lower := strings.ToLower(cleanRel)
	if strings.HasSuffix(lower, ".en.md") || strings.HasSuffix(lower, ".en.mdx") || strings.Contains(lower, "/en/") {
		return "en"
	}
	if strings.HasSuffix(lower, ".zh.md") || strings.HasSuffix(lower, ".zh.mdx") || strings.Contains(lower, "/zh/") {
		return "zh"
	}
	return "zh"
}

// computePublicURL computes the published site path (e.g. /docs/xworkmate/overview/) for a repo-relative path.
func computePublicURL(cleanRel string, meta map[string]any) string {
	if meta != nil {
		if canonical := strings.TrimSpace(asString(meta["canonical"])); canonical != "" {
			if idx := strings.Index(canonical, "://"); idx >= 0 {
				rest := canonical[idx+3:]
				if slash := strings.Index(rest, "/"); slash >= 0 {
					return ensureTrailingSlash(rest[slash:])
				}
			} else if strings.HasPrefix(canonical, "/") {
				return ensureTrailingSlash(canonical)
			}
		}
	}

	section := sectionOfPath(cleanRel)
	lang := detectLangFromPath(cleanRel, meta)
	customSlug := ""
	if meta != nil {
		customSlug = strings.Trim(strings.TrimSpace(asString(meta["slug"])), "/")
	}

	switch section {
	case "docs":
		rel := strings.TrimPrefix(cleanRel, "docs/")
		dir := path.Dir(rel)
		base := stripMarkdownAndLang(path.Base(rel))
		if strings.EqualFold(base, "index") || strings.EqualFold(base, "_index") || strings.EqualFold(base, "readme") {
			if dir == "." {
				return "/docs/"
			}
			return ensureTrailingSlash("/docs/" + dir)
		}
		slug := base
		if customSlug != "" {
			slug = customSlug
		}
		if dir == "." {
			return ensureTrailingSlash("/docs/" + slug)
		}
		return ensureTrailingSlash("/docs/" + dir + "/" + slug)

	case "blogs":
		rel := strings.TrimPrefix(cleanRel, "content/")
		dir := path.Dir(rel)
		base := stripMarkdownAndLang(path.Base(rel))
		prefix := "/blogs/"
		if lang == "en" {
			prefix = "/blogs/en/"
		}
		if strings.EqualFold(base, "index") || strings.EqualFold(base, "_index") || strings.EqualFold(base, "readme") {
			if dir == "." {
				return prefix
			}
			return ensureTrailingSlash(prefix + dir)
		}
		slug := base
		if customSlug != "" {
			slug = customSlug
		}
		if dir == "." {
			return ensureTrailingSlash(prefix + slug)
		}
		return ensureTrailingSlash(prefix + dir + "/" + slug)

	case "ebooks":
		rel := strings.TrimPrefix(cleanRel, "ebooks/")
		dir := path.Dir(rel)
		base := stripMarkdownAndLang(path.Base(rel))
		if strings.EqualFold(base, "index") || strings.EqualFold(base, "_index") || strings.EqualFold(base, "readme") {
			if dir == "." {
				return "/ebooks/"
			}
			return ensureTrailingSlash("/ebooks/" + dir)
		}
		slug := base
		if customSlug != "" {
			slug = customSlug
		}
		if dir == "." {
			return ensureTrailingSlash("/ebooks/" + slug)
		}
		return ensureTrailingSlash("/ebooks/" + dir + "/" + slug)

	default:
		return "/" + cleanRel
	}
}

func stripMarkdownAndLang(filename string) string {
	s := filename
	for _, ext := range []string{".mdx", ".md"} {
		if strings.HasSuffix(strings.ToLower(s), ext) {
			s = s[:len(s)-len(ext)]
			break
		}
	}
	for _, lang := range []string{".zh-cn", ".zh", ".en-us", ".en"} {
		if strings.HasSuffix(strings.ToLower(s), lang) {
			s = s[:len(s)-len(lang)]
			break
		}
	}
	return s
}

func ensureTrailingSlash(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return ""
	}
}
