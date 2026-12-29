package mcp

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	validEntities = []string{"xworkmate", "xconnect", "xconnect-zero", "open-platform", "platform-services"}
	validDocTypes = []string{"whitepaper", "solution", "guide", "architecture", "runbook", "blog", "reference", "internal"}
	validStatuses = []string{"published", "draft", "review", "archived", "internal"}
	genericTitles = []string{"概述", "架构", "部署", "faq", "欢迎页", "overview", "architecture", "deployment", "readme"}
	headingLineRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)
)

type Heading struct {
	Level int    `json:"level"`
	Title string `json:"title"`
	Line  int    `json:"line"`
}

type SchemaReport struct {
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ParseMarkdownDocument splits YAML frontmatter and markdown body.
func ParseMarkdownDocument(raw string) (map[string]any, string, bool, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return map[string]any{}, normalized, false, nil
	}
	rest := normalized[4:]
	endIdx := strings.Index(rest, "\n---\n")
	endLen := 5
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
			endLen = 4
		} else {
			return map[string]any{}, normalized, false, nil
		}
	}
	fmRaw := rest[:endIdx]
	body := rest[endIdx+endLen:]
	body = strings.TrimPrefix(body, "\n")

	meta := map[string]any{}
	if strings.TrimSpace(fmRaw) != "" {
		if err := yaml.Unmarshal([]byte(fmRaw), &meta); err != nil {
			return nil, "", true, fmt.Errorf("parse YAML frontmatter: %w", err)
		}
	}
	if meta == nil {
		meta = map[string]any{}
	}
	return meta, body, true, nil
}

// preferredKeyOrder keeps frontmatter readable and consistent with CONTENT_SCHEMA.md.
var preferredKeyOrder = []string{
	"title", "linkTitle", "description", "entity", "doc_type", "lang",
	"slug", "canonical", "status", "draft", "weight", "updated", "date",
	"author", "noindex", "categories", "tags",
}

// SerializeMarkdownDocument writes ordered YAML frontmatter + body.
func SerializeMarkdownDocument(meta map[string]any, body string) (string, error) {
	if len(meta) == 0 {
		return body, nil
	}

	root := &yaml.Node{Kind: yaml.MappingNode}
	added := map[string]bool{}
	appendKey := func(k string) error {
		v, ok := meta[k]
		if !ok || v == nil {
			return nil
		}
		var valNode yaml.Node
		if err := valNode.Encode(v); err != nil {
			return fmt.Errorf("encode frontmatter key %q: %w", k, err)
		}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: k},
			&valNode,
		)
		added[k] = true
		return nil
	}

	for _, k := range preferredKeyOrder {
		if err := appendKey(k); err != nil {
			return "", err
		}
	}

	extraKeys := make([]string, 0, len(meta))
	for k := range meta {
		if !added[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	slices.Sort(extraKeys)
	for _, k := range extraKeys {
		if err := appendKey(k); err != nil {
			return "", err
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return "", err
	}
	_ = enc.Close()

	fmText := strings.TrimRight(buf.String(), "\n")
	cleanBody := strings.TrimLeft(body, "\n")
	if cleanBody != "" && !strings.HasSuffix(cleanBody, "\n") {
		cleanBody += "\n"
	}
	return fmt.Sprintf("---\n%s\n---\n\n%s", fmText, cleanBody), nil
}

// ExtractHeadings parses ATX markdown headings outside fenced code blocks.
func ExtractHeadings(body string) []Heading {
	var headings []Heading
	inFence := false
	for idx, rawLine := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "\x60\x60\x60") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		m := headingLineRe.FindStringSubmatch(trimmed)
		if m != nil {
			headings = append(headings, Heading{
				Level: len(m[1]),
				Title: strings.TrimSpace(m[2]),
				Line:  idx + 1,
			})
		}
	}
	return headings
}

// ValidateArticle checks CONTENT_SCHEMA.md rules for a repo-relative path, frontmatter, and body.
func ValidateArticle(cleanRel string, meta map[string]any, body string) SchemaReport {
	report := SchemaReport{Valid: true}
	addErr := func(msg string) {
		report.Valid = false
		report.Errors = append(report.Errors, msg)
	}
	addWarn := func(msg string) {
		report.Warnings = append(report.Warnings, msg)
	}

	base := path.Base(cleanRel)
	if cjkRe.MatchString(cleanRel) {
		addWarn(fmt.Sprintf("path %q contains CJK characters; CONTENT_SCHEMA recommends English kebab-case filenames", cleanRel))
	}
	if !strings.EqualFold(base, "README.md") && !strings.EqualFold(base, "_index.md") && !strings.EqualFold(base, "index.md") {
		if !kebabFileRe.MatchString(base) {
			addWarn(fmt.Sprintf("filename %q does not match lowercase kebab-case (<topic>.md or legacy <topic>.zh.md / <topic>.en.md)", base))
		}
	}

	title := strings.TrimSpace(asString(meta["title"]))
	if title == "" {
		addErr("frontmatter 'title' is required")
	} else if slices.Contains(genericTitles, strings.ToLower(title)) {
		addWarn(fmt.Sprintf("title %q is too generic; include entity + core capability + doc type", title))
	}

	if strings.TrimSpace(asString(meta["description"])) == "" {
		addWarn("frontmatter 'description' is recommended for cards, meta description, and AI retrieval")
	}

	if entity := strings.TrimSpace(asString(meta["entity"])); entity != "" {
		if !slices.Contains(validEntities, entity) {
			addWarn(fmt.Sprintf("entity %q is not in standard set (%s)", entity, strings.Join(validEntities, ", ")))
		}
	} else if sectionOfPath(cleanRel) == "docs" {
		addWarn("frontmatter 'entity' is recommended for docs (xworkmate | xconnect | xconnect-zero | open-platform | platform-services)")
	}

	if docType := strings.TrimSpace(asString(meta["doc_type"])); docType != "" {
		if !slices.Contains(validDocTypes, docType) {
			addWarn(fmt.Sprintf("doc_type %q is not in standard set (%s)", docType, strings.Join(validDocTypes, ", ")))
		}
	}

	if lang := strings.TrimSpace(asString(meta["lang"])); lang != "" && lang != "zh" && lang != "en" {
		addWarn(fmt.Sprintf("lang %q should be 'zh' or 'en'", lang))
	}

	if status := strings.TrimSpace(asString(meta["status"])); status != "" {
		if !slices.Contains(validStatuses, status) {
			addWarn(fmt.Sprintf("status %q is not in standard set (%s)", status, strings.Join(validStatuses, ", ")))
		}
	}

	if slug := strings.TrimSpace(asString(meta["slug"])); slug != "" {
		if cjkRe.MatchString(slug) || strings.HasSuffix(strings.ToLower(slug), ".zh") || strings.HasSuffix(strings.ToLower(slug), ".en") {
			addErr(fmt.Sprintf("slug %q must be English kebab-case without language suffix", slug))
		}
	}

	headings := ExtractHeadings(body)
	h1Count := 0
	for _, h := range headings {
		if h.Level == 1 {
			h1Count++
		}
	}
	if h1Count > 1 {
		addWarn(fmt.Sprintf("document has %d H1 headings; CONTENT_SCHEMA recommends exactly one H1", h1Count))
	}

	return report
}

// PatchMarkdownSection replaces the content under a heading matching targetHeading
// (keeping the heading line itself and stopping before the next heading of equal or higher level).
func PatchMarkdownSection(body, targetHeading, newSectionContent string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	want := strings.ToLower(strings.TrimSpace(strings.TrimLeft(targetHeading, "# ")))
	if want == "" {
		return "", fmt.Errorf("section_heading is required for patch_section mode")
	}

	startLine := -1
	startLevel := 0
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "\x60\x60\x60") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		m := headingLineRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		level := len(m[1])
		headingText := strings.ToLower(strings.TrimSpace(m[2]))
		if startLine < 0 {
			if headingText == want {
				startLine = i
				startLevel = level
			}
		} else if level <= startLevel {
			endLine := i
			return spliceSection(lines, startLine, endLine, newSectionContent), nil
		}
	}
	if startLine < 0 {
		return "", fmt.Errorf("heading %q not found in article", targetHeading)
	}
	return spliceSection(lines, startLine, len(lines), newSectionContent), nil
}

func spliceSection(lines []string, headingIdx, endIdx int, newContent string) string {
	var out []string
	out = append(out, lines[:headingIdx+1]...)
	out = append(out, "")
	cleanNew := strings.Trim(strings.ReplaceAll(newContent, "\r\n", "\n"), "\n")
	if cleanNew != "" {
		out = append(out, strings.Split(cleanNew, "\n")...)
	}
	if endIdx < len(lines) {
		out = append(out, "")
		out = append(out, lines[endIdx:]...)
	}
	result := strings.Join(out, "\n")
	if !strings.HasSuffix(result, "\n") {
		result += "\n"
	}
	return result
}

// BuildSimpleDiff returns a compact line-level diff preview for dry_run responses.
func BuildSimpleDiff(path string, before, after string) string {
	if before == after {
		return "(no changes)"
	}
	oldLines := strings.Split(strings.ReplaceAll(before, "\r\n", "\n"), "\n")
	newLines := strings.Split(strings.ReplaceAll(after, "\r\n", "\n"), "\n")

	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", path, path)

	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	ctxStart := max(0, prefix-2)
	ctxOldEnd := min(len(oldLines), oldEnd+2)
	ctxNewEnd := min(len(newLines), newEnd+2)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", ctxStart+1, ctxOldEnd-ctxStart, ctxStart+1, ctxNewEnd-ctxStart)

	for i := ctxStart; i < prefix; i++ {
		fmt.Fprintf(&b, " %s\n", oldLines[i])
	}
	for i := prefix; i < oldEnd; i++ {
		fmt.Fprintf(&b, "-%s\n", oldLines[i])
	}
	for i := prefix; i < newEnd; i++ {
		fmt.Fprintf(&b, "+%s\n", newLines[i])
	}
	for i := oldEnd; i < ctxOldEnd; i++ {
		fmt.Fprintf(&b, " %s\n", oldLines[i])
	}
	return b.String()
}
