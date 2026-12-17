package main

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClaudeSettingsSnippet(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(dir, "workspace")
	config := writeFixture(t, dir, "nilpark-deny-rules.json", `{"permissions":{"allow":["Bash(go *)"],"deny":["Read(//**/.env)","Read(//**/.ssh/**)","Read(/policy/[ab]?.txt)","Read(.secret)","Edit(/fixtures/**)","Bash(rm -rf /*)","Bash(tool *)"]}}`)
	for _, tc := range []struct {
		name, tool, argument, value string
		deny                        bool
	}{
		{"root recursion inside cwd", "read_file", "Path", "src/.env", true},
		{"root recursion outside cwd", "read_file", "Path", filepath.Join(dir, "another", ".env"), true},
		{"root recursion on another Windows drive", "read_file", "Path", `Z:\another\.env`, runtime.GOOS == "windows"},
		{"root directory recursion", "read_file", "Path", filepath.Join(dir, "another", ".ssh", "id"), true},
		{"root directory itself", "read_file", "Path", filepath.Join(dir, "another", ".ssh"), true},
		{"config relative bracket and question mark", "read_file", "Path", filepath.Join(dir, "policy", "ac.txt"), true},
		{"config relative ignores cwd", "read_file", "Path", "policy/ac.txt", false},
		{"bare path is recursive under cwd", "read_file", "Path", "src/.secret", true},
		{"bare path is scoped to cwd", "read_file", "Path", filepath.Join(dir, "elsewhere", ".secret"), false},
		{"read deny covers writes", "write_file", "Path", ".env", true},
		{"edit deny maps to write", "write_file", "Path", filepath.Join(dir, "fixtures", "sample"), true},
		{"edit deny allows reads", "read_file", "Path", filepath.Join(dir, "fixtures", "sample"), false},
		{"shell slash wildcard", "run_command", "CommandLine", "rm -rf /example/work", true},
		{"shell slash wildcard requires slash", "run_command", "CommandLine", "rm -rf example/work", false},
		{"shell wildcard in second command", "run_command", "CommandLine", "cd C:/ && rm -rf /example/work", true},
		{"shell wildcard after a quoted separator", "run_command", "CommandLine", `echo "a|b"; rm -rf /example/work`, true},
		{"quoted shell command text", "run_command", "CommandLine", `echo "ignore; rm -rf /example/work"`, false},
		{"shell trailing space wildcard", "run_command", "CommandLine", "tool", true},
		{"shell trailing wildcard word boundary", "run_command", "CommandLine", "tooling --help", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdin := `{"cwd":` + quoteJSON(cwd) + `,"toolCall":{"name":` + quoteJSON(tc.tool) + `,"args":{` + quoteJSON(tc.argument) + `:` + quoteJSON(tc.value) + `}}}`
			var stdout, stderr bytes.Buffer
			code := run([]string{"pre-tool-use", "--config", config}, strings.NewReader(stdin), &stdout, &stderr)
			if code != 0 || stderr.Len() > 0 || strings.Contains(stdout.String(), `"decision":"deny"`) != tc.deny {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
}
