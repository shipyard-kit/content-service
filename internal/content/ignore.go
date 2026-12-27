package content

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// IgnoreRules holds path patterns parsed from <repo>/IGNORE.md (or built-in defaults).
type IgnoreRules struct {
	Exclude []string
	Noindex []string
	exclude []*regexp.Regexp
	noindex []*regexp.Regexp
}

var defaultExcludePatterns = []string{
	"internal/**",
	"threads/**",
	"**/10-tasks-archive/**",
	"**/09-plans-and-blueprints/**",
	"**/sources/**",
	"**/xhs/**",
	"**/*-draft.md",
	"**/article_draft.md",
	"**/wechat-draft.md",
	"**/xhs-draft.md",
	"**/*template*.md",
	"**/assets/README.md",
	"**/assets/readme.md",
}

var defaultNoindexPatterns = []string{
	"**/AGENTS.md",
	"**/DOC_COVERAGE.md",
	"**/COMPLETION_REPORT*.md",
	"**/SEO-AUDIT-REPORT*.md",
	"**/SEO-WORK-SUMMARY*.md",
}

// LoadIgnoreRules reads <repoPath>/IGNORE.md if present, falling back to built-in rules.
func LoadIgnoreRules(repoPath string) *IgnoreRules {
	raw, err := os.ReadFile(filepath.Join(repoPath, "IGNORE.md"))
	if err != nil {
		return NewIgnoreRules(defaultExcludePatterns, defaultNoindexPatterns)
	}
	parsed := ParseIgnoreMarkdown(string(raw))
	if len(parsed.Exclude) == 0 && len(parsed.Noindex) == 0 {
		return NewIgnoreRules(defaultExcludePatterns, defaultNoindexPatterns)
	}
	return parsed
}

// ParseIgnoreMarkdown extracts rules from fenced code blocks tagged
// ignore-rules:exclude and ignore-rules:noindex inside IGNORE.md.
func ParseIgnoreMarkdown(markdown string) *IgnoreRules {
	var exclude, noindex []string
	mode := ""
	fence := "\x60\x60\x60"
	for _, rawLine := range strings.Split(markdown, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, fence) {
			if mode != "" {
				mode = ""
				continue
			}
			tag := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, fence)))
			switch tag {
			case "ignore-rules:exclude":
				mode = "exclude"
			case "ignore-rules:noindex":
				mode = "noindex"
			}
			continue
		}
		if mode == "" || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if mode == "exclude" {
			exclude = append(exclude, line)
		} else if mode == "noindex" {
			noindex = append(noindex, line)
		}
	}
	return NewIgnoreRules(exclude, noindex)
}

func NewIgnoreRules(exclude, noindex []string) *IgnoreRules {
	r := &IgnoreRules{
		Exclude: append([]string(nil), exclude...),
		Noindex: append([]string(nil), noindex...),
	}
	for _, p := range exclude {
		if re := compileIgnorePattern(p); re != nil {
			r.exclude = append(r.exclude, re)
		}
	}
	for _, p := range noindex {
		if re := compileIgnorePattern(p); re != nil {
			r.noindex = append(r.noindex, re)
		}
	}
	return r
}

func (r *IgnoreRules) IsExcluded(relPath string) bool {
	if r == nil {
		return false
	}
	norm := normalizeIgnorePath(relPath)
	for _, re := range r.exclude {
		if re.MatchString(norm) {
			return true
		}
	}
	return false
}

func (r *IgnoreRules) IsNoindex(relPath string) bool {
	if r == nil {
		return false
	}
	norm := normalizeIgnorePath(relPath)
	for _, re := range r.noindex {
		if re.MatchString(norm) {
			return true
		}
	}
	return false
}

func normalizeIgnorePath(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	return path.Clean(p)
}

func compileIgnorePattern(pattern string) *regexp.Regexp {
	p := strings.TrimSpace(filepath.ToSlash(pattern))
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return nil
	}
	if strings.HasSuffix(p, "/") {
		p = p + "**"
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	i := 0
	for i < len(p) {
		if strings.HasPrefix(p[i:], "**/") {
			b.WriteString("(?:.*/)?")
			i += 3
			continue
		}
		if strings.HasPrefix(p[i:], "/**") {
			b.WriteString("(?:/.*)?")
			i += 3
			continue
		}
		if strings.HasPrefix(p[i:], "**") {
			b.WriteString(".*")
			i += 2
			continue
		}
		switch p[i] {
		case '*':
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
		}
		i++
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	return re
}
