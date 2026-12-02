package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

type claudeSessionStartInput struct {
	SessionID     string `json:"session_id"`
	ScratchpadDir string `json:"scratchpad_dir"`
	Cwd           string `json:"cwd"`
	Source        string `json:"source"`
	Model         string `json:"model"`
}

type agySessionStartInput struct {
	ConversationID        string   `json:"conversationId"`
	ArtifactDirectoryPath string   `json:"artifactDirectoryPath"`
	WorkspacePaths        []string `json:"workspacePaths"`
}

type sessionStartInput struct {
	workDirs   []string
	sessionDir string
	sessionID  string
	source     string
	model      string
}

func parseSessionStartHook(action string, args []string, stdin io.Reader) (parsedCommand, error) {
	fs, cred := newFlagSet("hook " + action)
	cfgPath := fs.String("config", "", "hook config file (default ~/.config/mem4j/config.json)")
	logPath := fs.String("log", "", "hook JSONL log file (default ~/.config/mem4j/hook.log)")
	stateDir := fs.String("state-dir", "", "override directory for session state files")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	opts := hookOptions{configPath: *cfgPath, credPath: *cred, logPath: *logPath, stateDir: *stateDir}
	isAgy := action == "agy-session-start"
	return parsedCommand{
		execNoStore: func(stdout, stderr io.Writer) error {
			runSessionStartHook(action, isAgy, opts, stdin, stdout, stderr)
			return nil
		},
	}, nil
}

func runSessionStartHook(action string, isAgy bool, opts hookOptions, stdin io.Reader, stdout, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: action, Status: "ok"}
	sessionID := ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(opts.logPath, sessionID, entry)
	}()

	in, err := decodeSessionStartInput(isAgy, stdin)
	if err != nil {
		failOpenHook(isAgy, &entry, stdout, stderr, fmt.Errorf("decode stdin: %w", err))
		return
	}
	sessionID = in.sessionID
	cfg, err := loadHookConfig(opts.configPath)
	if err != nil {
		failOpenHook(isAgy, &entry, stdout, stderr, err)
		return
	}
	if !cfg.memoryEnabled() {
		entry.Status = "skipped"
		entry.Reason = "memory_disabled"
		if isAgy {
			writeAgyEmptyOutput(stdout)
		}
		return
	}
	statePath, _ := resolveSessionStatePath(isAgy, in.sessionDir, in.sessionID, opts.stateDir)
	var activeScopes []string
	if isAgy {
		st, _ := loadSessionState(statePath)
		activeScopes = mergeScopeSlices(st.Scopes, resolveConfiguredScopes(cfg, in.workDirs))
		if len(activeScopes) == 0 {
			entry.Status = "skipped"
			entry.Reason = "no_scopes"
			writeAgyEmptyOutput(stdout)
			return
		}
		entry.ActiveScopes = activeScopes
		st.Scopes = activeScopes
		_ = saveSessionState(statePath, st)
	} else {
		cfgScopes := resolveConfiguredScopes(cfg, in.workDirs)
		if err := updateSessionState(statePath, func(st *sessionState) {
			activeScopes = mergeScopeSlices(st.Scopes, cfgScopes)
			st.Scopes = activeScopes
			st.SessionEnded = false
			if in.model != "" {
				st.Model = in.model
			}
			if in.source == "compact" {
				st.InjectedKeys = nil
			}
		}); err != nil {
			appendEntryError(&entry, err)
			fmt.Fprintln(stderr, "mem4j hook:", err)
			st, _ := loadSessionState(statePath)
			activeScopes = mergeScopeSlices(st.Scopes, cfgScopes)
		}
		if len(activeScopes) == 0 {
			entry.Status = "skipped"
			entry.Reason = "no_scopes"
			return
		}
		entry.ActiveScopes = activeScopes
	}
	if opts.stateDir == "" {
		pruneStaleStateFiles("", statePath, stateRetention, start)
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	s, closeStore, err := openStore(ctx, opts.credPath)
	if err != nil {
		failOpenHook(isAgy, &entry, stdout, stderr, err)
		return
	}
	defer closeStore()

	maxRunes := claudeSessionSoftLimit
	if isAgy {
		maxRunes = 0
	}
	text, err := fetchSessionContext(ctx, s, activeScopes, statePath, maxRunes)
	if err != nil {
		failOpenHook(isAgy, &entry, stdout, stderr, err)
		return
	}
	if isAgy {
		err = writeAgySessionOutput(stdout, text)
	} else {
		err = writeClaudeHookOutput(stdout, "SessionStart", text)
	}
	if err != nil {
		entry.Status = "error"
		entry.Error = err.Error()
		fmt.Fprintln(stderr, "mem4j hook:", err)
	}
}

func fetchSessionContext(ctx context.Context, s *store, activeScopes []string, statePath string, maxRunes int) (string, error) {
	candidates, err := s.fetchCandidates(ctx, activeScopes)
	if err != nil {
		return "", err
	}
	allScopes, err := s.listScopes(ctx)
	if err != nil {
		return "", err
	}
	merged := Merge(candidates, activeScopes)
	return formatSessionContext(activeScopes, statePath, merged, allScopes, maxRunes), nil
}

func decodeSessionStartInput(isAgy bool, stdin io.Reader) (sessionStartInput, error) {
	if isAgy {
		var in agySessionStartInput
		if err := json.NewDecoder(stdin).Decode(&in); err != nil {
			return sessionStartInput{}, err
		}
		return sessionStartInput{
			workDirs:   in.WorkspacePaths,
			sessionDir: in.ArtifactDirectoryPath,
			sessionID:  in.ConversationID,
		}, nil
	}
	var in claudeSessionStartInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		return sessionStartInput{}, err
	}
	var workDirs []string
	if in.Cwd != "" {
		workDirs = []string{in.Cwd}
	}
	return sessionStartInput{
		workDirs:   workDirs,
		sessionDir: in.ScratchpadDir,
		sessionID:  in.SessionID,
		source:     in.Source,
		model:      in.Model,
	}, nil
}
