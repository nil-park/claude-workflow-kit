package main

import (
	"path"
	"strings"
)

func extractBashIdentifiers(command string) []string {
	segments := splitShellSegments(command)
	var raw []string
	for _, seg := range segments {
		fields := strings.Fields(seg)
		for _, tok := range fields {
			if isEnvAssignment(tok) {
				continue
			}
			word := strings.Trim(tok, `"'`)
			word = strings.ReplaceAll(word, "\\", "/")
			base := path.Base(word)
			if base == "." || base == "/" {
				break
			}
			lower := strings.ToLower(base)
			lower = strings.TrimSuffix(lower, ".exe")
			raw = append(raw, lower)
			break
		}
	}
	return normalizeIdentifiers(raw)
}

func splitShellSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i+1 < len(cmd) {
				cur.WriteByte(ch)
				i++
				ch = cmd[i]
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' || ch == '\n' || ch == '\r' || ch == '|' {
			segs = append(segs, cur.String())
			cur.Reset()
			if ch == '|' && i+1 < len(cmd) && cmd[i+1] == '|' {
				i++
			}
			continue
		}
		if ch == '&' && i+1 < len(cmd) && cmd[i+1] == '&' {
			segs = append(segs, cur.String())
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		segs = append(segs, cur.String())
	}
	return segs
}

func isEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if i > 0 && !isLetter && !isDigit {
			return false
		}
	}
	return true
}
