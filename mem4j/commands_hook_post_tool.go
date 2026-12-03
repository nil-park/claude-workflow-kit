package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"time"
)

type postToolInputFields struct {
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Command      string `json:"command"`
}

type claudePostToolUseInput struct {
	SessionID     string              `json:"session_id"`
	ScratchpadDir string              `json:"scratchpad_dir"`
	Cwd           string              `json:"cwd"`
	ToolName      string              `json:"tool_name"`
	ToolInput     postToolInputFields `json:"tool_input"`
}

func parsePostToolUseHook(args []string, stdin io.Reader) (parsedCommand, error) {
	fs := flag.NewFlagSet("hook claude-post-tool-use", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", "", "hook config file (default ~/.config/mem4j/config.json)")
	logPath := fs.String("log", "", "hook JSONL log file (default ~/.config/mem4j/hook.log)")
	stateDir := fs.String("state-dir", "", "override directory for session state files")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	cfgFile, logFile, sDir := *cfgPath, *logPath, *stateDir
	return parsedCommand{
		execNoStore: func(stdout, stderr io.Writer) error {
			runPostToolUseHook(cfgFile, logFile, sDir, stdin, stdout, stderr)
			return nil
		},
	}, nil
}

func runPostToolUseHook(configPath, logPath, stateDir string, stdin io.Reader, stdout, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: "claude-post-tool-use", Status: "ok"}
	sessionID := ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, sessionID, entry)
	}()

	if !loadHookConfigBestEffort(configPath).memoryEnabled() {
		entry.Status = "skipped"
		entry.Reason = "memory_disabled"
		return
	}

	var in claudePostToolUseInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		entry.Status = "error"
		appendEntryError(&entry, fmt.Errorf("decode stdin: %w", err))
		fmt.Fprintln(stderr, "mem4j hook:", entry.Error)
		return
	}
	sessionID = in.SessionID
	entry.ToolName = in.ToolName
	statePath, _ := resolveSessionStatePath(false, in.ScratchpadDir, in.SessionID, stateDir)
	identifiers := extractToolIdentifiers(in)
	if len(identifiers) > 0 {
		if err := updateSessionState(statePath, func(cur *sessionState) {
			cur.Turn.Identifiers = appendUniqueStrings(cur.Turn.Identifiers, identifiers)
			entry.Turn = cur.Turn.Index
		}); err != nil {
			entry.Status = "error"
			appendEntryError(&entry, err)
			fmt.Fprintln(stderr, "mem4j hook:", err)
		}
	} else if st, err := loadSessionState(statePath); err == nil {
		entry.Turn = st.Turn.Index
	}

	delivered := deliverAsyncRecall(statePath, &entry, stdout, stderr)
	if len(identifiers) == 0 && !delivered && entry.Status == "ok" {
		entry.Status = "skipped"
		entry.Reason = "no_identifiers"
	}
}

func extractToolIdentifiers(in claudePostToolUseInput) []string {
	if in.ToolName == "Bash" {
		return extractBashIdentifiers(in.ToolInput.Command)
	}
	return extractFileIdentifiers(in.Cwd, in.ToolInput.FilePath, in.ToolInput.NotebookPath)
}
