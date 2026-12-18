package main

import "strings"

// Remove definitions and their leading blank lines while retaining standalone
// comments, including comments introducing the next section.
func removeSection(text string, section *tomlSection) []textEdit {
	edits := []textEdit{{section.start, section.headerEnd, ""}}
	pos := section.headerEnd
	for _, entry := range section.entries {
		end := leadingBlankEnd(text, pos, entry.start)
		if end > pos {
			edits = append(edits, textEdit{pos, end, ""})
		}
		edits = append(edits, textEdit{entry.start, entry.end, ""})
		pos = entry.end
	}
	if end := leadingBlankEnd(text, pos, section.end); end > pos {
		edits = append(edits, textEdit{pos, end, ""})
	}
	return edits
}

func leadingBlankEnd(text string, start, end int) int {
	for start < end {
		next := lineEnd(text, start)
		if next > end || strings.TrimSpace(text[start:next]) != "" {
			break
		}
		start = next
	}
	return start
}

func trailingBlankStart(text string) int {
	end := len(text)
	for end > 0 {
		line := end
		if text[line-1] == '\n' {
			line--
		}
		start := strings.LastIndexByte(text[:line], '\n') + 1
		if strings.TrimSpace(text[start:end]) != "" {
			break
		}
		end = start
	}
	return end
}
