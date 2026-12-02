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
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

type rewriteJob struct {
	SessionID      string   `json:"sessionId"`
	StatePath      string   `json:"statePath"`
	TranscriptPath string   `json:"transcriptPath,omitempty"`
	Prompt         string   `json:"prompt"`
	TurnIndex      int      `json:"turnIndex"`
	MainModel      string   `json:"mainModel"`
	ActiveScopes   []string `json:"activeScopes,omitempty"`
	LogPath        string   `json:"logPath,omitempty"`
	StateDir       string   `json:"stateDir,omitempty"`
	ConfigPath     string   `json:"configPath,omitempty"`
	CredPath       string   `json:"credPath,omitempty"`
	GCPCredPath    string   `json:"gcpCredPath,omitempty"`
	Threshold      float64  `json:"threshold"`
	Limit          int      `json:"limit"`
}

func rewriteJobPathForState(statePath string, turnIndex int) string {
	if statePath == "" {
		return ""
	}
	name := fmt.Sprintf("mem4j-rewrite-job-%d-%d.json", turnIndex, time.Now().UnixNano())
	return filepath.Join(filepath.Dir(statePath), name)
}

func saveRewriteJob(path string, job rewriteJob) error {
	return writeJSONFileAtomic(path, ".mem4j-rewrite-job-*.tmp", job)
}

func loadRewriteJob(path string) (rewriteJob, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return rewriteJob{}, err
	}
	var job rewriteJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return rewriteJob{}, err
	}
	return job, nil
}

func startDetachedRewriteWorker(jobPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	cmd := exec.Command(exe, "hook", "claude-rewrite-worker", jobPath)
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start rewrite worker: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func parseRewriteWorkerHook(args []string) (parsedCommand, error) {
	if len(args) != 1 || args[0] == "" {
		return parsedCommand{}, errors.New("usage: mem4j hook claude-rewrite-worker <job-file>")
	}
	jobPath := args[0]
	return parsedCommand{
		execNoStore: func(_, stderr io.Writer) error {
			runRewriteWorkerHook(jobPath, stderr)
			return nil
		},
	}, nil
}

func runRewriteWorkerHook(jobPath string, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: "claude-rewrite-worker", Status: "ok"}
	logPath, sessionID := "", ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, sessionID, entry)
	}()

	job, err := loadRewriteJob(jobPath)
	_ = os.Remove(jobPath)
	if err != nil {
		logWorkerError(&entry, stderr, fmt.Errorf("load rewrite job: %w", err))
		return
	}
	logPath, sessionID = job.LogPath, job.SessionID
	entry.Turn = job.TurnIndex
	entry.ActiveScopes = job.ActiveScopes
	if !checkWorkerSwitches(job.ConfigPath, &entry) {
		return
	}

	rewriteStart := time.Now()
	query, rewriteMetrics, err := claudecli.RunRewrite(context.Background(), job.SessionID, job.MainModel, job.Prompt)
	entry.RewriteMs = time.Since(rewriteStart).Milliseconds()
	entry.RewriteModel = job.MainModel
	entry.RewriteTokens = tokenUsageFromCLI(rewriteMetrics.Tokens)
	if err != nil {
		logWorkerError(&entry, stderr, err)
		return
	}
	if query == "" {
		entry.Status = "skipped"
		entry.Reason = "empty_rewrite"
		return
	}
	entry.RewrittenQuery = query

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
