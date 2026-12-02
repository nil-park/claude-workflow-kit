package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

const maxHookLogBytes int64 = 5 * 1024 * 1024

type hookTokenUsage struct {
	Input         int `json:"input,omitempty"`
	CacheCreation int `json:"cacheCreation,omitempty"`
	CacheRead     int `json:"cacheRead,omitempty"`
	Output        int `json:"output,omitempty"`
}

func tokenUsageFromCLI(u claudecli.TokenUsage) *hookTokenUsage {
	if u.IsZero() {
		return nil
	}
	return &hookTokenUsage{
		Input:         u.InputTokens,
		CacheCreation: u.CacheCreationInputTokens,
		CacheRead:     u.CacheReadInputTokens,
		Output:        u.OutputTokens,
	}
}

func addTokenUsage(dst **hookTokenUsage, u claudecli.TokenUsage) {
	if u.IsZero() {
		return
	}
	if *dst == nil {
		*dst = &hookTokenUsage{}
	}
	(*dst).Input += u.InputTokens
	(*dst).CacheCreation += u.CacheCreationInputTokens
	(*dst).CacheRead += u.CacheReadInputTokens
	(*dst).Output += u.OutputTokens
}

type hookLogEntry struct {
	Timestamp       string          `json:"ts"`
	Event           string          `json:"event"`
	Status          string          `json:"status"`
	Reason          string          `json:"reason,omitempty"`
	ActiveScopes    []string        `json:"activeScopes,omitempty"`
	MatchedKeys     []string        `json:"matchedKeys,omitempty"`
	DroppedKeys     []string        `json:"droppedKeys,omitempty"`
	JudgeCandidates []string        `json:"judgeCandidates,omitempty"`
	JudgeKept       []string        `json:"judgeKept,omitempty"`
	JudgeDropped    []string        `json:"judgeDropped,omitempty"`
	Rewrite         *bool           `json:"rewrite,omitempty"`
	WorkerStarted   bool            `json:"workerStarted,omitempty"`
	Trigger         string          `json:"trigger,omitempty"`
	Gate            *bool           `json:"gate,omitempty"`
	GateMs          int64           `json:"gateMs,omitempty"`
	GateTokens      *hookTokenUsage `json:"gateTokens,omitempty"`
	GateCostUSD     float64         `json:"gateCostUsd,omitempty"`
	Queued          bool            `json:"queued,omitempty"`
	TurnRange       string          `json:"turnRange,omitempty"`
	ChangeCount     int             `json:"changeCount,omitempty"`
	ProposalCount   int             `json:"proposalCount,omitempty"`
	GatherMs        int64           `json:"gatherMs,omitempty"`
	GatherTokens    *hookTokenUsage `json:"gatherTokens,omitempty"`
	RewrittenQuery  string          `json:"rewrittenQuery,omitempty"`
	ResultWritten   bool            `json:"resultWritten,omitempty"`
	TopScore        float64         `json:"topScore,omitempty"`
	JudgeMs         int64           `json:"judgeMs,omitempty"`
	JudgeTokens     *hookTokenUsage `json:"judgeTokens,omitempty"`
	JudgeCostUSD    float64         `json:"judgeCostUsd,omitempty"`
	RewriteMs       int64           `json:"rewriteMs,omitempty"`
	RewriteTokens   *hookTokenUsage `json:"rewriteTokens,omitempty"`
	RecallMs        int64           `json:"recallMs,omitempty"`
	DurationMs      int64           `json:"durationMs"`
	Error           string          `json:"error,omitempty"`
}

func appendHookLog(logPath string, entry hookLogEntry) {
	appendHookLogWithLimit(logPath, entry, maxHookLogBytes)
}

func appendHookLogWithLimit(logPath string, entry hookLogEntry, maxBytes int64) {
	if logPath == "" {
		var err error
		logPath, err = defaultHookLogPath()
		if err != nil {
			return
		}
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return
	}
	rotateHookLogIfNeeded(logPath, maxBytes)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(entry); err != nil {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(buf.Bytes())
}

func rotateHookLogIfNeeded(logPath string, maxBytes int64) {
	if maxBytes <= 0 {
		return
	}
	info, err := os.Stat(logPath)
	if err != nil || info.Size() < maxBytes {
		return
	}
	// os.Rename replaces an existing backup on POSIX and Windows alike;
	// avoiding a prior Remove preserves the backup if Rename fails.
	_ = os.Rename(logPath, logPath+".1")
}

func appendEntryError(entry *hookLogEntry, err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	if entry.Error == "" {
		entry.Error = msg
		return
	}
	entry.Error += "; " + msg
}
