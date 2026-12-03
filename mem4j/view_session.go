package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type resolvedViewSession struct {
	SessionID      string
	TranscriptPath string
	ProjectDir     string
	HookLogPath    string
}

func defaultClaudeProjectsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".claude", "projects"), nil
}

// encodeClaudeProjectPath matches Claude Code's ~/.claude/projects folder naming:
// every non-alphanumeric rune becomes '-'.
func encodeClaudeProjectPath(dir string) string {
	trimmed := trimTrailingPathSeparators(strings.TrimSpace(dir))
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func trimTrailingPathSeparators(p string) string {
	for len(p) > 1 {
		last := p[len(p)-1]
		if last != '/' && last != '\\' {
			break
		}
		if len(p) == 3 && p[1] == ':' {
			break
		}
		p = p[:len(p)-1]
	}
	return p
}

func parentDirPath(p string) (string, bool) {
	trimmed := trimTrailingPathSeparators(p)
	if trimmed == "" || trimmed == "/" || trimmed == `\` {
		return "", false
	}
	if len(trimmed) == 3 && trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/') {
		return "", false
	}
	idx := strings.LastIndexAny(trimmed, `/\`)
	if idx < 0 {
		return "", false
	}
	if idx == 0 {
		return trimmed[:1], true
	}
	if idx == 2 && trimmed[1] == ':' {
		return trimmed[:3], true
	}
	return trimmed[:idx], true
}

func latestJSONLInDir(dir string) (sessionID, transcriptPath string, modTime time.Time, ok bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", time.Time{}, false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if !ok || info.ModTime().After(modTime) {
			ok = true
			modTime = info.ModTime()
			sessionID = strings.TrimSuffix(e.Name(), ".jsonl")
			transcriptPath = filepath.Join(dir, e.Name())
		}
	}
	return sessionID, transcriptPath, modTime, ok
}

func findLatestSessionInDir(projectsRoot, startDir string) (resolvedViewSession, error) {
	cur := strings.TrimSpace(startDir)
	for cur != "" {
		encoded := encodeClaudeProjectPath(cur)
		projDir := filepath.Join(projectsRoot, encoded)
		if sid, trPath, _, ok := latestJSONLInDir(projDir); ok {
			return resolvedViewSession{
				SessionID:      sid,
				TranscriptPath: trPath,
				ProjectDir:     projDir,
			}, nil
		}
		parent, hasParent := parentDirPath(cur)
		if !hasParent || parent == cur {
			break
		}
		cur = parent
	}
	return resolvedViewSession{}, fmt.Errorf("no Claude Code session found under %s for %s or its parents", projectsRoot, startDir)
}

func findSessionByID(projectsRoot, startDir, sessionID string) (resolvedViewSession, error) {
	res := resolvedViewSession{SessionID: sessionID}
	fileName := sessionID + ".jsonl"

	cur := strings.TrimSpace(startDir)
	for cur != "" {
		projDir := filepath.Join(projectsRoot, encodeClaudeProjectPath(cur))
		candidate := filepath.Join(projDir, fileName)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			res.TranscriptPath = candidate
			res.ProjectDir = projDir
			return res, nil
		}
		parent, hasParent := parentDirPath(cur)
		if !hasParent || parent == cur {
			break
		}
		cur = parent
	}

	entries, err := os.ReadDir(projectsRoot)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			projDir := filepath.Join(projectsRoot, e.Name())
			candidate := filepath.Join(projDir, fileName)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				res.TranscriptPath = candidate
				res.ProjectDir = projDir
				return res, nil
			}
		}
	}
	return resolvedViewSession{}, fmt.Errorf("Claude Code session %q not found under %s", sessionID, projectsRoot)
}

func latestSessionIDInProjectDir(projectDir string) string {
	if projectDir == "" {
		return ""
	}
	sid, _, _, ok := latestJSONLInDir(projectDir)
	if !ok {
		return ""
	}
	return sid
}
