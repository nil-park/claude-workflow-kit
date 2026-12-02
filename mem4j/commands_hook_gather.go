package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

type claudeLifecycleInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	ScratchpadDir  string `json:"scratchpad_dir"`
}

type gatherJob struct {
	Trigger              string         `json:"trigger"`
	SessionID            string         `json:"sessionId"`
	StatePath            string         `json:"statePath"`
	TranscriptPath       string         `json:"transcriptPath,omitempty"`
	TurnIndex            int            `json:"turnIndex,omitempty"`
	Prompt               string         `json:"prompt,omitempty"`
	LastAssistantMessage string         `json:"lastAssistantMessage,omitempty"`
	InjectedItems        []injectedItem `json:"injectedItems,omitempty"`
	ModelAlias           string         `json:"modelAlias"`
	LogPath              string         `json:"logPath,omitempty"`
	StateDir             string         `json:"stateDir,omitempty"`
	TurnsDir             string         `json:"turnsDir,omitempty"`
}

func gatherJobPathForState(statePath, trigger string) string {
	if statePath == "" {
		return ""
	}
	name := fmt.Sprintf("mem4j-gather-job-%s-%d.json", trigger, time.Now().UnixNano())
	return filepath.Join(filepath.Dir(statePath), name)
}

func saveGatherJob(path string, job gatherJob) error {
	return writeJSONFileAtomic(path, ".mem4j-gather-job-*.tmp", job)
}

func loadGatherJob(path string) (gatherJob, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return gatherJob{}, err
	}
	var job gatherJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return gatherJob{}, err
	}
	return job, nil
}

func startDetachedGatherWorker(jobPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	cmd := exec.Command(exe, "hook", "claude-gather-worker", jobPath)
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start gather worker: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func launchGatherWorker(job gatherJob, entry *hookLogEntry, stderr io.Writer) {
	if !isHighTierAlias(job.ModelAlias) || job.SessionID == "" || job.StatePath == "" {
		return
	}
	jobPath := gatherJobPathForState(job.StatePath, job.Trigger)
	if err := saveGatherJob(jobPath, job); err != nil {
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		return
	}
	if err := startDetachedGatherWorker(jobPath); err != nil {
		_ = os.Remove(jobPath)
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		return
	}
	entry.WorkerStarted = true
}

func parsePreCompactHook(args []string, stdin io.Reader) (parsedCommand, error) {
	return parseLifecycleGatherHook("pre-compact", "claude-pre-compact", args, stdin)
}

func parseSessionEndHook(args []string, stdin io.Reader) (parsedCommand, error) {
	return parseLifecycleGatherHook("session-end", "claude-session-end", args, stdin)
}

func parseLifecycleGatherHook(trigger, event string, args []string, stdin io.Reader) (parsedCommand, error) {
	fs := flag.NewFlagSet("hook "+event, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	logPath := fs.String("log", "", "hook JSONL log file (default ~/.config/mem4j/hook.log)")
	stateDir := fs.String("state-dir", "", "override directory for session state files")
	turnsDir := fs.String("turns-dir", "", "override directory for turn record JSONL files")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	logFile, sDir, tDir := *logPath, *stateDir, *turnsDir
	return parsedCommand{
		execNoStore: func(_, stderr io.Writer) error {
			runLifecycleGatherHook(trigger, event, logFile, sDir, tDir, stdin, stderr)
			return nil
		},
	}, nil
}

func runLifecycleGatherHook(trigger, event, logPath, stateDir, turnsDir string, stdin io.Reader, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: event, Status: "ok", Trigger: trigger}
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, entry)
	}()

	var in claudeLifecycleInput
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
	statePath, _ := resolveSessionStatePath(false, in.ScratchpadDir, in.SessionID, stateDir)
	var st sessionState
	if trigger == "session-end" {
		if err := updateSessionState(statePath, func(cur *sessionState) {
			cur.SessionEnded = true
			st = *cur
		}); err != nil {
			appendEntryError(&entry, err)
			fmt.Fprintln(stderr, "mem4j hook:", err)
			st, _ = loadSessionState(statePath)
		}
	} else {
		st, _ = loadSessionState(statePath)
	}
	alias := resolveMainModelAlias(in.TranscriptPath, st.Model)
	launchGatherWorker(gatherJob{
		Trigger:        trigger,
		SessionID:      in.SessionID,
		StatePath:      statePath,
		TranscriptPath: in.TranscriptPath,
		TurnIndex:      st.Turn.Index,
		ModelAlias:     alias,
		LogPath:        logPath,
		StateDir:       stateDir,
		TurnsDir:       turnsDir,
	}, &entry, stderr)
}

func toClaudeInjected(items []injectedItem) []claudecli.InjectedMemory {
	if len(items) == 0 {
		return nil
	}
	out := make([]claudecli.InjectedMemory, 0, len(items))
	for _, item := range items {
		out = append(out, claudecli.InjectedMemory{
			Kind:  item.Kind,
			Title: item.Title,
			Body:  item.Body,
		})
	}
	return out
}

func updateTurnRange(existing string, first, last int) string {
	if existing == "" {
		if first == last {
			return fmt.Sprintf("%d", first)
		}
		return fmt.Sprintf("%d..%d", first, last)
	}
	start := existing
	if idx := strings.Index(existing, ".."); idx >= 0 {
		start = existing[:idx]
	}
	return fmt.Sprintf("%s..%d", start, last)
}
