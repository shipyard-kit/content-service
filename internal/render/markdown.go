package render

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

type TOCItem struct {
	Level  int
	Title  string
	Anchor string
}

var (
	linkRe       = regexp.MustCompile(`\[(.*?)\]\((.*?)\)`)
	formattingRe = regexp.MustCompile("[`*_>#]")
)

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

func RenderMarkdown(source string) (string, []TOCItem, string, string, error) {
	return RenderMarkdownWithLinks(source, nil)
}

// RenderMarkdownWithLinks rewrites Markdown link destinations without changing code examples.
func RenderMarkdownWithLinks(source string, resolve func(string) string) (string, []TOCItem, string, string, error) {
	var buf bytes.Buffer
	input := []byte(source)
	doc := markdown.Parser().Parse(text.NewReader(input))
	if resolve != nil {
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if link, ok := n.(*ast.Link); ok && entering {
				link.Destination = []byte(resolve(string(link.Destination)))
			}
			return ast.WalkContinue, nil
		})
	}
	if err := markdown.Renderer().Render(&buf, input, doc); err != nil {
		return "", nil, "", "", err
	}

	toc := ExtractTOC(source)
	title := ExtractTitle(source)
	excerpt := ExtractExcerpt(source)
	return buf.String(), toc, title, excerpt, nil
}

func ExtractTOC(source string) []TOCItem {
	lines := strings.Split(source, "\n")
	items := make([]TOCItem, 0)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		level := 0
		for level < len(trimmed) && trimmed[level] == '#' {
			level++
		}
		if level == 0 || level > 3 {
			continue
		}
		title := strings.TrimSpace(trimmed[level:])
		if title == "" {
			continue
		}
		items = append(items, TOCItem{
			Level:  level,
			Title:  title,
			Anchor: slugify(title),
		})
	}
	return items
}

func ExtractTitle(source string) string {
	for _, line := range strings.Split(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
		}
	}
	return ""
}

func ExtractExcerpt(source string) string {
	imageRe := regexp.MustCompile(`!\[.*?\]\(.*?\)`)
	for _, block := range strings.Split(stripFencedCodeBlocks(source), "\n\n") {
		trimmed := stripNonProseLines(block)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Remove images first so their alt text doesn't end up in the excerpt
		plain := imageRe.ReplaceAllString(trimmed, "")
		plain = formattingRe.ReplaceAllString(linkRe.ReplaceAllString(plain, "$1"), "")
		plain = strings.Join(strings.Fields(plain), " ")
		if plain != "" {
			if len(plain) > 220 {
				end := 220
				for !utf8.RuneStart(plain[end]) {
					end--
				}
				return strings.TrimSpace(plain[:end]) + "..."
			}
			return plain
		}
	}
	return ""
}

// stripFencedCodeBlocks removes ``` / ~~~ fenced code so code comments never become summaries.
func stripFencedCodeBlocks(source string) string {
	var out []string
	fence := ""
	for _, line := range strings.Split(source, "\n") {
		t := strings.TrimSpace(line)
		if fence == "" {
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				fence = t[:3]
				continue
			}
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(t, fence) {
			fence = ""
		}
	}
	return strings.Join(out, "\n")
}

var tableDelimiterRe = regexp.MustCompile(`^\|?[\s:|-]*-[\s:|-]*\|?$`)
var htmlOnlyLineRe = regexp.MustCompile(`^(</?[a-zA-Z][^>]*>\s*)+$`)

// stripNonProseLines drops Markdown table rows, table delimiter rows, horizontal rules,
// HTML-only lines and container markers from a block, keeping only prose lines so a
// summary never exposes raw table syntax such as "| 阶段 | 域名 |".
func stripNonProseLines(block string) string {
	var kept []string
	for _, line := range strings.Split(block, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "|") || (strings.Count(t, "|") >= 2 && strings.HasSuffix(t, "|")) {
			continue
		}
		if tableDelimiterRe.MatchString(t) && strings.Contains(t, "-") {
			continue
		}
		if t == "---" || t == "***" || t == "___" || strings.HasPrefix(t, ":::") {
			continue
		}
		if htmlOnlyLineRe.MatchString(t) {
			continue
		}
		kept = append(kept, t)
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func ToPlaintext(source string) string {
	plain := formattingRe.ReplaceAllString(linkRe.ReplaceAllString(source, "$1"), "")
	return strings.Join(strings.Fields(plain), " ")
}

func slugify(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	replacer := strings.NewReplacer(
		" ", "-",
		"/", "-",
		"_", "-",
		".", "-",
		"(", "",
		")", "",
		"[", "",
		"]", "",
		"'", "",
		"\"", "",
		":", "",
		",", "",
	)
	value = replacer.Replace(value)
	for strings.Contains(value, "--") {
		value = strings.ReplaceAll(value, "--", "-")
	}
	return strings.Trim(value, "-")
}
