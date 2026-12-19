package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	local := writeFixture(t, dir, "settings.json", `{"model":"local-model","editor":"local","agentMode":"agent","trustedWorkspaces":["local-only"],"permissions":{"deny":["local-old"],"allow":["read_file"]}}`)
	tracked := writeFixture(t, dir, "tracked.settings.json", `{"model":"tracked-model","editor":"tracked","trustedWorkspaces":["other-machine"],"permissions":{"deny":["run_command","command(echo <x> && echo y)"]}}`)
	for _, direction := range []string{"pull", "push"} {
		var stdout, stderr bytes.Buffer
		args := []string{"settings-sync", direction, "--local", local, "--tracked", tracked}
		if code := run(args, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "{}\n" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", direction, code, stdout.String(), stderr.String())
		}
		if direction == "pull" {
			assertFileContains(t, local, []string{`"tracked"`, `"local-model"`, `"agentMode"`, `"local-only"`, `"allow"`, `"run_command"`}, []string{`"tracked-model"`, `"local-old"`, `"other-machine"`})
			data, err := os.ReadFile(local)
			if err != nil {
				t.Fatal(err)
			}
			updated := strings.Replace(string(data), `"tracked"`, `"new-editor"`, 1)
			writeFixture(t, dir, "settings.json", strings.Replace(updated, `"run_command"`, `"write_file"`, 1))
		}
	}
	assertFileContains(t, tracked, []string{`"new-editor"`, `"write_file"`, `"allow"`, `echo <x> && echo y`}, []string{`"model"`, `"trustedWorkspaces"`, `"local-only"`, `"run_command"`})
}

func TestGlobalSettingsHookSkipsApp(t *testing.T) {
	dir := t.TempDir()
	local := writeFixture(t, dir, "settings.json", `{"editor":"local"}`)
	tracked := writeFixture(t, dir, "tracked.settings.json", `{"editor":"tracked"}`)
	args := []string{"settings-sync", "pull", "--cli-only", "--local", local, "--tracked", tracked}
	for _, tc := range []struct{ app, editor string }{{"antigravity", `"local"`}, {"antigravity-cli", `"tracked"`}} {
		path := filepath.Join(dir, tc.app, "brain", "session", ".system_generated", "logs", "transcript.jsonl")
		stdin := `{"transcriptPath":` + quoteJSON(path) + `}`
		var stdout, stderr bytes.Buffer
		if code := run(args, strings.NewReader(stdin), &stdout, &stderr); code != 0 || stdout.String() != "{}\n" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", tc.app, code, stdout.String(), stderr.String())
		}
		assertFileContains(t, local, []string{tc.editor}, nil)
	}
}

func writeFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertFileContains(t *testing.T, path string, present, absent []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range present {
		if !strings.Contains(string(data), value) {
			t.Errorf("%s should contain %s, got %s", path, value, data)
		}
	}
	for _, value := range absent {
		if strings.Contains(string(data), value) {
			t.Errorf("%s should omit %s, got %s", path, value, data)
		}
	}
}
