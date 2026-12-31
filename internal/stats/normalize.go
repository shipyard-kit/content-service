package stats

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
)

var allowedPrefixes = []string{"/docs/", "/blogs/", "/ebooks/"}

var canonicalHomeRedirects = map[string]string{
	"/docs":       "/docs/",
	"/blogs":      "/blogs/",
	"/ebooks":     "/ebooks/",
	"/docs/zh":    "/docs/",
	"/docs/zh/":   "/docs/",
	"/blogs/zh":   "/blogs/",
	"/blogs/zh/":  "/blogs/",
	"/ebooks/zh":  "/ebooks/",
	"/ebooks/zh/": "/ebooks/",
}

var excludedAssetExtensions = map[string]struct{}{
	".css": {}, ".js": {}, ".mjs": {}, ".cjs": {}, ".map": {},
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".svg": {},
	".webp": {}, ".avif": {}, ".ico": {}, ".bmp": {}, ".tiff": {},
	".json": {}, ".xml": {}, ".yaml": {}, ".yml": {}, ".toml": {},
	".woff": {}, ".woff2": {}, ".ttf": {}, ".eot": {}, ".otf": {},
	".pdf": {}, ".txt": {}, ".md": {}, ".csv": {}, ".rss": {},
	".zip": {}, ".gz": {}, ".tar": {}, ".wasm": {}, ".mp4": {},
	".webm": {}, ".mp3": {}, ".wav": {}, ".webmanifest": {},
}

// Normalizer canonicalizes content URL paths and folds legacy redirected paths.
type Normalizer struct {
	redirects map[string]string
}

// LoadNormalizer loads a redirects-map.json file (read-only) and returns a Normalizer.
func LoadNormalizer(redirectsMapPath string) (*Normalizer, error) {
	if strings.TrimSpace(redirectsMapPath) == "" {
		return NewNormalizer(nil), nil
	}
	data, err := os.ReadFile(redirectsMapPath)
	if err != nil {
		return nil, fmt.Errorf("read redirects map %q: %w", redirectsMapPath, err)
	}
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse redirects map %q: %w", redirectsMapPath, err)
	}
	return NewNormalizer(raw), nil
}

// NewNormalizer builds a Normalizer from an in-memory redirect map.
func NewNormalizer(redirects map[string]string) *Normalizer {
	m := make(map[string]string, len(redirects))
	for k, v := range redirects {
		nk := canonicalKey(k)
		nv := canonicalKey(v)
		if nk != "" && nv != "" {
			m[nk] = nv
		}
	}
	return &Normalizer{redirects: m}
}

// Normalize returns the canonical content path or ("", false) if the path should be excluded.
// CN and EN paths (e.g. /blogs/foo/ vs /blogs/en/foo/) are kept strictly separate.
func (n *Normalizer) Normalize(raw string) (string, bool) {
	p := cleanRawPath(raw)
	if p == "" {
		return "", false
	}

	// Follow legacy redirects before filtering (e.g. /ebooks/_print/... -> /docs/...).
	p = n.resolveRedirects(p)

	if !hasAllowedPrefix(p) {
		return "", false
	}
	if isInternalOrAssetPath(p) {
		return "", false
	}
	return enforceTrailingSlash(p), true
}

func cleanRawPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = u.Path
	}
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return ""
	}
	if decoded, err := url.PathUnescape(s); err == nil {
		s = decoded
	}
	if hasControlChars(s) {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	cleaned := collapseSlashes(s)
	if hasDotDotSegment(cleaned) {
		return ""
	}
	lower := strings.ToLower(cleaned)
	if strings.HasSuffix(lower, "/index.html") {
		cleaned = cleaned[:len(cleaned)-len("index.html")]
	} else if strings.HasSuffix(lower, "/index.htm") {
		cleaned = cleaned[:len(cleaned)-len("index.htm")]
	}
	if target, ok := canonicalHomeRedirects[cleaned]; ok {
		cleaned = target
	}
	return cleaned
}

func hasControlChars(s string) bool {
	for i := range len(s) {
		b := s[i]
		if b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func canonicalKey(raw string) string {
	p := cleanRawPath(raw)
	if p == "" {
		return ""
	}
	return enforceTrailingSlash(p)
}

func (n *Normalizer) resolveRedirects(p string) string {
	if n == nil || len(n.redirects) == 0 {
		return p
	}
	cur := enforceTrailingSlash(p)
	seen := make(map[string]struct{}, 4)
	for range 5 {
		if _, loop := seen[cur]; loop {
			break
		}
		seen[cur] = struct{}{}
		target, ok := n.redirects[cur]
		if !ok || target == "" {
			break
		}
		cur = target
	}
	return cur
}

func collapseSlashes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSlash := false
	for i := range len(s) {
		ch := s[i]
		if ch == '/' {
			if prevSlash {
				continue
			}
			prevSlash = true
		} else {
			prevSlash = false
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func hasAllowedPrefix(p string) bool {
	for _, prefix := range allowedPrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func isInternalOrAssetPath(p string) bool {
	for _, prefix := range allowedPrefixes {
		if strings.HasPrefix(p, prefix+"_api/") || p == prefix+"_api" {
			return true
		}
	}
	trimmed := strings.TrimRight(p, "/")
	if trimmed == "" {
		return true
	}
	ext := strings.ToLower(path.Ext(trimmed))
	if ext == "" {
		return false
	}
	_, excluded := excludedAssetExtensions[ext]
	return excluded
}

func enforceTrailingSlash(p string) string {
	if strings.HasSuffix(p, "/") {
		return p
	}
	return p + "/"
}

var knownAIBotSubstrings = []string{
	"gptbot",
	"oai-searchbot",
	"chatgpt-user",
	"claudebot",
	"claude-web",
	"anthropic-ai",
	"perplexitybot",
	"perplexity-user",
	"google-extended",
	"applebot-extended",
	"amazonbot",
	"bytespider",
	"ccbot",
	"cohere-ai",
	"diffbot",
	"facebookbot",
	"meta-externalagent",
	"meta-externalfetcher",
	"deepseekbot",
	"youbot",
	"duckassistbot",
	"mistralai-user",
}

// ClassifyBotCategory maps Cloudflare verifiedBotCategory and User-Agent to a stats source.
// Returns SourceCFAIBot, SourceCFCrawler, or "" when the request is not recognized as a bot.
func ClassifyBotCategory(verifiedBotCategory, userAgent string) string {
	cat := strings.ToLower(strings.TrimSpace(verifiedBotCategory))
	switch cat {
	case "ai crawler", "ai assistant", "ai search":
		return SourceCFAIBot
	case "":
		// Fall through to known AI bot User-Agent check.
	default:
		return SourceCFCrawler
	}

	ua := strings.ToLower(userAgent)
	for _, needle := range knownAIBotSubstrings {
		if strings.Contains(ua, needle) {
			return SourceCFAIBot
		}
	}
	return ""
}
