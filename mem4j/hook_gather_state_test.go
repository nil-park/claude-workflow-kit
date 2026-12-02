package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

func TestModelFamilyAliasAndHighTier(t *testing.T) {
	cases := []struct {
		modelID  string
		want     string
		highTier bool
	}{
		{"claude-opus-4-6", "opus", true},
		{"Claude-Opus-5-5", "opus", true},
		{"claude-fable-1-0", "fable", true},
		{"claude-sonnet-4-6", "sonnet", false},
		{"claude-haiku-4-5-20251001", "haiku", false},
		{"gpt-5", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got := modelFamilyAlias(tc.modelID)
		if got != tc.want {
			t.Fatalf("modelFamilyAlias(%q) = %q, want %q", tc.modelID, got, tc.want)
		}
		if isHighTierAlias(got) != tc.highTier {
			t.Fatalf("isHighTierAlias(%q) = %v, want %v", got, isHighTierAlias(got), tc.highTier)
		}
	}
}

func TestGatherJobRoundTripAndHelpVisibility(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")
	jobPath := gatherJobPathForState(statePath, "stop")
	want := gatherJob{
		Trigger:              "stop",
		SessionID:            "sess-g1",
		StatePath:            statePath,
		TranscriptPath:       filepath.Join(dir, "transcript.jsonl"),
		TurnIndex:            7,
		Prompt:               "테스트 추가하자",
		LastAssistantMessage: "추가했습니다.",
		InjectedItems:        []injectedItem{{Kind: "statement", Title: "t", Body: "b"}},
		ModelAlias:           "opus",
		LogPath:              filepath.Join(dir, "hook.log"),
		TurnsDir:             filepath.Join(dir, "turns"),
	}
	if err := saveGatherJob(jobPath, want); err != nil {
		t.Fatalf("saveGatherJob: %v", err)
	}
	got, err := loadGatherJob(jobPath)
	if err != nil {
		t.Fatalf("loadGatherJob: %v", err)
	}
	if got.Trigger != want.Trigger || got.SessionID != want.SessionID ||
		got.ModelAlias != want.ModelAlias || got.TurnIndex != want.TurnIndex ||
		len(got.InjectedItems) != 1 || got.InjectedItems[0].Body != "b" {
		t.Fatalf("round trip mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"hook", "--help"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("hook --help failed: %v", err)
	}
	help := stdout.String()
	if strings.Contains(help, "claude-gather-worker") {
		t.Fatalf("hidden gather worker appeared in help:\n%s", help)
	}
	for _, visible := range []string{"claude-pre-compact", "claude-session-end"} {
		if !strings.Contains(help, visible) {
			t.Fatalf("expected %q in help:\n%s", visible, help)
		}
	}
}

func TestLoadTurnsAfterKeepsLastLinePerTurnAndSkipsGatherRecords(t *testing.T) {
	dir := t.TempDir()
	turnsPath := filepath.Join(dir, "sess.jsonl")
	lines := strings.Join([]string{
		`{"ts":"2026-12-01T00:00:00Z","turn":1,"prompt":"p1","injectedKeys":["statement:s1"]}`,
		`{"kind":"gather","ts":"2026-12-01T00:01:00Z","turn":1,"usedKeys":["statement:s1"],"changes":["c1"]}`,
		`{"ts":"2026-12-01T00:02:00Z","turn":2,"prompt":"p2 first","injectedKeys":["reminder:r1"]}`,
		`{"ts":"2026-12-01T00:02:10Z","turn":2,"prompt":"p2 final","injectedKeys":["reminder:r1","statement:s2"]}`,
		`{"ts":"2026-12-01T00:03:00Z","turn":3,"prompt":"p3"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(turnsPath, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := loadTurnsAfter(turnsPath, 1)
	if err != nil {
		t.Fatalf("loadTurnsAfter: %v", err)
	}
	if len(got) != 2 || got[0].Turn != 2 || got[1].Turn != 3 {
		t.Fatalf("got turns %+v, want [2, 3]", got)
	}
	if got[0].Prompt != "p2 final" || !slices.Equal(got[0].InjectedKeys, []string{"reminder:r1", "statement:s2"}) {
		t.Fatalf("expected last line for turn 2, got %+v", got[0])
	}
}

func TestAdvanceLastGatheredTurnNeverLowers(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")
	if err := saveSessionState(statePath, sessionState{LastGatheredTurn: 5}); err != nil {
		t.Fatal(err)
	}
	if err := advanceLastGatheredTurn(statePath, 3); err != nil {
		t.Fatal(err)
	}
	st, err := loadSessionState(statePath)
	if err != nil || st.LastGatheredTurn != 5 {
		t.Fatalf("lastGatheredTurn = %d (err=%v), want 5", st.LastGatheredTurn, err)
	}
	if err := advanceLastGatheredTurn(statePath, 8); err != nil {
		t.Fatal(err)
	}
	st, err = loadSessionState(statePath)
	if err != nil || st.LastGatheredTurn != 8 {
		t.Fatalf("lastGatheredTurn = %d (err=%v), want 8", st.LastGatheredTurn, err)
	}
}

func TestGatherRunLockStaleTakeoverAndHeldBehavior(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")

	unlock, acquired, err := tryAcquireGatherLock(statePath, time.Hour)
	if err != nil || !acquired {
		t.Fatalf("first acquire: acquired=%v err=%v", acquired, err)
	}
	if _, secondAcquired, err := tryAcquireGatherLock(statePath, time.Hour); err != nil || secondAcquired {
		t.Fatalf("expected held lock to fail acquire: acquired=%v err=%v", secondAcquired, err)
	}
	unlock()

	lockPath := gatherLockPathForState(statePath)
	if err := os.WriteFile(lockPath, []byte("99999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	unlock2, takenOver, err := tryAcquireGatherLock(statePath, time.Hour)
	if err != nil || !takenOver {
		t.Fatalf("expected stale lock takeover: acquired=%v err=%v", takenOver, err)
	}
	unlock2()
}

func TestGatherWorkerRefreshesLockMtimeBetweenPasses(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")
	turnsDir := filepath.Join(dir, "turns")
	turnsPath, _ := resolveTurnRecordPath("sess-touch", turnsDir)
	_ = appendTurnRecord(turnsPath, turnRecord{Turn: 1, Prompt: "p1"})

	lockPath := gatherLockPathForState(statePath)
	passes := 0
	gatherFn := func(context.Context, string, string, []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error) {
		passes++
		if passes == 1 {
			old := time.Now().Add(-2 * time.Hour)
			if err := os.Chtimes(lockPath, old, old); err != nil {
				t.Fatal(err)
			}
			_ = appendTurnRecord(turnsPath, turnRecord{Turn: 2, Prompt: "p2"})
			_ = setGatherRerunMark(statePath)
		} else if _, acquired, err := tryAcquireGatherLock(statePath, time.Hour); err != nil || acquired {
			t.Fatalf("expected refreshed lock to remain held on pass 2, acquired=%v err=%v", acquired, err)
		}
		return claudecli.GatherReport{Changes: []string{}, InstructionProposals: []claudecli.InstructionProposal{}, Usage: []claudecli.TurnUsage{}}, claudecli.CallMetrics{}, nil
	}
	cfgPath := filepath.Join(dir, "config.json")
	_ = os.WriteFile(cfgPath, []byte(`{"forkWorkers":true}`), 0o600)
	var entry hookLogEntry
	var stderr bytes.Buffer
	job := gatherJob{Trigger: "session-end", SessionID: "sess-touch", StatePath: statePath, ModelAlias: "opus", ConfigPath: cfgPath, TurnsDir: turnsDir}
	runGatherWorker(context.Background(), job, nil, gatherFn, time.Hour, &entry, &stderr)
	if passes != 2 {
		t.Fatalf("passes = %d, want 2", passes)
	}
}
