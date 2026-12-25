package main

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

// Goldmark allows inline HTML for OINK formatting. Knowledge must remain
// passive because the generated HTML shares the console application's origin.
func validateSourceHTML(body []byte) error {
	if bytes.Contains(body, []byte("{{<")) || bytes.Contains(body, []byte("{{%")) {
		return fmt.Errorf("Hugo shortcode syntax is not allowed in imported Markdown")
	}
	tree := goldmark.DefaultParser().Parse(text.NewReader(body))
	return ast.Walk(tree, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var raw []byte
		switch value := node.(type) {
		case *ast.RawHTML:
			raw = value.Segments.Value(body)
		case *ast.HTMLBlock:
			raw = value.Lines().Value(body)
		default:
			return ast.WalkContinue, nil
		}
		tokenizer := html.NewTokenizer(bytes.NewReader(raw))
		for {
			switch tokenizer.Next() {
			case html.ErrorToken:
				if err := tokenizer.Err(); err != io.EOF {
					return ast.WalkStop, err
				}
				return ast.WalkContinue, nil
			case html.StartTagToken, html.SelfClosingTagToken:
				token := tokenizer.Token()
				switch token.Data {
				case "script", "iframe", "object", "embed", "form", "style", "meta", "link", "base", "svg", "math", "template":
					return ast.WalkStop, fmt.Errorf("active HTML element <%s>", token.Data)
				}
				for _, attr := range token.Attr {
					if strings.HasPrefix(attr.Key, "on") || attr.Key == "srcdoc" {
						return ast.WalkStop, fmt.Errorf("active HTML attribute %s", attr.Key)
					}
					if attr.Key == "src" || attr.Key == "href" {
						destination, err := url.Parse(strings.TrimSpace(attr.Val))
						if err != nil || (destination.Scheme != "" && destination.Scheme != "https" && destination.Scheme != "http" && destination.Scheme != "mailto") {
							return ast.WalkStop, fmt.Errorf("unsafe HTML %s URI", attr.Key)
						}
					}
				}
			}
		}
	})
}
