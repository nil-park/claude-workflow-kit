package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

type toolInput struct {
	hookInput
	CWD            string   `json:"cwd"`
	WorkspacePaths []string `json:"workspacePaths"`
	ToolCall       struct {
		Name string                     `json:"name"`
		Args map[string]json.RawMessage `json:"args"`
	} `json:"toolCall"`
}

func checkToolUse(args []string, stdin io.Reader) (string, error) {
	flags := flag.NewFlagSet("pre-tool-use", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	config := flags.String("config", "", "deny rules file")
	cliOnly := flags.Bool("cli-only", false, "ignore events outside Antigravity CLI")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() != 0 {
		return "", errors.New("unexpected arguments")
	}
	if *config == "" {
		return "", errors.New("--config must specify the deny rules file")
	}
	return denyReason(stdin, *config, *cliOnly)
}

func denyReason(stdin io.Reader, configPath string, cliOnly bool) (string, error) {
	var input toolInput
	if err := decodeHookInput(stdin, &input); err != nil {
		return "", err
	}
	if cliOnly {
		if cli, err := input.isCLI(); err != nil || !cli {
			return "", err
		}
	}
	if input.ToolCall.Name == "" {
		return "", errors.New("missing toolCall.name")
	}
	config, err := readSettings(configPath)
	if err != nil {
		return "", err
	}
	permissions, err := config.permissions()
	if err != nil {
		return "", err
	}
	var rules []string
	if err := json.Unmarshal(permissions["deny"], &rules); err != nil || rules == nil {
		return "", errors.New("permissions.deny must be an array of rules in the hook configuration")
	}
	for index, rule := range rules {
		matches, err := input.matches(rule, configPath)
		if err != nil {
			return "", fmt.Errorf("deny[%d]: %w", index, err)
		}
		if matches {
			return fmt.Sprintf("%s is blocked by agy-hook (deny[%d]).", input.ToolCall.Name, index), nil
		}
	}
	return "", nil
}

func (input toolInput) matches(rule, configPath string) (bool, error) {
	tool, value, hasValue := strings.Cut(rule, "(")
	if tool == "" || strings.TrimSpace(tool) != tool {
		return false, errors.New("invalid tool name")
	}
	if hasValue {
		var closed bool
		value, closed = strings.CutSuffix(value, ")")
		if !closed || value == "" {
			return false, errors.New("expected tool(pattern)")
		}
	}
	name := input.ToolCall.Name
	switch tool {
	case "Read":
		if name == "read_file" || (hasValue && (name == "edit_file" || name == "write_file")) {
			return input.matchesClaudePath(value, configPath)
		}
	case "Edit":
		if name == "edit_file" || name == "write_file" {
			return input.matchesClaudePath(value, configPath)
		}
	case "Bash", "command", "run_command":
		if name == "run_command" {
			if !hasValue {
				return true, nil
			}
			return input.matchesCommand(value, tool == "Bash")
		}
	case "*":
		return !hasValue, nil
	default:
		if name == tool {
			if !hasValue {
				return true, nil
			}
			return input.matchesPath(value)
		}
	}
	return false, nil
}

func (input toolInput) matchesCommand(pattern string, claude bool) (bool, error) {
	command, err := input.argument("CommandLine")
	if err != nil {
		return false, err
	}
	command = strings.TrimSpace(command)
	if claude {
		return matchesBashGlob(pattern, command)
	}
	if expression, ok := strings.CutPrefix(pattern, "regex:"); ok {
		if expression == "" {
			return false, errors.New("empty command regular expression")
		}
		return regexp.MatchString(expression, command)
	}
	return command == pattern, nil
}

func (input toolInput) matchesPath(pattern string) (bool, error) {
	cwd, paths, err := input.filePaths()
	if err != nil {
		return false, err
	}
	expressions, err := input.pathExpressions(cwd, pattern)
	if err != nil {
		return false, err
	}
	for _, expression := range expressions {
		if slices.ContainsFunc(paths, expression.MatchString) {
			return true, nil
		}
	}
	return false, nil
}

func (input toolInput) filePaths() (cwd string, paths []string, err error) {
	path, err := input.argument("Path")
	if err != nil {
		return "", nil, err
	}
	cwd = input.CWD
	if cwd == "" && len(input.WorkspacePaths) == 1 {
		cwd = input.WorkspacePaths[0]
	}
	path, err = absolutePath(cwd, path)
	if err != nil {
		return "", nil, err
	}
	paths = []string{filepath.ToSlash(path)}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != path {
		paths = append(paths, filepath.ToSlash(resolved))
	}
	return cwd, paths, nil
}

func (input toolInput) argument(name string) (string, error) {
	var value string
	if err := json.Unmarshal(input.ToolCall.Args[name], &value); err != nil || value == "" {
		return "", fmt.Errorf("toolCall.args.%s must be a nonempty string", name)
	}
	return value, nil
}

func absolutePath(cwd, path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if !filepath.IsAbs(cwd) || filepath.VolumeName(path) != "" {
		return "", errors.New("cannot resolve relative path from cwd")
	}
	if runtime.GOOS == "windows" && len(path) > 0 && os.IsPathSeparator(path[0]) {
		return filepath.Clean(filepath.VolumeName(cwd) + path), nil
	}
	return filepath.Join(cwd, path), nil
}
