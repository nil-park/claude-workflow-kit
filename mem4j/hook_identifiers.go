package main

import (
	"path"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	minIdentifierLen      = 3
	maxInlineCodeIdentLen = 200
)

var ignoredShellCommands = map[string]struct{}{
	"cd": {}, "ls": {}, "cat": {}, "echo": {}, "grep": {}, "sed": {}, "awk": {},
	"head": {}, "tail": {}, "find": {}, "mkdir": {}, "rm": {}, "cp": {}, "mv": {},
	"export": {}, "source": {}, "set": {}, "sleep": {}, "wc": {}, "sort": {},
	"xargs": {}, "test": {}, "true": {}, "false": {}, "printf": {}, "tee": {},
	"touch": {}, "chmod": {},
}

func extractFileIdentifiers(cwd, filePath, notebookPath string) []string {
	var raw []string
	normCwd := normalizeSlashPath(cwd)
	for _, p := range []string{filePath, notebookPath} {
		normPath := normalizeSlashPath(p)
		if normPath == "" {
			continue
		}
		if rel, ok := relativeUnderCwd(normCwd, normPath); ok {
			raw = append(raw, rel)
		}
		if base := path.Base(normPath); base != "" && base != "." && base != "/" {
			raw = append(raw, base)
		}
	}
	return normalizeIdentifiers(raw)
}

func extractInlineCodeIdentifiers(text string) []string {
	var raw []string
	n := len(text)
	for i := 0; i < n; {
		if text[i] != '`' {
			i++
			continue
		}
		ticks := 0
		for i+ticks < n && text[i+ticks] == '`' {
			ticks++
		}
		if ticks > 1 {
			closeIdx := findBacktickRun(text, i+ticks, ticks)
			if closeIdx < 0 {
				break
			}
			i = closeIdx + ticks
			continue
		}
		end := strings.IndexByte(text[i+1:], '`')
		if end < 0 {
			break
		}
		span := strings.TrimSpace(normalizeText(text[i+1 : i+1+end]))
		if !strings.ContainsAny(span, "\r\n") {
			runeLen := utf8.RuneCountInString(span)
			if runeLen >= minIdentifierLen && runeLen <= maxInlineCodeIdentLen {
				raw = append(raw, strings.ToLower(span))
			}
		}
		i = i + 1 + end + 1
	}
	out := dedup(raw)
	slices.Sort(out)
	return out
}

func findBacktickRun(s string, start, count int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < len(s) && s[i+run] == '`' {
			run++
		}
		if run == count {
			return i
		}
		i += run
	}
	return -1
}

func normalizeIdentifiers(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		v := strings.ToLower(strings.TrimSpace(normalizeText(s)))
		if utf8.RuneCountInString(v) < minIdentifierLen {
			continue
		}
		if _, ignored := ignoredShellCommands[v]; ignored {
			continue
		}
		out = append(out, v)
	}
	out = dedup(out)
	slices.Sort(out)
	return out
}

func normalizeSlashPath(p string) string {
	trimmed := strings.TrimSpace(normalizeText(p))
	if trimmed == "" {
		return ""
	}
	cleaned := path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func relativeUnderCwd(normCwd, normPath string) (string, bool) {
	if normCwd == "" || normPath == "" {
		return "", false
	}
	cmpCwd, cmpPath := normCwd, normPath
	if runtime.GOOS == "windows" {
		cmpCwd = strings.ToLower(cmpCwd)
		cmpPath = strings.ToLower(cmpPath)
	}
	prefix := strings.TrimRight(cmpCwd, "/") + "/"
	if !strings.HasPrefix(cmpPath, prefix) {
		return "", false
	}
	rel := normPath[len(prefix):]
	if rel == "" {
		return "", false
	}
	return rel, true
}
