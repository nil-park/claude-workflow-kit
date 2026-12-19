package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPullAndPush(t *testing.T) {
	dir := t.TempDir()
	local := writeFixture(t, dir, "config.toml", "\ufeff# local\nmodel_verbosity = 'low' # preserve\nmodel = 'local-model'\nmodel_reasoning_effort = 'high'\nlocal_only = true\n\n[tui]\nstatus_line = ['model']\nscreen_reader_detection_done = true\nrecap_2026_seen = true\n\n[tui.model_availability_nux]\n'gpt' = true\n\n[projects.'C:/Git/foo']\ntrust_level = 'trusted'\n\n[hooks.state]\nkey = 'local'\n")
	tracked := writeFixture(t, dir, "tracked.config.toml", "# tracked\nmodel_verbosity = 'medium'\nmodel_context_window = 100000\nmodel = 'tracked-model'\nmodel_reasoning_effort = 'low'\n\n[tui]\nstatus_line = [\n  'model', # item\n  'tokens',\n]\nstatus_line_use_colors = false\nscreen_reader_detection_done = false\n\n[projects.'other']\ntrust_level = 'untrusted'\n\n[hooks.state]\nkey = 'tracked'\n")
	if err := syncSettings(tracked, local, true); err != nil {
		t.Fatal(err)
	}
	got := readFixture(t, local)
	for _, want := range []string{"\ufeff# local\nmodel_verbosity = 'medium' # preserve", "model_context_window = 100000", "model = 'local-model'", "model_reasoning_effort = 'high'", "local_only = true", "screen_reader_detection_done = true", "recap_2026_seen = true", "# item", "status_line_use_colors = false", "[tui.model_availability_nux]", "[projects.'C:/Git/foo']", "key = 'local'"} {
		if !strings.Contains(got, want) {
			t.Errorf("pull missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "[projects.'other']") || strings.Contains(got, "tracked-model") || strings.Contains(got, "model_reasoning_effort = 'low'") {
		t.Fatal(got)
	}
	if err := syncSettings(local, tracked, false); err != nil {
		t.Fatal(err)
	}
	got = readFixture(t, tracked)
	for _, unwanted := range []string{"model =", "model_reasoning_effort", "screen_reader_detection_done", "recap_2026_seen", "model_availability_nux", "projects.", "hooks.state", "key = 'tracked'"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("push retained %q in %s", unwanted, got)
		}
	}
	if !strings.Contains(got, "# tracked\nmodel_verbosity = 'medium'\n") || !strings.Contains(got, "model_context_window = 100000") || !strings.Contains(got, "local_only = true") {
		t.Fatal(got)
	}
	if err := os.WriteFile(local, []byte("model_verbosity = 'high'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syncSettings(local, tracked, false); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, tracked); strings.Contains(got, "[tui]") || strings.Contains(got, "local_only") {
		t.Fatal(got)
	}
}

func TestDottedKeysAndMultiline(t *testing.T) {
	source := "tui.screen_reader_detection_done = true\nprojects.'a.b'.trust_level = 'trusted'\ntui.status_line = ['model']\ntui.status_line_use_colors = false\nmessage = \"\"\"line\n# literal\n\"\"\"\nserver = { args = ['#', ']'], enabled = true }\n"
	destination := "message = '''old\ntext''' # keep\n[tui]\nstatus_line = ['old']\n"
	src, err := parseTOML(source)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := parseTOML(destination)
	if err != nil {
		t.Fatal(err)
	}
	got := mergeTOML(src, dst, true)
	if strings.Contains(got, "screen_reader") || strings.Contains(got, "projects") || !strings.Contains(got, "\"\"\" # keep") || !strings.Contains(got, "status_line = ['model']") || !strings.Contains(got, "status_line_use_colors = false") || !strings.Contains(got, "server = { args = ['#', ']'], enabled = true }") {
		t.Fatal(got)
	}
}

func TestArrayTables(t *testing.T) {
	src, err := parseTOML("[[hooks.Stop]]\nmatcher = 'first'\n[[hooks.Stop.hooks]]\ncommand = 'a'\n[[hooks.Stop]]\nmatcher = 'second'\n[[hooks.Stop.hooks]]\ncommand = 'b'\n")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := parseTOML("[[hooks.Stop]]\nmatcher = 'old'\n[[hooks.Stop]]\nmatcher = 'second'\n[[hooks.Stop.hooks]]\ncommand = 'old'\n")
	if err != nil {
		t.Fatal(err)
	}
	got := mergeTOML(src, dst, true)
	if !strings.Contains(got, "command = 'a'\n[[hooks.Stop]]") || !strings.Contains(got, "command = 'b'") {
		t.Fatal(got)
	}
}

func TestInlineStateTables(t *testing.T) {
	dir := t.TempDir()
	local := writeFixture(t, dir, "config.toml", "tui = { status_line = ['old'], recap_2026_seen = true } # keep\nhooks = { state = { hash = 'private' }, Stop = [] }\n")
	tracked := writeFixture(t, dir, "tracked.config.toml", "[tui]\nstatus_line = ['new']\n")
	if err := syncSettings(tracked, local, true); err != nil {
		t.Fatal(err)
	}
	got := readFixture(t, local)
	if !strings.Contains(got, "['new']") || !strings.Contains(got, "true # keep") || !strings.Contains(got, "private") {
		t.Fatal(got)
	}
	if err := syncSettings(local, tracked, false); err != nil {
		t.Fatal(err)
	}
	got = readFixture(t, tracked)
	if strings.Contains(got, "recap_2026_seen") || strings.Contains(got, "private") || !strings.Contains(got, "Stop") {
		t.Fatal(got)
	}
}

func TestPathsAndNoWrite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	local := writeFixture(t, dir, "config.toml", "model_verbosity = 'high'\n")
	tracked := filepath.Join(dir, "tracked.config.toml")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"settings-sync", "push"}, &stdout, &stderr); code != 0 || stdout.String() != "{}\n" {
		t.Fatalf("%d: %s / %s", code, &stdout, &stderr)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(tracked, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(tracked)
	if err != nil {
		t.Fatal(err)
	}
	if err := syncSettings(local, tracked, false); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(tracked)
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged destination was rewritten", err)
	}
	if err := syncSettings(local, local, true); err == nil {
		t.Fatal("same file accepted")
	}
}

func TestSymlink(t *testing.T) {
	dir := t.TempDir()
	local := writeFixture(t, dir, "config.toml", "model_verbosity = 'low'\n")
	tracked := writeFixture(t, dir, "tracked.config.toml", "model_verbosity = 'medium'\n")
	link := filepath.Join(dir, "link.toml")
	if err := os.Symlink(tracked, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.WriteFile(local, []byte("model_verbosity = 'high'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syncSettings(local, link, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 || readFixture(t, tracked) != "model_verbosity = 'high'\n" {
		t.Fatal("symlink was not preserved", err)
	}
	if err := syncSettings(tracked, link, true); err == nil {
		t.Fatal("same symlink target accepted")
	}
}
