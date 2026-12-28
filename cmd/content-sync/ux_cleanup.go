package main

import (
	"bytes"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	mdImagePattern       = regexp.MustCompile(`(!\[[^\]]*\]\()([^)\s]+)(\s+"[^"]*")?\)`)
	mdBadgeImagePattern  = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdLicenseLinkPattern = regexp.MustCompile(`\[[^\]]*\]\((?:\.*/)?LICENSE[^)]*\)`)
)

// cleanPublicSummary strips badge/image markdown, emphasis markers, and other card noise.
func cleanPublicSummary(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = mdBadgeImagePattern.ReplaceAllString(s, "")
	s = mdLicenseLinkPattern.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSpace(s)
	if isBoilerplateSummary(s) || isNoisyDocSummary(s) {
		return ""
	}
	if strings.Contains(s, "/LICENSE") || strings.Contains(strings.ToLower(s), "license-mitnc") {
		return ""
	}
	if utf8.RuneCountInString(s) > 220 {
		s = string([]rune(s)[:219]) + "…"
	}
	return s
}

func preferSpecificBlogImages(images []string, body []byte) []string {
	if len(images) == 0 {
		if first := firstMarkdownImage(body); first != "" && !strings.Contains(first, "cover-column.") {
			return []string{first}
		}
		return images
	}
	specific := make([]string, 0, len(images))
	hasPlaceholder := false
	for _, img := range images {
		if strings.Contains(img, "cover-column.") {
			hasPlaceholder = true
			continue
		}
		specific = append(specific, img)
	}
	if len(specific) > 0 {
		return specific
	}
	if !hasPlaceholder {
		return images
	}
	if first := firstMarkdownImage(body); first != "" && !strings.Contains(first, "cover-column.") {
		return []string{first}
	}
	return images
}

func firstMarkdownImage(body []byte) string {
	for _, match := range mdImagePattern.FindAllSubmatch(body, -1) {
		if len(match) < 3 {
			continue
		}
		dest := string(match[2])
		if dest == "" {
			continue
		}
		return dest
	}
	return ""
}

func stripLeadingDuplicateCoverImage(body []byte, images []string) []byte {
	if len(images) == 0 || len(body) == 0 {
		return body
	}
	coverKeys := map[string]bool{}
	for _, img := range images {
		base := path.Base(strings.Split(img, "?")[0])
		if base != "" {
			coverKeys[base] = true
		}
	}
	leading := bytes.TrimLeft(body, string([]byte{13, 10}))
	lines := bytes.Split(leading, []byte{10})
	idx := 0
	for idx < len(lines) {
		trimmed := bytes.TrimSpace(lines[idx])
		if len(trimmed) == 0 || bytes.HasPrefix(trimmed, []byte(">")) {
			idx++
			continue
		}
		break
	}
	if idx >= len(lines) {
		return body
	}
	m := mdImagePattern.FindSubmatch(lines[idx])
	if m == nil {
		return body
	}
	dest := string(m[2])
	if !coverKeys[path.Base(strings.Split(dest, "?")[0])] {
		return body
	}
	rest := append([][]byte{}, lines[:idx]...)
	rest = append(rest, lines[idx+1:]...)
	return bytes.TrimLeft(bytes.Join(rest, []byte{10}), string([]byte{13, 10}))
}
