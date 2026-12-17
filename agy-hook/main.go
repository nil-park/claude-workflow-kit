// Command agy-hook implements hooks for Antigravity.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = "Usage: agy-hook compaction | pre-tool-use --config PATH [--cli-only] | settings-sync {pull|push} [--cli-only] [--local PATH] [--tracked PATH]"

type settingsPaths struct {
	local   string
	tracked string
	cliOnly bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprintln(stdout, usage)
	case "compaction":
		if len(args) != 1 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		runCompaction(stdin, stdout, stderr)
	case "pre-tool-use":
		reason, err := checkToolUse(args[1:], stdin)
		if err != nil {
			fmt.Fprintln(stderr, "agy-hook pre-tool-use:", err)
			reason = "agy-hook could not evaluate the deny rules."
		}
		if reason != "" {
			json.NewEncoder(stdout).Encode(map[string]string{"decision": "deny", "reason": reason})
		} else {
			fmt.Fprintln(stdout, "{}")
		}
	case "settings-sync":
		if len(args) < 2 || (args[1] != "pull" && args[1] != "push") {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		paths, err := parseSettingsPaths(args[2:])
		if err == nil {
			applicable := true
			if paths.cliOnly {
				var input hookInput
				err = decodeHookInput(stdin, &input)
				if err == nil {
					applicable, err = input.isCLI()
				}
			}
			if err == nil && applicable {
				err = syncSettings(paths, args[1] == "pull")
			}
		}
		if err != nil {
			fmt.Fprintln(stderr, "agy-hook settings-sync:", err)
			return 1
		}
		fmt.Fprintln(stdout, "{}")
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	return 0
}

func parseSettingsPaths(args []string) (settingsPaths, error) {
	var paths settingsPaths
	flags := flag.NewFlagSet("agy-hook", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&paths.cliOnly, "cli-only", false, "ignore events outside Antigravity CLI")
	flags.StringVar(&paths.tracked, "tracked", "", "tracked settings path")
	flags.StringVar(&paths.local, "local", "", "local settings path")
	if err := flags.Parse(args); err != nil {
		return paths, err
	}
	if flags.NArg() != 0 {
		return paths, errors.New("unexpected arguments")
	}
	if paths.tracked == "" || paths.local == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return paths, err
		}
		dir := filepath.Join(home, ".gemini", "antigravity-cli")
		if paths.tracked == "" {
			paths.tracked = filepath.Join(dir, "tracked.settings.json")
		}
		if paths.local == "" {
			paths.local = filepath.Join(dir, "settings.json")
		}
	}
	return paths, nil
}

func decodeHookInput(stdin io.Reader, target any) error {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	if data = bytes.TrimSpace(data); len(data) == 0 || data[0] != '{' {
		return errors.New("stdin must contain a JSON object")
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode stdin: %w", err)
	}
	return nil
}

func (input hookInput) isCLI() (bool, error) {
	path := input.TranscriptPath
	name := filepath.Base(path)
	// agy 1.5.32 sends transcript_full.jsonl in live PreToolUse events.
	if name != "transcript.jsonl" && name != "transcript_full.jsonl" {
		return false, errors.New("unrecognized transcriptPath for --cli-only")
	}
	for _, want := range []string{"logs", ".system_generated", "", "brain"} {
		path = filepath.Dir(path)
		if path == "." || path == "" || (want != "" && filepath.Base(path) != want) {
			return false, errors.New("unrecognized transcriptPath for --cli-only")
		}
	}
	return filepath.Base(filepath.Dir(path)) == "antigravity-cli", nil
}
