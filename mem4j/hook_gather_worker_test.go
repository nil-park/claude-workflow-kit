package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

func TestGatherWorkerQueuesWhenLockedAndConsumesRerunMark(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")
	turnsDir := filepath.Join(dir, "turns")
	if err := saveSessionState(statePath, sessionState{LastGatheredTurn: 0}); err != nil {
		t.Fatal(err)
	}
	turnsPath, _ := resolveTurnRecordPath("sess-q", turnsDir)
	if err := appendTurnRecord(turnsPath, turnRecord{Turn: 1, Prompt: "first"}); err != nil {
		t.Fatal(err)
	}

	unlock, acquired, err := tryAcquireGatherLock(statePath)
	if err != nil || !acquired {
		t.Fatalf("acquire lock: %v", err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	_ = os.WriteFile(cfgPath, []byte(`{"forkWorkers":true}`), 0o600)
	logPath := filepath.Join(dir, "hook.log")
	var entry hookLogEntry
	var stderr bytes.Buffer
	job := gatherJob{Trigger: "session-end", SessionID: "sess-q", StatePath: statePath, TurnIndex: 3, ModelAlias: "opus", ConfigPath: cfgPath, TurnsDir: turnsDir, LogPath: logPath}
	noopGather := func(context.Context, string, string, []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error) {
		t.Fatal("gather should not run while locked")
		return claudecli.GatherReport{}, claudecli.CallMetrics{}, nil
	}
	runGatherWorker(context.Background(), job, noopGather, &entry, &stderr)
	if !entry.Queued || !hasGatherRerunMark(statePath) {
		t.Fatalf("expected queued=true and rerun mark set, got entry=%+v", entry)
	}
	if entry.Turn != 3 {
		t.Fatalf("expected turn=3 logged, got %+v", entry)
	}
	unlock()

	calls := 0
	rerunGather := func(_ context.Context, _, _ string, turns []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error) {
		calls++
		if calls == 1 {
			_ = appendTurnRecord(turnsPath, turnRecord{Turn: 2, Prompt: "second"})
			_ = setGatherRerunMark(statePath)
			return claudecli.GatherReport{Changes: []string{"saved turn"}, Usage: []claudecli.TurnUsage{{Turn: turns[0].Turn, UsedKeys: []string{}}}}, claudecli.CallMetrics{
				Tokens: claudecli.TokenUsage{
					InputTokens:              10,
					CacheCreationInputTokens: 50,
					CacheCreation:            &claudecli.CacheCreationUsage{Ephemeral5mInputTokens: 20, Ephemeral1hInputTokens: 30},
					CacheReadInputTokens:     400,
					OutputTokens:             30,
				},
				CostUSD: 0.99,
			}, nil
		}
		return claudecli.GatherReport{Changes: []string{"saved turn"}, Usage: []claudecli.TurnUsage{{Turn: turns[0].Turn, UsedKeys: []string{}}}}, claudecli.CallMetrics{
			Tokens:  claudecli.TokenUsage{InputTokens: 15, CacheCreationInputTokens: 25, CacheReadInputTokens: 600, OutputTokens: 45},
			CostUSD: 1.50,
		}, nil
	}
	var entry2 hookLogEntry
	runGatherWorker(context.Background(), job, rerunGather, &entry2, &stderr)
	if calls != 2 || entry2.TurnRange != "1..2" || entry2.ChangeCount != 2 {
		t.Fatalf("expected 2 passes covering 1..2, got calls=%d entry=%+v", calls, entry2)
	}
	wantTokens := hookTokenUsage{Input: 25, CacheCreation5m: 20, CacheCreation1h: 55, CacheRead: 1000, Output: 75}
	if entry2.Turn != 3 || entry2.GatherModel != "opus" || entry2.GatherTokens == nil || *entry2.GatherTokens != wantTokens {
		t.Fatalf("expected turn=3, model, and summed GatherTokens %+v, got %+v", wantTokens, entry2)
	}
	sessionLogPath, _, err := resolveHookLogPath(logPath, "sess-q")
	if err != nil {
		t.Fatal(err)
	}
	rawLog, err := os.ReadFile(sessionLogPath)
	if err != nil {
		t.Fatalf("read rerun log: %v", err)
	}
	var statuses []string
	for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
		var le hookLogEntry
		if json.Unmarshal([]byte(line), &le) == nil && le.Event == "claude-distill-rerun" {
			statuses = append(statuses, le.Status)
		}
	}
	if len(statuses) != 2 || statuses[0] != "set" || statuses[1] != "consumed" {
		t.Fatalf("expected rerun log statuses [set consumed], got %v", statuses)
	}
}

func TestGatherWorkerSkipsNotifAndPendingWhenSessionEnded(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")
	turnsDir := filepath.Join(dir, "turns")
	if err := saveSessionState(statePath, sessionState{SessionEnded: true}); err != nil {
		t.Fatal(err)
	}
	turnsPath, _ := resolveTurnRecordPath("sess-end", turnsDir)
	if err := appendTurnRecord(turnsPath, turnRecord{Turn: 1, Prompt: "first", InjectedKeys: []string{"statement:s1"}}); err != nil {
		t.Fatal(err)
	}
	if err := appendTurnRecord(turnsPath, turnRecord{Turn: 2, Prompt: "bye", InjectedKeys: []string{"statement:s2"}}); err != nil {
		t.Fatal(err)
	}

	fakeGather := func(context.Context, string, string, []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error) {
		return claudecli.GatherReport{
			Changes: []string{"stored fact"},
			InstructionProposals: []claudecli.InstructionProposal{
				{Scopes: []string{"박광석"}, Title: "규칙", Body: "본문", Reason: "이유"},
			},
			Usage: []claudecli.TurnUsage{
				{Turn: 1, UsedKeys: []string{"statement:s1"}},
				{Turn: 2, UsedKeys: []string{"statement:s2"}},
			},
		}, claudecli.CallMetrics{}, nil
	}
	cfgPath := filepath.Join(dir, "config.json")
	_ = os.WriteFile(cfgPath, []byte(`{"forkWorkers":true}`), 0o600)
	var entry hookLogEntry
	var stderr bytes.Buffer
	job := gatherJob{Trigger: "session-end", SessionID: "sess-end", StatePath: statePath, ModelAlias: "fable", ConfigPath: cfgPath, TurnsDir: turnsDir}
	runGatherWorker(context.Background(), job, fakeGather, &entry, &stderr)

	if _, err := os.Stat(notificationPathForState(statePath)); !os.IsNotExist(err) {
		t.Fatalf("expected no notification file when session ended, err=%v", err)
	}
	if _, err := os.Stat(pendingInstructionPathForState(statePath)); !os.IsNotExist(err) {
		t.Fatalf("expected no pending file when session ended, err=%v", err)
	}
	raw, err := os.ReadFile(turnsPath)
	if err != nil {
		t.Fatal(err)
	}
	var gatherRecs []gatherTurnRecord
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var rec gatherTurnRecord
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Kind == "gather" {
			gatherRecs = append(gatherRecs, rec)
		}
	}
	if len(gatherRecs) != 2 || len(gatherRecs[0].Changes) != 0 || len(gatherRecs[1].Changes) != 1 ||
		gatherRecs[1].Changes[0] != "stored fact" || len(gatherRecs[0].UsedKeys) != 1 || len(gatherRecs[1].UsedKeys) != 1 {
		t.Fatalf("expected changes only on highest turn and per-turn usedKeys, got %+v", gatherRecs)
	}
	st, _ := loadSessionState(statePath)
	if st.LastGatheredTurn != 2 {
		t.Fatalf("lastGatheredTurn = %d, want 2", st.LastGatheredTurn)
	}
}

func TestPendingInstructionsDeliveredOnShortPromptAndTurnReset(t *testing.T) {
	dir := t.TempDir()
	scratchDir := filepath.Join(dir, "scratch")
	logPath := filepath.Join(dir, "hook.log")
	statePath, _ := resolveSessionStatePath(false, scratchDir, "sess-p", "")
	if err := saveSessionState(statePath, sessionState{
		Turn: turnState{
			Index:        2,
			Prompt:       "old",
			InjectedKeys: []string{"statement:old"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	pendingPath := pendingInstructionPathForState(statePath)
	if err := appendPendingInstruction(pendingPath, claudecli.InstructionProposal{
		Scopes: []string{"박광석", "코드 작성"},
		Title:  "새 지침",
		Body:   "전체 제안 본문 내용",
		Reason: "반복 실수 방지",
	}, time.Now()); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	in := `{"session_id":"sess-p","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"prompt":"응"}`
	if err := run([]string{"hook", "claude-user-prompt", "-log", logPath}, strings.NewReader(in), &stdout, &stderr); err != nil {
		t.Fatalf("claude-user-prompt failed: %v (stderr=%q)", err, stderr.String())
	}
	var parsed claudeHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid hook output %q: %v", stdout.String(), err)
	}
	ctx := parsed.HookSpecificOutput.AdditionalContext
	for _, want := range []string{"새 지침", "박광석, 코드 작성", "전체 제안 본문 내용", "반복 실수 방지"} {
		if !strings.Contains(ctx, want) {
			t.Fatalf("notification block missing %q:\n%s", want, ctx)
		}
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("expected pending file deleted after consumption, err=%v", err)
	}
	st, err := loadSessionState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Turn.Index != 3 || len(st.Turn.InjectedKeys) != 0 {
		t.Fatalf("expected turn 3 with reset InjectedKeys, got %+v", st.Turn)
	}
}
