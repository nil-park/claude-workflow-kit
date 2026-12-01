package main

import (
	"slices"
	"strings"
	"testing"
)

func TestExtractFileIdentifiers(t *testing.T) {
	got := extractFileIdentifiers(
		`C:\Git\claude-workflow-kit`,
		`C:\Git\claude-workflow-kit\mem4j\Hook_State.go`,
		`D:\Other\notes\Analysis.ipynb`,
	)
	want := []string{"analysis.ipynb", "hook_state.go", "mem4j/hook_state.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("extractFileIdentifiers = %v, want %v", got, want)
	}

	shortGot := extractFileIdentifiers("/repo", "/repo/a", "")
	if len(shortGot) != 0 {
		t.Fatalf("expected short identifier to be dropped, got %v", shortGot)
	}
}

func TestExtractBashIdentifiers(t *testing.T) {
	cmd := strings.Join([]string{
		`cd mem4j && GOOS=linux GOARCH=amd64 go test ./...`,
		`echo "foo; bar" | grep -E "x" || /usr/local/bin/pytest -q`,
		`C:\Tools\Mem4j.EXE hook claude-stop; ls -la`,
		`FOO=1 bar=2 uv run ruff`,
	}, "\n")
	got := extractBashIdentifiers(cmd)
	// "go" and "uv" are 2 chars (< 3), builtins/coreutils (cd, echo, grep, ls) are dropped.
	want := []string{"mem4j", "pytest"}
	if !slices.Equal(got, want) {
		t.Fatalf("extractBashIdentifiers = %v, want %v", got, want)
	}
}

func TestExtractInlineCodeIdentifiers(t *testing.T) {
	longCode := strings.Repeat("a", 201)
	msg := "Updated `hook_state.go`, `ab`, `Hook_State.go`, and `" + longCode + "`.\n" +
		"```go\n`ignored_inside_fence`\n```\n" +
		"Also checked `mem4j-state.json`."
	got := extractInlineCodeIdentifiers(msg)
	want := []string{"hook_state.go", "mem4j-state.json"}
	if !slices.Equal(got, want) {
		t.Fatalf("extractInlineCodeIdentifiers = %v, want %v", got, want)
	}
}
