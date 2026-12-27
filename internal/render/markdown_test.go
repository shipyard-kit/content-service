package render

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRenderMarkdownKeepsMermaidCodeBlockForClientRendering(t *testing.T) {
	html, _, _, _, err := RenderMarkdown("```mermaid\nflowchart LR\n  A --> B\n```")
	if err != nil {
		t.Fatalf("RenderMarkdown() error = %v", err)
	}
	if !strings.Contains(html, `class="language-mermaid"`) {
		t.Fatalf("expected Mermaid language class in rendered HTML, got %q", html)
	}
}

func TestExtractExcerptTruncatesAtRuneBoundary(t *testing.T) {
	source := "# Title\n\n" + strings.Repeat("汉", 75)
	result := ExtractExcerpt(source)
	if !utf8.ValidString(result) || result != strings.Repeat("汉", 73)+"..." {
		t.Fatalf("invalid excerpt at byte boundary: %q", result)
	}
}

func TestExtractExcerptSkipsMarkdownTablesAndCode(t *testing.T) {
	source := "# 公司主页与产品核验规范\n\n| 阶段 | 域名 | 说明 |\n| --- | --- | --- |\n| 1 | example.com | 核验 |\n\n```bash\n# not a summary\n```\n\n公司主页、产品矩阵与第三方合规审核规范说明。\n"
	got := ExtractExcerpt(source)
	if got != "公司主页、产品矩阵与第三方合规审核规范说明。" {
		t.Fatalf("expected prose excerpt without table or code, got %q", got)
	}
}

func TestExtractExcerptKeepsProseBesideTableRows(t *testing.T) {
	source := "# 标题\n\n正文摘要在表格之前。\n| 列 A | 列 B |\n| --- | --- |\n"
	if got := ExtractExcerpt(source); got != "正文摘要在表格之前。" {
		t.Fatalf("expected prose kept, got %q", got)
	}
	if got := ExtractExcerpt("# 只有表格\n\n| A | B |\n| --- | --- |\n"); got != "" {
		t.Fatalf("expected empty excerpt for table-only body, got %q", got)
	}
}
