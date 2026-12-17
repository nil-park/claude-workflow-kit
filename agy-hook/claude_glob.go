package main

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

func matchesBashGlob(pattern, command string) (bool, error) {
	if prefix, ok := strings.CutSuffix(pattern, ":*"); ok {
		pattern = prefix + " *"
	}
	parts := strings.Split(pattern, "*")
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	expression := strings.Join(parts, ".*")
	if prefix, ok := strings.CutSuffix(pattern, " *"); ok && !strings.Contains(prefix, "*") {
		expression = regexp.QuoteMeta(prefix) + "(?: .*)?"
	}
	matcher, err := regexp.Compile("(?s)^" + expression + "$")
	if err != nil {
		return false, err
	}
	return matcher.MatchString(command) || matchesBashCommandParts(command, matcher), nil
}

func matchesBashCommandParts(command string, matcher *regexp.Regexp) bool {
	start := 0
	var quote byte
	for i := 0; i < len(command); i++ {
		char := command[i]
		if char == '\\' && quote != '\'' && runtime.GOOS != "windows" && i+1 < len(command) {
			i++
			continue
		}
		if quote != 0 {
			if char == quote {
				quote = 0
			}
			continue
		}
		switch char {
		case '\'', '"':
			quote = char
		case '&', '|', ';', '\n':
			part := strings.TrimSpace(command[start:i])
			if part != "" && matcher.MatchString(part) {
				return true
			}
			start = i + 1
		}
	}
	part := strings.TrimSpace(command[start:])
	return part != "" && matcher.MatchString(part)
}

func (input toolInput) matchesClaudePath(pattern, configPath string) (bool, error) {
	if pattern == "" || pattern == "*" {
		return true, nil
	}
	if strings.HasPrefix(pattern, "!") {
		return false, errors.New("negated Read and Edit rules are not supported")
	}
	cwd, paths, err := input.filePaths()
	if err != nil {
		return false, err
	}
	suffix, roots, err := input.claudePathRoots(pattern, cwd, configPath)
	if err != nil {
		return false, err
	}
	directoryOnly := strings.HasSuffix(suffix, "/")
	suffix = strings.TrimSuffix(suffix, "/")
	if runtime.GOOS == "windows" {
		suffix = strings.ToLower(suffix)
	}
	segments := strings.Split(suffix, "/")
	for i, segment := range segments {
		// Gitignore accepts [!abc] where path.Match expects [^abc].
		if strings.HasPrefix(segment, "[!") {
			segments[i] = "[^" + segment[2:]
		}
		if _, err := path.Match(segments[i], ""); err != nil {
			return false, err
		}
	}
	for _, root := range roots {
		for _, candidate := range paths {
			relative, ok := relativeClaudePath(root, candidate)
			if !ok {
				continue
			}
			var components []string
			if relative != "" {
				components = strings.Split(relative, "/")
			}
			if directoryOnly {
				if info, err := os.Stat(filepath.FromSlash(candidate)); err != nil || !info.IsDir() {
					if len(components) == 0 {
						continue
					}
					components = components[:len(components)-1]
				}
			}
			if matchesClaudeSegments(segments, components) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (input toolInput) claudePathRoots(pattern, cwd, configPath string) (string, []string, error) {
	switch {
	case strings.HasPrefix(pattern, "//"):
		return pattern[2:], []string{""}, nil
	case strings.HasPrefix(pattern, "~/"), strings.HasPrefix(pattern, "$HOME/"), strings.HasPrefix(pattern, "${HOME}/"):
		home, err := os.UserHomeDir()
		_, suffix, _ := strings.Cut(pattern, "/")
		return suffix, []string{filepath.ToSlash(home)}, err
	case strings.HasPrefix(pattern, "/"):
		absolute, err := filepath.Abs(configPath)
		return pattern[1:], []string{filepath.ToSlash(filepath.Dir(absolute))}, err
	default:
		suffix := strings.TrimPrefix(pattern, "./")
		first, rest, hasSlash := strings.Cut(strings.TrimSuffix(suffix, "/"), "/")
		if !hasSlash || (rest == "**" && first != "**") {
			suffix = "**/" + suffix
		}
		var roots []string
		if filepath.IsAbs(cwd) {
			roots = append(roots, filepath.ToSlash(cwd))
		}
		for _, workspace := range input.WorkspacePaths {
			if !filepath.IsAbs(workspace) {
				return "", nil, errors.New("workspacePaths must contain absolute paths")
			}
			roots = append(roots, filepath.ToSlash(workspace))
		}
		if len(roots) == 0 {
			return "", nil, errors.New("relative rule needs an absolute cwd or workspace path")
		}
		return suffix, roots, nil
	}
}

func relativeClaudePath(root, candidate string) (string, bool) {
	if runtime.GOOS == "windows" {
		root, candidate = windowsClaudePath(root), windowsClaudePath(candidate)
	}
	root = strings.TrimSuffix(root, "/")
	if root == candidate {
		return "", true
	}
	return strings.CutPrefix(candidate, root+"/")
}

func windowsClaudePath(p string) string {
	p = strings.ToLower(p)
	if len(p) >= 2 && p[1] == ':' {
		return "/" + p[:1] + p[2:]
	}
	return p
}

func matchesClaudeSegments(pattern, components []string) bool {
	// Track the consumed path lengths after each pattern segment. A completed
	// pattern also covers descendants of the matched path.
	matches := make([]bool, len(components)+1)
	matches[0] = true
	for _, segment := range pattern {
		if segment == "**" {
			for i := 1; i < len(matches); i++ {
				matches[i] = matches[i] || matches[i-1]
			}
			continue
		}
		for i := len(components); i > 0; i-- {
			matched, _ := path.Match(segment, components[i-1])
			matches[i] = matches[i-1] && matched
		}
		matches[0] = false
	}
	for _, matched := range matches {
		if matched {
			return true
		}
	}
	return false
}
