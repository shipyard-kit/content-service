package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type sourceLinks struct {
	files     fs.FS
	out       string
	report    *buildReport
	assets    map[string]bool
	pageByRel map[string]string
	err       error
}

var assetExtensions = []string{".avif", ".gif", ".ico", ".jpeg", ".jpg", ".png", ".svg", ".webp", ".pdf", ".mp4", ".webm", ".mp3"}

func (s *sourceLinks) resolve(source, destination string) string {
	target, err := url.Parse(destination)
	if err != nil {
		s.unresolved(source, destination)
		return ""
	}
	if target.Host != "" || target.Scheme != "" {
		switch target.Scheme {
		case "", "http", "https", "mailto", "tel":
			return destination
		default:
			s.unresolved(source, destination)
			return ""
		}
	}
	if target.Path == "" {
		return destination
	}

	// GitHub-style Markdown links can be relative to the article or to the
	// repository root. Check both, including paths copied from deeper drafts.
	var candidates []string
	if !strings.HasPrefix(target.Path, "/") {
		candidates = append(candidates, path.Join(path.Dir(source), target.Path))
	}
	repoPath := strings.TrimPrefix(target.Path, "/")
	for strings.HasPrefix(repoPath, "../") {
		repoPath = strings.TrimPrefix(repoPath, "../")
	}
	candidates = append(candidates, path.Clean(repoPath))
	for _, candidate := range candidates {
		if resolved := s.resolveCandidate(candidate); resolved != "" {
			if target.ForceQuery || target.RawQuery != "" {
				resolved += "?" + target.RawQuery
			}
			if target.Fragment != "" {
				resolved += "#" + target.EscapedFragment()
			}
			return resolved
		}
	}

	// These routes belong to the public site and are not knowledge files.
	for _, prefix := range []string{"/blogs", "/blog", "/docs", "/products", "/panel", "/download"} {
		if target.Path == prefix || strings.HasPrefix(target.Path, prefix+"/") {
			if path.Ext(target.Path) == "" || prefix == "/blogs" || prefix == "/blog" {
				return destination
			}
		}
	}
	if target.Path == "/" {
		return destination
	}
	s.unresolved(source, destination)
	return ""
}

func (s *sourceLinks) resolveCandidate(candidate string) string {
	if !fs.ValidPath(candidate) || candidate == "." {
		return ""
	}
	if route := s.report.Pages[candidate]; route != "" {
		return route
	}
	if route := s.pageByRel[candidate]; route != "" {
		return route
	}
	for _, index := range []string{"index.md", "README.md"} {
		if route := s.report.Pages[path.Join(candidate, index)]; route != "" {
			return route
		}
		if route := s.pageByRel[path.Join(candidate, index)]; route != "" {
			return route
		}
	}
	// Resolve shared media and cross-root CN/EN paths without duplicating binaries.
	candidates := []string{candidate}
	if strings.HasPrefix(candidate, "EN/content/") {
		candidates = append(candidates, "CN/content/"+strings.TrimPrefix(candidate, "EN/content/"))
	} else if strings.HasPrefix(candidate, "content/") && !strings.HasPrefix(candidate, "content/website/") {
		rest := strings.TrimPrefix(candidate, "content/")
		candidates = append(candidates, "CN/content/"+rest, "EN/content/"+rest)
	} else if strings.HasPrefix(candidate, "EN/docs/") {
		candidates = append(candidates, "CN/docs/"+strings.TrimPrefix(candidate, "EN/docs/"))
	} else if strings.HasPrefix(candidate, "docs/") {
		rest := strings.TrimPrefix(candidate, "docs/")
		candidates = append(candidates, "CN/docs/"+rest, "EN/docs/"+rest)
	}
	var resolvedPath string
	var info fs.FileInfo
	for _, c := range candidates {
		if !fs.ValidPath(c) {
			continue
		}
		if fi, err := fs.Stat(s.files, c); err == nil {
			resolvedPath = c
			info = fi
			break
		}
	}
	if info == nil {
		return ""
	}
	if info.Mode().IsRegular() && slices.Contains(assetExtensions, strings.ToLower(path.Ext(resolvedPath))) &&
		!strings.HasPrefix(resolvedPath, "content/website/") &&
		!strings.HasPrefix(resolvedPath, "CN/content/website/") &&
		!strings.HasPrefix(resolvedPath, "EN/content/website/") {
		// Emit canonical /blogs/media/content/... URLs even when source lives under CN/content/ or EN/content/.
		mediaRel := resolvedPath
		if strings.HasPrefix(mediaRel, "CN/content/") {
			mediaRel = "content/" + strings.TrimPrefix(mediaRel, "CN/content/")
		} else if strings.HasPrefix(mediaRel, "EN/content/") {
			mediaRel = "content/" + strings.TrimPrefix(mediaRel, "EN/content/")
		}
		if !s.assets[mediaRel] && s.err == nil {
			data, err := fs.ReadFile(s.files, resolvedPath)
			if err == nil {
				err = writeFile(s.out, filepath.ToSlash(filepath.Join("static", "media", mediaRel)), data)
			}
			if err != nil {
				s.err = err
				return ""
			}
			s.assets[mediaRel] = true
		}
		return "/blogs/media" + escapedPath(mediaRel)
	}
	view := "/blob/"
	if info.IsDir() {
		view = "/tree/"
	}
	return knowledgeURL + view + s.report.Revision + escapedPath(resolvedPath)
}

func (s *sourceLinks) unresolved(source, destination string) {
	message := fmt.Sprintf("%s -> %s", source, destination)
	if !slices.Contains(s.report.Unresolved, message) {
		s.report.Unresolved = append(s.report.Unresolved, message)
	}
}

func metadataImages(meta map[string]any) []string {
	var images []string
	for _, key := range []string{"images", "image", "cover"} {
		switch value := meta[key].(type) {
		case string:
			if value != "" {
				images = append(images, value)
			}
		case []any:
			for _, item := range value {
				if image, ok := item.(string); ok && image != "" {
					images = append(images, image)
				}
			}
		}
	}
	delete(meta, "image")
	delete(meta, "cover")
	return images
}

var (
	inlineLink    = regexp.MustCompile(`(!?\[([^\[\]\n]*)\]\([ \t]*)(<[^>\n]+>|[^\s)]+)([ \t]+(?:"[^"\n]*"|'[^'\n]*'))?[ \t]*\)`)
	referenceLink = regexp.MustCompile(`(?m)^([ \t]{0,3}\[[^\]\n]+\]:[ \t]*)(<[^>\n]+>|\S+)`)
	htmlLink      = regexp.MustCompile(`(?i)(\b(?:src|href)\s*=\s*)(?:"([^"]*)"|'([^']*)')`)
)

func rewriteLinks(body []byte, resolve func(string) string) []byte {
	// Code samples are copied byte-for-byte, even when they contain apparent
	// Markdown links. Goldmark supplies the block and inline code spans.
	tree := goldmark.DefaultParser().Parse(text.NewReader(body))
	type span struct{ start, end int }
	var code []span
	destinations := map[string]bool{}
	_ = ast.Walk(tree, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := node.(type) {
		case *ast.Link:
			destinations[string(node.Destination)] = true
		case *ast.Image:
			destinations[string(node.Destination)] = true
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			if lines := node.Lines(); lines.Len() > 0 {
				code = append(code, span{lines.At(0).Start, lines.At(lines.Len() - 1).Stop})
			}
		case *ast.CodeSpan:
			first, ok := node.FirstChild().(*ast.Text)
			last, endOK := node.LastChild().(*ast.Text)
			if ok && endOK {
				code = append(code, span{first.Segment.Start, last.Segment.Stop})
			}
		}
		return ast.WalkContinue, nil
	})

	type edit struct {
		span
		value string
	}
	var edits []edit
	for _, form := range []*regexp.Regexp{inlineLink, referenceLink, htmlLink} {
		for _, match := range form.FindAllSubmatchIndex(body, -1) {
			arg := 4
			if form == inlineLink {
				arg = 6
			}
			if form == htmlLink && match[arg] < 0 {
				arg = 6
			}
			start, end := match[arg], match[arg+1]
			inCode := slices.ContainsFunc(code, func(s span) bool {
				return s.start < end && start < s.end
			})
			if inCode {
				continue
			}
			raw := string(body[start:end])
			destination := strings.TrimSuffix(strings.TrimPrefix(raw, "<"), ">")
			if form != htmlLink && !destinations[destination] {
				continue
			}
			resolved := resolve(destination)
			if resolved == destination {
				continue
			}
			if resolved == "" && form == inlineLink {
				edits = append(edits, edit{span{match[0], match[1]}, string(body[match[4]:match[5]])})
				continue
			}
			if resolved == "" && form == referenceLink {
				// A reference with no destination remains readable as Markdown text.
				edits = append(edits, edit{span{match[0], match[1]}, ""})
				continue
			}
			if strings.HasPrefix(raw, "<") {
				resolved = "<" + resolved + ">"
			}
			edits = append(edits, edit{span{start, end}, resolved})
		}
	}
	slices.SortFunc(edits, func(a, b edit) int { return a.start - b.start })
	var output bytes.Buffer
	offset := 0
	for _, change := range edits {
		if change.start < offset {
			continue
		}
		output.Write(body[offset:change.start])
		output.WriteString(change.value)
		offset = change.end
	}
	output.Write(body[offset:])
	return output.Bytes()
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
