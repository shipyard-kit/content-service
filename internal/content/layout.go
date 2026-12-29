package content

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// LangRoot describes a top-level content directory (either CN/<section>,
// EN/<section>, or legacy root <section>).
type LangRoot struct {
	Lang   string // "zh", "en", or "" for legacy flat layout
	RelDir string // repo-relative slash path, e.g. "CN/docs", "EN/docs", "docs"
}

// SplitLangRoot strips an optional top-level CN/ or EN/ directory prefix.
// It returns the canonical language ("zh" or "en"), the remaining relative path,
// and whether a top-level language prefix was present.
func SplitLangRoot(relSlash string) (lang, subRel string, hasLangRoot bool) {
	p := strings.TrimPrefix(filepath.ToSlash(relSlash), "./")
	p = strings.TrimPrefix(p, "/")
	switch {
	case strings.HasPrefix(p, "CN/"):
		return "zh", strings.TrimPrefix(p, "CN/"), true
	case strings.HasPrefix(p, "EN/"):
		return "en", strings.TrimPrefix(p, "EN/"), true
	case p == "CN":
		return "zh", "", true
	case p == "EN":
		return "en", "", true
	default:
		return "", p, false
	}
}

// ContentRoots returns the active source roots for a section ("docs", "content",
// or "ebooks"). When either CN/<section> or EN/<section> exists, those top-level
// language roots are used; otherwise it falls back to the legacy root <section>.
func ContentRoots(repoPath, section string) []LangRoot {
	var roots []LangRoot
	for _, spec := range []LangRoot{
		{Lang: "zh", RelDir: path.Join("CN", section)},
		{Lang: "en", RelDir: path.Join("EN", section)},
	} {
		if info, err := os.Stat(filepath.Join(repoPath, filepath.FromSlash(spec.RelDir))); err == nil && info.IsDir() {
			roots = append(roots, spec)
		}
	}
	if len(roots) > 0 {
		return roots
	}
	legacy := filepath.Join(repoPath, section)
	if info, err := os.Stat(legacy); err == nil && info.IsDir() {
		return []LangRoot{{Lang: "", RelDir: section}}
	}
	return nil
}

// DocsNavPaths returns the navigation YAML path for each available language,
// preferring CN/docs/navigation.yaml and EN/docs/navigation.yaml and falling
// back to legacy docs/navigation.{zh,en,}.yaml.
func DocsNavPaths(repoPath string) map[string]string {
	candidates := map[string][]string{
		"zh":      {"CN/docs/navigation.yaml", "docs/navigation.zh.yaml"},
		"en":      {"EN/docs/navigation.yaml", "docs/navigation.en.yaml"},
		"default": {"docs/navigation.yaml"},
	}
	out := map[string]string{}
	for lang, rels := range candidates {
		for _, rel := range rels {
			if info, err := os.Stat(filepath.Join(repoPath, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
				out[lang] = rel
				break
			}
		}
	}
	return out
}

// DocsNavWritePath returns the preferred repo-relative navigation YAML path for
// writing/updating ("CN/docs/navigation.yaml" / "EN/docs/navigation.yaml" when
// the CN/EN layout exists, else legacy "docs/navigation.<lang>.yaml").
func DocsNavWritePath(repoPath, lang string) string {
	dir := "CN/docs"
	if lang == "en" {
		dir = "EN/docs"
	}
	newRel := path.Join(dir, "navigation.yaml")
	if info, err := os.Stat(filepath.Join(repoPath, filepath.FromSlash(newRel))); err == nil && !info.IsDir() {
		return newRel
	}
	if len(ContentRoots(repoPath, "docs")) > 0 {
		if roots := ContentRoots(repoPath, "docs"); roots[0].Lang != "" {
			return newRel
		}
	}
	return path.Join("docs", "navigation."+lang+".yaml")
}

// EbooksCatalogPath returns the repo-relative catalog.json path for the given
// language ("zh" or "en"), preferring <CN|EN>/ebooks/catalog.json and falling
// back to legacy ebooks/catalog.json. For "en", returns "" if only a ZH catalog
// exists unless fallbackToZH is true.
func EbooksCatalogPath(repoPath, lang string, fallbackToZH bool) string {
	var candidates []string
	if lang == "en" {
		candidates = []string{"EN/ebooks/catalog.json"}
		if fallbackToZH {
			candidates = append(candidates, "CN/ebooks/catalog.json", "ebooks/catalog.json")
		}
	} else {
		candidates = []string{"CN/ebooks/catalog.json", "ebooks/catalog.json"}
	}
	for _, rel := range candidates {
		if info, err := os.Stat(filepath.Join(repoPath, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			return rel
		}
	}
	return ""
}

// EbooksCoversDir returns the absolute path to the shared ebooks covers directory,
// checking repo-root ebooks/covers first, then CN/ebooks/covers.
func EbooksCoversDir(repoPath string) string {
	for _, rel := range []string{"ebooks/covers", "CN/ebooks/covers"} {
		abs := filepath.Join(repoPath, filepath.FromSlash(rel))
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs
		}
	}
	return ""
}
