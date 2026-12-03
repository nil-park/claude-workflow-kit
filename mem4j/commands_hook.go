package main

import (
	"errors"
	"fmt"
	"io"
	"time"
)

const hookTimeout = 10 * time.Second

type hookOptions struct {
	configPath  string
	credPath    string
	gcpCredPath string
	logPath     string
	stateDir    string
	threshold   float64
	limit       int
}

func parseHookCommand(args []string, stdin io.Reader) (parsedCommand, error) {
	if len(args) == 0 {
		return parsedCommand{}, errors.New("usage: mem4j hook <claude-session-start|claude-user-prompt|claude-post-tool-use|claude-stop|claude-pre-compact|claude-session-end|agy-session-start|agy-pre-invocation> [flags]")
	}
	if cmd, ok, err := handleResourceHelp("hook", args, stdin); ok {
		return cmd, err
	}
	switch args[0] {
	case "claude-session-start", "agy-session-start":
		return parseSessionStartHook(args[0], args[1:], stdin)
	case "claude-user-prompt", "agy-pre-invocation":
		return parsePromptHook(args[0], args[1:], stdin)
	case "claude-rewrite-worker":
		return parseRewriteWorkerHook(args[1:])
	case "claude-distill-worker":
		return parseGatherWorkerHook(args[1:])
	case "claude-post-tool-use":
		return parsePostToolUseHook(args[1:], stdin)
	case "claude-stop":
		return parseStopHook(args[1:], stdin)
	case "claude-pre-compact":
		return parsePreCompactHook(args[1:], stdin)
	case "claude-session-end":
		return parseSessionEndHook(args[1:], stdin)
	default:
		return parsedCommand{}, fmt.Errorf("unknown hook action %q", args[0])
	}
}

func failOpenHook(isAgy bool, entry *hookLogEntry, stdout, stderr io.Writer, err error) {
	entry.Status = "error"
	appendEntryError(entry, err)
	fmt.Fprintln(stderr, "mem4j hook:", err)
	if isAgy {
		writeAgyEmptyOutput(stdout)
	}
}
