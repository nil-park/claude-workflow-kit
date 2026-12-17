package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreToolUse(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := filepath.Join(dir, "repo")
	cwd := filepath.Join(repo, "subdir")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, repo, ".git", "gitdir: worktree")
	config := writeFixture(t, dir, "nilpark-deny-rules.json", `{"permissions":{"deny":["read_file($HOME/.ssh)","read_file(@AGY_CWD@/**/.env)","read_file(@AGY_REPO@/secrets)","command(rm -rf /)","command(regex:^test-forbidden .+)"]}}`)
	fileCall := func(path string) string {
		return `"name":"read_file","args":{"Path":` + quoteJSON(path) + `}`
	}
	for _, tc := range []struct {
		name, call string
		deny, fail bool
	}{
		{"home subtree", fileCall(filepath.Join(home, ".ssh", "config")), true, false},
		{"home similar prefix", fileCall(filepath.Join(home, ".ssh-public")), false, false},
		{"glob at cwd", fileCall(".env"), true, false},
		{"glob below cwd", fileCall("one/two/.env"), true, false},
		{"workspace root", fileCall("../secrets/a"), true, false},
		{"other workspace root", fileCall(filepath.Join(dir, "mounted", "secrets")), true, false},
		{"path outside protected root", fileCall("../../secrets/a"), false, false},
		{"exact command", `"name":"run_command","args":{"CommandLine":"rm -rf /"}`, true, false},
		{"regex command", `"name":"run_command","args":{"CommandLine":"test-forbidden here"}`, true, false},
		{"allowed command", `"name":"run_command","args":{"CommandLine":"go test ./..."}`, false, false},
		{"irrelevant tool arguments", `"name":"search_web","args":{"Path":123}`, false, false},
		{"invalid argument", `"name":"read_file","args":{"Path":123}`, true, true},
		{"malformed input", `not JSON`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdin := `{"cwd":` + quoteJSON(cwd) + `,"workspacePaths":[` + quoteJSON(filepath.Join(dir, "mounted")) + `],"toolCall":{` + tc.call + `}}`
			var stdout, stderr bytes.Buffer
			code := run([]string{"pre-tool-use", "--config", config}, strings.NewReader(stdin), &stdout, &stderr)
			if code != 0 || strings.Contains(stdout.String(), `"decision":"deny"`) != tc.deny || (stderr.Len() > 0) != tc.fail {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestPreToolUseRequiresHookConfig(t *testing.T) {
	dir := t.TempDir()
	invalid := writeFixture(t, dir, "invalid.json", `{"permissions":{"deny":null}}`)
	for _, args := range [][]string{nil, {"--config", filepath.Join(dir, "missing.json")}, {"--config", invalid}} {
		var stdout, stderr bytes.Buffer
		input := strings.NewReader(`{"toolCall":{"name":"run_command","args":{"CommandLine":"go test"}}}`)
		code := run(append([]string{"pre-tool-use"}, args...), input, &stdout, &stderr)
		if code != 0 || !strings.Contains(stdout.String(), `"decision":"deny"`) || stderr.Len() == 0 {
			t.Errorf("args %v: exit %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestPreToolUseAcceptsFullTranscriptPath(t *testing.T) {
	dir := t.TempDir()
	config := writeFixture(t, dir, "rules.json", `{"permissions":{"deny":["Read(//**/.env)"]}}`)
	transcript := filepath.Join(dir, "antigravity-cli", "brain", "session", ".system_generated", "logs", "transcript_full.jsonl")
	input := `{"cwd":` + quoteJSON(dir) + `,"transcriptPath":` + quoteJSON(transcript) + `,"toolCall":{"name":"read_file","args":{"Path":".env"}}}`
	var stdout, stderr bytes.Buffer
	code := run([]string{"pre-tool-use", "--cli-only", "--config", config}, strings.NewReader(input), &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "blocked by agy-hook") || stderr.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
