package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func horizontal(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

func lineEnd(s string, pos int) int {
	if i := strings.IndexByte(s[pos:], '\n'); i >= 0 {
		return pos + i + 1
	}
	return len(s)
}

// scanString skips a quoted TOML key or value, including multiline strings.
func scanString(s string, pos int) (int, error) {
	quote := s[pos]
	delim := string(quote)
	if strings.HasPrefix(s[pos:], strings.Repeat(delim, 3)) {
		delim = strings.Repeat(delim, 3)
	}
	for i := pos + len(delim); i < len(s); {
		if quote == '"' && s[i] == '\\' {
			i += 2
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			i += len(delim)
			if len(delim) == 3 {
				for n := 0; n < 2 && i < len(s) && s[i] == quote; n++ {
					i++
				}
			}
			return i, nil
		}
		if len(delim) == 1 && s[i] == '\n' {
			break
		}
		i++
	}
	return 0, fmt.Errorf("unterminated string")
}

// scanKey reads a sequence of bare or quoted keys up to a delimiter.
func scanKey(s string, pos int, delimiter byte) ([]string, int, error) {
	var path []string
	for {
		for pos < len(s) && horizontal(s[pos]) {
			pos++
		}
		if pos >= len(s) {
			return nil, 0, fmt.Errorf("missing key")
		}
		start := pos
		var key string
		if s[pos] == '"' || s[pos] == '\'' {
			if strings.HasPrefix(s[pos:], strings.Repeat(string(s[pos]), 3)) {
				return nil, 0, fmt.Errorf("multiline strings are not valid keys")
			}
			end, err := scanString(s, pos)
			if err != nil {
				return nil, 0, err
			}
			pos = end
			key = s[start+1 : end-1]
			if s[start] == '"' {
				key, err = strconv.Unquote(s[start:end])
				if err != nil {
					return nil, 0, err
				}
			}
		} else {
			for pos < len(s) && isBareKey(s[pos]) {
				pos++
			}
			if pos == start {
				return nil, 0, fmt.Errorf("invalid bare key")
			}
			key = s[start:pos]
		}
		path = append(path, key)
		for pos < len(s) && horizontal(s[pos]) {
			pos++
		}
		if pos < len(s) && s[pos] == delimiter {
			return path, pos + 1, nil
		}
		if pos >= len(s) || s[pos] != '.' {
			return nil, 0, fmt.Errorf("invalid dotted key")
		}
		pos++
	}
}

func isBareKey(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func scanValue(s string, pos int) (int, error) {
	if pos == len(s) {
		return pos, nil
	}
	switch s[pos] {
	case '"', '\'':
		return scanString(s, pos)
	case '[', '{':
		// Scan the complete array or inline table below.
	default:
		return scanBareValue(s, pos), nil
	}
	var stack []byte
	for i := pos; i < len(s); {
		switch s[i] {
		case '"', '\'':
			end, err := scanString(s, i)
			if err != nil {
				return 0, err
			}
			i = end
			continue
		case '[', '{':
			stack = append(stack, s[i])
		case ']', '}':
			if len(stack) == 0 || (s[i] == ']' && stack[len(stack)-1] != '[') || (s[i] == '}' && stack[len(stack)-1] != '{') {
				return 0, fmt.Errorf("unmatched delimiter")
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return i + 1, nil
			}
		case '#', '\n':
			if s[i] == '#' {
				i = lineEnd(s, i)
				continue
			}
		}
		i++
	}
	return 0, fmt.Errorf("unterminated array or inline table")
}

func scanBareValue(s string, pos int) int {
	end := bareValueEnd(s, pos)
	// TOML permits an ASCII space in place of the T in a date-time.
	if end-pos == 10 && end+1 < len(s) && s[end] == ' ' {
		if _, err := time.Parse("2006-01-02", s[pos:end]); err == nil {
			timeEnd := bareValueEnd(s, end+1)
			value := s[end+1 : timeEnd]
			_, localErr := time.Parse("15:04:05", value)
			_, offsetErr := time.Parse("15:04:05Z07:00", strings.ToUpper(value))
			if localErr == nil || offsetErr == nil {
				return timeEnd
			}
		}
	}
	return end
}

func bareValueEnd(s string, pos int) int {
	for pos < len(s) && !horizontal(s[pos]) && !strings.ContainsRune("\n#\"'[]{}=,", rune(s[pos])) {
		pos++
	}
	return pos
}

func statementEnd(s string, pos int) (int, error) {
	for pos < len(s) && horizontal(s[pos]) {
		pos++
	}
	if pos < len(s) && s[pos] != '#' && s[pos] != '\n' {
		return 0, fmt.Errorf("unexpected text at byte %d", pos)
	}
	return lineEnd(s, pos), nil
}
