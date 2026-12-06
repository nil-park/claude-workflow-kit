package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

const maxAugmentQueryRunes = 300

func isValidAugmentQuery(query string) bool {
	if query == "" || strings.ContainsAny(query, "\r\n") {
		return false
	}
	return utf8.RuneCountInString(query) <= maxAugmentQueryRunes
}

type augmentJob struct {
	SessionID      string   `json:"sessionId"`
	StatePath      string   `json:"statePath"`
	TranscriptPath string   `json:"transcriptPath,omitempty"`
	Prompt         string   `json:"prompt"`
	TurnIndex      int      `json:"turnIndex"`
	ActiveScopes   []string `json:"activeScopes,omitempty"`
	LogPath        string   `json:"logPath,omitempty"`
	StateDir       string   `json:"stateDir,omitempty"`
	ConfigPath     string   `json:"configPath,omitempty"`
	CredPath       string   `json:"credPath,omitempty"`
	GCPCredPath    string   `json:"gcpCredPath,omitempty"`
	Threshold      float64  `json:"threshold"`
	Limit          int      `json:"limit"`
}

func augmentJobPathForState(statePath string, turnIndex int) string {
	if statePath == "" {
		return ""
	}
	name := fmt.Sprintf("mem4j-augment-job-%d-%d.json", turnIndex, time.Now().UnixNano())
	return filepath.Join(filepath.Dir(statePath), name)
}

func saveAugmentJob(path string, job augmentJob) error {
	return writeJSONFileAtomic(path, ".mem4j-augment-job-*.tmp", job)
}

func loadAugmentJob(path string) (augmentJob, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return augmentJob{}, err
	}
	var job augmentJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return augmentJob{}, err
	}
	return job, nil
}

func startDetachedAugmentWorker(jobPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	cmd := exec.Command(exe, "hook", "claude-augment-worker", jobPath)
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start augment worker: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func parseAugmentWorkerHook(args []string) (parsedCommand, error) {
	if len(args) != 1 || args[0] == "" {
		return parsedCommand{}, errors.New("usage: mem4j hook claude-augment-worker <job-file>")
	}
	jobPath := args[0]
	return parsedCommand{
		execNoStore: func(_, stderr io.Writer) error {
			runAugmentWorkerHook(jobPath, stderr)
			return nil
		},
	}, nil
}

func runAugmentWorkerHook(jobPath string, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: "claude-augment-worker", Status: "ok"}
	logPath, sessionID := "", ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, sessionID, entry)
	}()

	job, err := loadAugmentJob(jobPath)
	_ = os.Remove(jobPath)
	if err != nil {
		logWorkerError(&entry, stderr, fmt.Errorf("load augment job: %w", err))
		return
	}
	logPath, sessionID = job.LogPath, job.SessionID
	entry.Turn = job.TurnIndex
	entry.ActiveScopes = job.ActiveScopes
	if !checkWorkerSwitches(job.ConfigPath, &entry) {
		return
	}

	turns, err := extractRecentTranscriptTurns(job.TranscriptPath, job.Prompt)
	if err != nil {
		logWorkerError(&entry, stderr, fmt.Errorf("read transcript turns: %w", err))
		return
	}
	if len(turns) == 0 {
		entry.Status = "skipped"
		entry.Reason = "no_transcript_turns"
		return
	}

	augmentStart := time.Now()
	query, augmentMetrics, err := claudecli.RunAugment(context.Background(), turns, job.Prompt)
	entry.AugmentMs = time.Since(augmentStart).Milliseconds()
	entry.AugmentModel = claudecli.AugmentModel
	entry.AugmentTokens = tokenUsageFromCLI(augmentMetrics.Tokens)
	entry.AugmentCostUSD = augmentMetrics.CostUSD
	if err != nil {
		logWorkerError(&entry, stderr, err)
		return
	}
	entry.AugmentedQuery = query
	if !isValidAugmentQuery(query) {
		entry.Status = "skipped"
		entry.Reason = "invalid_augment_query"
		return
	}

	opts := hookOptions{
		configPath:  job.ConfigPath,
		credPath:    job.CredPath,
		gcpCredPath: job.GCPCredPath,
		logPath:     job.LogPath,
		stateDir:    job.StateDir,
		threshold:   job.Threshold,
		limit:       job.Limit,
	}
	recallStart := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	s, closeStore, err := openStore(ctx, opts.credPath)
	if err != nil {
		entry.RecallMs = time.Since(recallStart).Milliseconds()
		logWorkerError(&entry, stderr, err)
		return
	}
	defer closeStore()

	reminders, statements, events, err := recallPromptItems(ctx, s, opts, job.ActiveScopes, query)
	entry.RecallMs = time.Since(recallStart).Milliseconds()
	if err != nil {
		logWorkerError(&entry, stderr, err)
		return
	}
	recordPromptMatches(&entry, reminders, statements, events)

	st, _ := loadSessionState(job.StatePath)
	newR, newS, newE, _, dupDropped := filterOutInjected(st.InjectedKeys, reminders, statements, events)
	entry.DroppedKeys = dupDropped

	keptS, keptE := newS, newE
	if len(newS)+len(newE) > 0 {
		outcome, judgeErr := runJudgeFilter(context.Background(), job.Prompt, job.ActiveScopes, newS, newE, claudecli.RunJudge)
		entry.JudgeMs = outcome.judgeMs
		entry.JudgeModel = claudecli.JudgeModel
		entry.JudgeTokens = tokenUsageFromCLI(outcome.metrics.Tokens)
		entry.JudgeCostUSD = outcome.metrics.CostUSD
		entry.JudgeCandidates = outcome.candidateKeys
		entry.JudgeKept = outcome.keptKeys
		entry.JudgeDropped = outcome.droppedKeys
		if judgeErr != nil {
			appendEntryError(&entry, judgeErr)
			fmt.Fprintln(stderr, "mem4j hook:", judgeErr)
		}
		keptS, keptE = outcome.keptStatements, outcome.keptEvents
	}
	if len(newR) == 0 && len(keptS) == 0 && len(keptE) == 0 {
		entry.Status = "skipped"
		entry.Reason = "no_items_after_filter"
		return
	}

	if err := saveAsyncRecallResult(asyncRecallPathForState(job.StatePath), asyncRecallResult{
		Turn:       job.TurnIndex,
		Query:      query,
		Reminders:  newR,
		Statements: keptS,
		Events:     keptE,
	}); err != nil {
		logWorkerError(&entry, stderr, err)
		return
	}
	entry.ResultWritten = true
}

func logWorkerError(entry *hookLogEntry, stderr io.Writer, err error) {
	entry.Status = "error"
	appendEntryError(entry, err)
	fmt.Fprintln(stderr, "mem4j hook:", err)
}
