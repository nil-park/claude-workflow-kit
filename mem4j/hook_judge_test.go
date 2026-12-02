package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

func TestApplyJudgeKeepMapsNumbersAndIgnoresOutOfRange(t *testing.T) {
	stmts := []Statement{
		{Key: "s1", Title: "stmt 1"},
		{Key: "s2", Title: "stmt 2"},
	}
	events := []Event{
		{Key: "e1", Title: "event 1"},
		{Key: "e2", Title: "event 2"},
	}

	keptS, keptE, keptKeys, droppedKeys := applyJudgeKeep(stmts, events, []int{-1, 0, 2, 2, 3, 99})
	if len(keptS) != 1 || keptS[0].Key != "s2" {
		t.Fatalf("keptS = %+v, want [s2]", keptS)
	}
	if len(keptE) != 1 || keptE[0].Key != "e1" {
		t.Fatalf("keptE = %+v, want [e1]", keptE)
	}
	if !slices.Equal(keptKeys, []string{"statement:s2", "event:e1"}) {
		t.Fatalf("keptKeys = %v", keptKeys)
	}
	if !slices.Equal(droppedKeys, []string{"statement:s1", "event:e2"}) {
		t.Fatalf("droppedKeys = %v", droppedKeys)
	}
}

func TestRunJudgeFilterFailOpenOnError(t *testing.T) {
	stmts := []Statement{{Key: "s1", Title: "stmt 1"}}
	events := []Event{{Key: "e1", Title: "event 1"}}

	failingJudge := func(context.Context, string, []string, []claudecli.JudgeCandidate) (claudecli.JudgeResult, claudecli.CallMetrics, error) {
		return claudecli.JudgeResult{Keep: nil, Rewrite: true}, claudecli.CallMetrics{
			Tokens:  claudecli.TokenUsage{InputTokens: 30, OutputTokens: 5},
			CostUSD: 0.001,
		}, errors.New("timeout")
	}
	outcome, err := runJudgeFilter(context.Background(), "prompt", []string{"박광석"}, stmts, events, failingJudge)
	if err == nil {
		t.Fatal("expected error from failing judge")
	}
	if outcome.metrics.Tokens.InputTokens != 30 || outcome.metrics.CostUSD != 0.001 {
		t.Fatalf("expected metrics preserved on error, got %+v", outcome.metrics)
	}
	if len(outcome.keptStatements) != 1 || len(outcome.keptEvents) != 1 {
		t.Fatalf("expected all candidates kept on error, got %+v", outcome)
	}
	if outcome.rewrite {
		t.Fatal("expected rewrite=false on judge error")
	}
	if len(outcome.droppedKeys) != 0 {
		t.Fatalf("expected no dropped keys on error, got %v", outcome.droppedKeys)
	}
	if !slices.Equal(outcome.keptKeys, []string{"statement:s1", "event:e1"}) {
		t.Fatalf("keptKeys = %v", outcome.keptKeys)
	}
}

func TestRemindersBypassJudgeFilter(t *testing.T) {
	reminders := []Reminder{{Key: "r1", Title: "rule 1", Body: "body 1"}}
	stmts := []Statement{{Key: "s1", Title: "stmt 1"}}

	dropAllJudge := func(_ context.Context, _ string, _ []string, candidates []claudecli.JudgeCandidate) (claudecli.JudgeResult, claudecli.CallMetrics, error) {
		if len(candidates) != 1 || candidates[0].Kind != "statement" {
			t.Fatalf("expected only statement candidate, got %+v", candidates)
		}
		return claudecli.JudgeResult{Keep: []int{}, Rewrite: true}, claudecli.CallMetrics{}, nil
	}
	outcome, err := runJudgeFilter(context.Background(), "이거 고쳐줘", []string{"박광석"}, stmts, nil, dropAllJudge)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !outcome.rewrite || len(outcome.keptStatements) != 0 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	injected := typedKeysForItems(reminders, outcome.keptStatements, outcome.keptEvents)
	if !slices.Equal(injected, []string{"reminder:r1"}) {
		t.Fatalf("injected keys = %v, want [reminder:r1]", injected)
	}
}

func TestRewriteJobRoundTripAndHiddenHelp(t *testing.T) {
	dir := t.TempDir()
	jobPath := rewriteJobPathForState(filepath.Join(dir, "mem4j-state.json"), 4)
	want := rewriteJob{
		SessionID:      "sess-1",
		StatePath:      filepath.Join(dir, "mem4j-state.json"),
		TranscriptPath: filepath.Join(dir, "transcript.jsonl"),
		Prompt:         "이거 고쳐줘",
		TurnIndex:      4,
		MainModel:      "claude-opus-5-5",
		ActiveScopes:   []string{"박광석", "코드 작성"},
		LogPath:        filepath.Join(dir, "hook.log"),
		Threshold:      0.75,
		Limit:          5,
	}
	if err := saveRewriteJob(jobPath, want); err != nil {
		t.Fatalf("saveRewriteJob failed: %v", err)
	}
	got, err := loadRewriteJob(jobPath)
	if err != nil {
		t.Fatalf("loadRewriteJob failed: %v", err)
	}
	if got.SessionID != want.SessionID || got.TurnIndex != want.TurnIndex ||
		got.MainModel != want.MainModel || got.Prompt != want.Prompt ||
		!slices.Equal(got.ActiveScopes, want.ActiveScopes) ||
		got.Threshold != want.Threshold || got.Limit != want.Limit {
		t.Fatalf("round trip mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"hook", "--help"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("hook --help failed: %v", err)
	}
	if strings.Contains(stdout.String(), "claude-rewrite-worker") {
		t.Fatalf("hidden rewrite worker appeared in help output:\n%s", stdout.String())
	}
}

func TestHookConfigSwitchDefaultsAndToggle(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name      string
		raw       string
		wantMem   bool
		wantForks bool
	}{
		{"absent defaults", `{"scopes":["박광석"]}`, true, false},
		{"memory false disables forks too", `{"memory":false,"forkWorkers":true}`, false, false},
		{"forkWorkers false", `{"memory":true,"forkWorkers":false}`, true, false},
		{"forkWorkers true", `{"forkWorkers":true}`, true, true},
	}
	for _, tc := range cases {
		cfgPath := filepath.Join(dir, tc.name+".json")
		if err := os.WriteFile(cfgPath, []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadHookConfig(cfgPath)
		if err != nil {
			t.Fatalf("%s: loadHookConfig: %v", tc.name, err)
		}
		if cfg.memoryEnabled() != tc.wantMem || cfg.forkWorkersEnabled() != tc.wantForks {
			t.Fatalf("%s: memory=%v forks=%v, want %v/%v", tc.name, cfg.memoryEnabled(), cfg.forkWorkersEnabled(), tc.wantMem, tc.wantForks)
		}
		if got := shouldStartRewriteWorker(cfg, true); got != tc.wantForks {
			t.Fatalf("%s: shouldStartRewriteWorker(true) = %v, want %v", tc.name, got, tc.wantForks)
		}
		if shouldStartRewriteWorker(cfg, false) {
			t.Fatalf("%s: expected false when judge rewrite is false", tc.name)
		}
	}
}
