package main

import (
	"fmt"
	"slices"
	"strings"
)

// Expand inline tables that can contain both shared and local-only keys so a
// local state field cannot be copied as part of a shared value.
func expandStateInlineTables(doc *tomlDocument) (*tomlDocument, error) {
	var result strings.Builder
	pos := 0
	for _, section := range doc.sections {
		for _, entry := range section.entries {
			if !(slices.Equal(entry.path, []string{"tui"}) || slices.Equal(entry.path, []string{"hooks"})) || doc.text[entry.value] != '{' {
				continue
			}
			fields, err := inlineFields(doc.text[entry.value:entry.valueEnd])
			if err != nil {
				return nil, err
			}
			if len(fields) == 0 {
				continue
			}
			result.WriteString(doc.text[pos:entry.start])
			prefix := entry.path[len(section.path):]
			newline := "\n"
			if strings.HasSuffix(doc.text[entry.start:entry.end], "\r\n") {
				newline = "\r\n"
			}
			for i, field := range fields {
				if i > 0 {
					result.WriteString(newline)
				}
				result.WriteString(formatKey(append(slices.Clone(prefix), field.path...)))
				result.WriteString(" = ")
				result.WriteString(field.value)
			}
			pos = entry.valueEnd
		}
	}
	if pos == 0 {
		return doc, nil
	}
	result.WriteString(doc.text[pos:])
	return parseTOML(result.String())
}

type inlineField struct {
	path  []string
	value string
}

func inlineFields(text string) ([]inlineField, error) {
	var fields []inlineField
	for pos := 1; pos < len(text)-1; {
		for pos < len(text)-1 && horizontal(text[pos]) {
			pos++
		}
		if pos == len(text)-1 {
			break
		}
		path, start, err := scanKey(text, pos, '=')
		if err != nil {
			return nil, err
		}
		end, err := inlineValueEnd(text, start)
		if err != nil {
			return nil, err
		}
		fields = append(fields, inlineField{path, strings.TrimSpace(text[start:end])})
		pos = end + 1
	}
	return fields, nil
}

func inlineValueEnd(text string, start int) (int, error) {
	depth := 0
	for pos := start; pos < len(text); pos++ {
		switch text[pos] {
		case '"', '\'':
			end, err := scanString(text, pos)
			if err != nil {
				return 0, err
			}
			pos = end - 1
		case '[', '{':
			depth++
		case ']', '}':
			if depth == 0 {
				return pos, nil
			}
			depth--
		case ',':
			if depth == 0 {
				return pos, nil
			}
		case '#':
			pos = lineEnd(text, pos) - 1
		}
	}
	return 0, fmt.Errorf("unterminated inline table")
}
