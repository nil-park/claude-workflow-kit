package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

type claudeStopInput struct {
	SessionID            string `json:"session_id"`
	TranscriptPath       string `json:"transcript_path"`
	ScratchpadDir        string `json:"scratchpad_dir"`
	LastAssistantMessage string `json:"last_assistant_message"`
	StopHookActive       bool   `json:"stop_hook_active"`
}

type turnRecord struct {
	Timestamp    string   `json:"ts"`
	Turn         int      `json:"turn"`
	Prompt       string   `json:"prompt"`
	InjectedKeys []string `json:"injectedKeys,omitempty"`
	Identifiers  []string `json:"identifiers,omitempty"`
}

func defaultTurnsDir() (string, error) {
	dir, err := defaultMem4jDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "turns"), nil
}

func resolveTurnRecordPath(sessionID, turnsDirOverride string) (string, error) {
	if sessionID == "" {
		return "", nil
	}
	dir := turnsDirOverride
	if dir == "" {
		var err error
		dir, err = defaultTurnsDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, sanitizeStateID(sessionID)+".jsonl"), nil
}

func parseStopHook(args []string, stdin io.Reader) (parsedCommand, error) {
	fs := flag.NewFlagSet("hook claude-stop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", "", "hook config file (default ~/.config/mem4j/config.json)")
	logPath := fs.String("log", "", "hook JSONL log file (default ~/.config/mem4j/hook.log)")
	stateDir := fs.String("state-dir", "", "override directory for session state files")
	turnsDir := fs.String("turns-dir", "", "override directory for turn record JSONL files")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	cfgFile, logFile, sDir, tDir := *cfgPath, *logPath, *stateDir, *turnsDir
	return parsedCommand{
		execNoStore: func(stdout, stderr io.Writer) error {
			runStopHook(cfgFile, logFile, sDir, tDir, stdin, stderr)
			return nil
		},
	}, nil
}

func runStopHook(configPath, logPath, stateDir, turnsDir string, stdin io.Reader, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: "claude-stop", Status: "ok"}
	sessionID := ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, sessionID, entry)
	}()

	cfg := loadHookConfigBestEffort(configPath)
	if !cfg.memoryEnabled() {
		entry.Status = "skipped"
		entry.Reason = "memory_disabled"
		return
	}

	var in claudeStopInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		entry.Status = "error"
		appendEntryError(&entry, fmt.Errorf("decode stdin: %w", err))
		fmt.Fprintln(stderr, "mem4j hook:", entry.Error)
		return
	}
	if in.SessionID == "" {
		entry.Status = "skipped"
		entry.Reason = "no_session_id"
		return
	}
	sessionID = in.SessionID

	statePath, _ := resolveSessionStatePath(false, in.ScratchpadDir, in.SessionID, stateDir)
	var st sessionState
	if err := withStateLock(statePath, func() error {
		var err error
		st, err = loadSessionState(statePath)
		return err
	}); err != nil {
		appendEntryError(&entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		st, _ = loadSessionState(statePath)
	}
	entry.Turn = st.Turn.Index

	respIdents := extractInlineCodeIdentifiers(in.LastAssistantMessage)
	mergedIdents := appendUniqueStrings(st.Turn.Identifiers, respIdents)
	rec := turnRecord{
		Timestamp:    start.UTC().Format(time.RFC3339),
		Turn:         st.Turn.Index,
		Prompt:       st.Turn.Prompt,
		InjectedKeys: st.Turn.InjectedKeys,
		Identifiers:  mergedIdents,
	}
	recPath, err := resolveTurnRecordPath(in.SessionID, turnsDir)
	if err != nil {
		entry.Status = "error"
		appendEntryError(&entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		return
	}
	if err := appendTurnRecord(recPath, rec); err != nil {
		entry.Status = "error"
		appendEntryError(&entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
	}

	alias := resolveMainModelAlias(in.TranscriptPath, st.Model)
	launchGatherWorker(cfg, gatherJob{
		Trigger:              "stop",
		SessionID:            in.SessionID,
		StatePath:            statePath,
		TranscriptPath:       in.TranscriptPath,
		TurnIndex:            st.Turn.Index,
		Prompt:               st.Turn.Prompt,
		LastAssistantMessage: in.LastAssistantMessage,
		InjectedItems:        st.Turn.InjectedItems,
		ModelAlias:           alias,
		ConfigPath:           configPath,
		LogPath:              logPath,
		StateDir:             stateDir,
		TurnsDir:             turnsDir,
	}, &entry, stderr)
}

func appendTurnRecord(path string, rec turnRecord) error {
	return appendJSONLFile(path, rec)
}
