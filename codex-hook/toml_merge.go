package main

import (
	"slices"
	"strings"
)

type textEdit struct {
	start, end int
	text       string
}

func mergeTOML(src, dst *tomlDocument, pull bool) string {
	sourceEntries := map[string]*tomlEntry{}
	sourceSections := map[string]*tomlSection{}
	stateOnlySections := map[string]bool{}
	for _, section := range src.sections {
		if excluded(section.path) {
			continue
		}
		shared := len(section.entries) == 0
		for _, entry := range section.entries {
			if !excluded(entry.path) {
				sourceEntries[entry.id()] = entry
				shared = true
			}
		}
		if shared {
			sourceSections[section.id()] = section
		} else {
			stateOnlySections[section.id()] = true
		}
	}
	var edits []textEdit
	destinationSections := map[string]*tomlSection{}
	matched := map[string]bool{}
	for _, section := range dst.sections {
		id := section.id()
		if !pull && len(section.path) > 0 && (excluded(section.path) || stateOnlySections[id] || sourceSections[id] == nil && !hasSourceEntries(section, sourceEntries)) {
			edits = append(edits, removeSection(dst.text, section)...)
			continue
		}
		destinationSections[section.id()] = section
		for _, entry := range section.entries {
			source := sourceEntries[entry.id()]
			if source != nil {
				matched[entry.id()] = true
				value := src.text[source.value:source.valueEnd]
				if dst.text[entry.value:entry.valueEnd] != value {
					edits = append(edits, textEdit{entry.value, entry.valueEnd, value})
				}
			} else if !pull {
				edits = append(edits, textEdit{entry.start, entry.end, ""})
			}
		}
	}
	// Insertions at the same offset retain source order.
	insertions := map[int]string{}
	newline := "\n"
	if strings.Contains(dst.text, "\r\n") {
		newline = "\r\n"
	}
	for _, section := range src.sections {
		if excluded(section.path) {
			continue
		}
		target := destinationSections[section.id()]
		if target == nil {
			target = dottedOwner(section, dst.sections, destinationSections)
		}
		if target == nil {
			// New child tables must follow the correct array occurrence.
			pos := newSectionPosition(section, dst)
			var addition strings.Builder
			addition.WriteString(newline)
			addition.WriteString(src.text[section.start:section.headerEnd])
			for _, entry := range section.entries {
				if !excluded(entry.path) && !matched[entry.id()] {
					addition.WriteString(terminated(src.text[entry.start:entry.end], newline))
				}
			}
			// If every leaf already exists as a dotted key, no header is needed.
			if len(section.entries) == 0 || addition.Len() > len(newline)+section.headerEnd-section.start {
				insertions[pos] += terminated(addition.String(), newline)
			}
			continue
		}
		for _, entry := range section.entries {
			if excluded(entry.path) || matched[entry.id()] {
				continue
			}
			owner := target
			for _, candidate := range dst.sections {
				if destinationSections[candidate.id()] != nil && candidate.context == entry.context && len(candidate.path) > len(owner.path) && len(candidate.path) < len(entry.path) && isPrefix(candidate.path, entry.path) {
					owner = candidate
				}
			}
			pos := owner.headerEnd
			if len(owner.entries) > 0 {
				pos = owner.entries[len(owner.entries)-1].end
			}
			line := src.text[entry.start:entry.end]
			if !slices.Equal(owner.path, section.path) {
				line = formatKey(entry.path[len(owner.path):]) + " = " + src.text[entry.value:entry.end]
			}
			insertions[pos] += terminated(line, newline)
		}
	}
	for pos, text := range insertions {
		root := dst.sections[0]
		if pos == root.end && root.headerEnd == root.end && pos < len(dst.text) {
			text += newline
		}
		if pos > dst.sections[0].start && dst.text[pos-1] != '\n' && !strings.HasPrefix(text, newline) {
			text = newline + text
		}
		edits = append(edits, textEdit{pos, pos, text})
	}
	slices.SortStableFunc(edits, func(a, b textEdit) int {
		if a.start == b.start {
			return a.end - b.end
		}
		return a.start - b.start
	})
	var result strings.Builder
	pos := 0
	for _, edit := range edits {
		result.WriteString(dst.text[pos:edit.start])
		result.WriteString(edit.text)
		pos = edit.end
	}
	result.WriteString(dst.text[pos:])
	merged := result.String()
	if !pull && destinationSections[dst.sections[len(dst.sections)-1].id()] == nil {
		merged = merged[:trailingBlankStart(merged)]
	}
	return merged
}

func hasSourceEntries(section *tomlSection, entries map[string]*tomlEntry) bool {
	for _, entry := range entries {
		if section.context == entry.context && isPrefix(section.path, entry.path) && len(section.path) < len(entry.path) {
			return true
		}
	}
	return false
}

func dottedOwner(source *tomlSection, sections []*tomlSection, retained map[string]*tomlSection) *tomlSection {
	for _, section := range sections {
		if section.context != source.context || retained[section.id()] == nil || !isPrefix(section.path, source.path) {
			continue
		}
		for _, entry := range section.entries {
			if isPrefix(source.path, entry.path) {
				return section
			}
		}
	}
	return nil
}

func newSectionPosition(source *tomlSection, dst *tomlDocument) int {
	if source.context != "" {
		for i := len(dst.sections) - 1; i >= 0; i-- {
			section := dst.sections[i]
			if strings.HasPrefix(source.context, section.context) && section.context != "" {
				return section.end
			}
		}
	}
	return len(dst.text)
}

func terminated(text, newline string) string {
	if strings.HasSuffix(text, "\n") {
		return text
	}
	return text + newline
}

func formatKey(path []string) string {
	parts := make([]string, len(path))
	for i, part := range path {
		if part != "" && strings.IndexFunc(part, func(r rune) bool { return r > 127 || !isBareKey(byte(r)) }) == -1 {
			parts[i] = part
			continue
		}
		encoded := pathID([]string{part})
		parts[i] = encoded[1 : len(encoded)-1]
	}
	return strings.Join(parts, ".")
}
