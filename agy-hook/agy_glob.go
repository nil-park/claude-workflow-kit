package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func (input toolInput) pathExpressions(cwd, pattern string) ([]*regexp.Regexp, error) {
	pattern = filepath.ToSlash(pattern)
	variable, suffix, _ := strings.Cut(pattern, "/")
	var roots []string
	switch variable {
	case "$HOME", "${HOME}", "~":
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		roots = []string{home}
	case "@AGY_CWD@":
		roots = []string{cwd}
	case "@AGY_REPO@":
		roots = slices.Clone(input.WorkspacePaths)
		if root, err := gitRoot(cwd); err != nil {
			return nil, err
		} else if root != "" {
			roots = append(roots, root)
		}
		if len(roots) == 0 {
			roots = []string{cwd}
		}
	default:
		absolute, err := absolutePath(cwd, filepath.FromSlash(pattern))
		if err != nil {
			return nil, err
		}
		expression, err := pathGlob("", filepath.ToSlash(absolute))
		if err != nil {
			return nil, err
		}
		return []*regexp.Regexp{expression}, nil
	}
	var expressions []*regexp.Regexp
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("missing absolute path for %s", variable)
		}
		root = filepath.Clean(root)
		expression, err := pathGlob(filepath.ToSlash(root), suffix)
		if err != nil {
			return nil, err
		}
		expressions = append(expressions, expression)
		if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != root {
			expression, err := pathGlob(filepath.ToSlash(resolved), suffix)
			if err != nil {
				return nil, err
			}
			expressions = append(expressions, expression)
		}
	}
	return expressions, nil
}

func gitRoot(cwd string) (string, error) {
	for dir := cwd; filepath.IsAbs(dir); dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return "", nil
}

func pathGlob(root, glob string) (*regexp.Regexp, error) {
	var expression strings.Builder
	expression.WriteString("^")
	if runtime.GOOS == "windows" {
		expression.WriteString("(?i)")
	}
	if root != "" {
		expression.WriteString(regexp.QuoteMeta(strings.TrimSuffix(root, "/")))
		if glob != "" {
			expression.WriteByte('/')
		}
	}
	segments := strings.Split(glob, "/")
	for i, segment := range segments {
		if segment == "**" {
			if i < len(segments)-1 {
				expression.WriteString("(?:[^/]+/)*")
			} else {
				expression.WriteString(".*")
			}
			continue
		}
		for _, char := range segment {
			switch char {
			case '*':
				expression.WriteString("[^/]*")
			case '?':
				expression.WriteString("[^/]")
			default:
				expression.WriteString(regexp.QuoteMeta(string(char)))
			}
		}
		if i < len(segments)-1 {
			if i == len(segments)-2 && segments[i+1] == "**" {
				expression.WriteString("(?:/.*)?")
				break
			}
			expression.WriteByte('/')
		}
	}
	if !strings.ContainsAny(glob, "*?") && !strings.HasSuffix(glob, "/") {
		expression.WriteString("(?:/.*)?")
	}
	expression.WriteByte('$')
	return regexp.Compile(expression.String())
}
