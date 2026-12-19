package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type tomlDocument struct {
	text     string
	sections []*tomlSection
}

type tomlSection struct {
	path                  []string
	context               string
	start, headerEnd, end int
	entries               []*tomlEntry
}

type tomlEntry struct {
	path                        []string
	context                     string
	start, end, value, valueEnd int
}

func pathID(path []string) string {
	if len(path) == 0 {
		return "[]"
	}
	encoded, _ := json.Marshal(path)
	return string(encoded)
}

func (s *tomlSection) id() string { return s.context + pathID(s.path) }
func (e *tomlEntry) id() string   { return e.context + pathID(e.path) }

func isPrefix(prefix, path []string) bool {
	return len(prefix) <= len(path) && slices.Equal(prefix, path[:len(prefix)])
}

func excluded(path []string) bool {
	for _, prefix := range [][]string{
		{"model"}, {"model_reasoning_effort"},
		{"projects"}, {"hooks", "state"}, {"tui", "screen_reader_detection_done"},
		{"tui", "recap_2026_seen"}, {"tui", "model_availability_nux"},
	} {
		if isPrefix(prefix, path) {
			return true
		}
	}
	return false
}

// Array tables are identified by their occurrence within their parent array.
type arrayContext struct {
	path []string
	id   string
}

func contextFor(path []string, active []arrayContext) string {
	context := ""
	for _, item := range active {
		if isPrefix(item.path, path) && len(item.id) > len(context) {
			context = item.id
		}
	}
	return context
}

func parseTOML(text string) (*tomlDocument, error) {
	doc := &tomlDocument{text: text}
	pos := 0
	if strings.HasPrefix(text, "\ufeff") {
		pos = len("\ufeff")
	}
	section := &tomlSection{start: pos, headerEnd: pos}
	doc.sections = append(doc.sections, section)
	var active []arrayContext
	counts := map[string]int{}
	for pos < len(text) {
		start := pos
		for pos < len(text) && horizontal(text[pos]) {
			pos++
		}
		if pos == len(text) {
			break
		}
		if text[pos] == '#' || text[pos] == '\n' {
			pos = lineEnd(text, pos)
			continue
		}
		if text[pos] == '[' {
			array := strings.HasPrefix(text[pos:], "[[")
			pos++
			if array {
				pos++
			}
			path, end, err := scanKey(text, pos, ']')
			if err != nil || (array && (end == len(text) || text[end] != ']')) {
				return nil, fmt.Errorf("invalid table at byte %d", start)
			}
			if array {
				end++
				active = slices.DeleteFunc(active, func(item arrayContext) bool { return isPrefix(path, item.path) })
				key := contextFor(path, active) + pathID(path)
				counts[key]++
				active = append(active, arrayContext{path, fmt.Sprintf("%s#%d/", key, counts[key])})
			}
			section.end = start
			pos, err = statementEnd(text, end)
			if err != nil {
				return nil, err
			}
			section = &tomlSection{path: path, context: contextFor(path, active), start: start, headerEnd: pos}
			doc.sections = append(doc.sections, section)
			continue
		}
		key, value, err := scanKey(text, pos, '=')
		if err != nil {
			return nil, fmt.Errorf("key at byte %d: %w", start, err)
		}
		for value < len(text) && horizontal(text[value]) {
			value++
		}
		end, err := scanValue(text, value)
		if err != nil || end == value {
			return nil, fmt.Errorf("invalid value at byte %d", value)
		}
		pos, err = statementEnd(text, end)
		if err != nil {
			return nil, err
		}
		path := append(slices.Clone(section.path), key...)
		section.entries = append(section.entries, &tomlEntry{path, section.context, start, pos, value, end})
	}
	section.end = len(text)
	return doc, nil
}
