package main

import (
	"bytes"
	"strings"
)

// normalizeColonFences converts publisher-style ::: fences into CommonMark fences.
func normalizeColonFences(body []byte) []byte {
	nl := []byte{10}
	lines := bytes.Split(body, nl)
	var out [][]byte
	inFence := false
	var fenceMarker byte
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := bytes.TrimSpace(line)

		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') && bytes.Count(trimmed[:3], trimmed[:1]) == 3 {
			if !inFence {
				inFence, fenceMarker = true, trimmed[0]
			} else if trimmed[0] == fenceMarker {
				inFence = false
			}
			out = append(out, line)
			i++
			continue
		}
		if inFence {
			out = append(out, line)
			i++
			continue
		}

		if !bytes.HasPrefix(trimmed, []byte(":::")) {
			out = append(out, line)
			i++
			continue
		}

		kind := strings.TrimSpace(string(trimmed[3:]))
		kindLower := strings.ToLower(kind)
		i++
		var block [][]byte
		for i < len(lines) {
			t := bytes.TrimSpace(lines[i])
			if bytes.Equal(t, []byte(":::")) {
				i++
				break
			}
			block = append(block, lines[i])
			i++
		}

		switch {
		case kindLower == "code" || strings.HasPrefix(kindLower, "code "):
			lang := ""
			if len(block) > 0 {
				first := bytes.TrimSpace(block[0])
				if bytes.Equal(first, []byte("# mermaid")) || bytes.Equal(bytes.ToLower(first), []byte("#mermaid")) {
					lang = "mermaid"
					block = block[1:]
				}
			}
			open := append([]byte{'`', '`', '`'}, []byte(lang)...)
			closeFence := []byte{'`', '`', '`'}
			out = append(out, open)
			out = append(out, block...)
			out = append(out, closeFence)
		case kindLower == "warn" || strings.HasPrefix(kindLower, "warn ") ||
			kindLower == "tip" || strings.HasPrefix(kindLower, "tip ") ||
			kindLower == "note" || strings.HasPrefix(kindLower, "note "):
			label := strings.TrimSpace(kind)
			if label == "" {
				label = "note"
			}
			out = append(out, []byte("> **"+label+"**"))
			if len(block) == 0 {
				out = append(out, []byte(">"))
			}
			for _, bl := range block {
				if len(bytes.TrimSpace(bl)) == 0 {
					out = append(out, []byte(">"))
				} else {
					out = append(out, append([]byte("> "), bl...))
				}
			}
		case kindLower == "table" || strings.HasPrefix(kindLower, "table"):
			out = append(out, block...)
		default:
			out = append(out, block...)
		}
	}
	return bytes.Join(out, nl)
}
