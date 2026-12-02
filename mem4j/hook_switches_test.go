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

func TestMemoryDisabledSkipsEveryHookSubcommand(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"scopes":["박광석"],"memory":false,"forkWorkers":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scratchDir := filepath.Join(dir, "scratch")
	turnsDir := filepath.Join(dir, "turns")

	cases := []struct {
		action        string
		extraFlags    []string
		stdin         string
		wantOut       string
		wantSessionID string
	}{
		{"claude-session-start", nil, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `}`, "", "s1"},
		{"agy-session-start", nil, `{"conversationId":"c1","artifactDirectoryPath":` + mustJSON(t, scratchDir) + `}`, "{}\n", "c1"},
		{"claude-user-prompt", nil, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"prompt":"hello world test"}`, "", "s1"},
		{"agy-pre-invocation", nil, `{"conversationId":"c1","artifactDirectoryPath":` + mustJSON(t, scratchDir) + `,"lastUserInput":"hello world test"}`, "{}\n", "c1"},
		{"claude-post-tool-use", nil, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"tool_name":"Bash","tool_input":{"command":"go test"}}`, "", ""},
		{"claude-stop", []string{"-turns-dir", turnsDir}, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"last_assistant_message":"done"}`, "", ""},
		{"claude-pre-compact", []string{"-turns-dir", turnsDir}, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `}`, "", ""},
		{"claude-session-end", []string{"-turns-dir", turnsDir}, `{"session_id":"s1","scratchpad_dir":` + mustJSON(t, scratchDir) + `}`, "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			subDir := t.TempDir()
			logPath := filepath.Join(subDir, "hook.log")
			args := append([]string{"hook", tc.action, "-config", cfgPath, "-log", logPath}, tc.extraFlags...)
			var stdout, stderr bytes.Buffer
			if err := run(args, strings.NewReader(tc.stdin), &stdout, &stderr); err != nil {
				t.Fatalf("%s failed: %v (stderr=%q)", tc.action, err, stderr.String())
			}
			if stdout.String() != tc.wantOut {
				t.Fatalf("%s stdout = %q, want %q", tc.action, stdout.String(), tc.wantOut)
			}
			wantPath := logPath
			if tc.wantSessionID != "" {
				wantPath = filepath.Join(subDir, "logs", tc.wantSessionID+".jsonl")
			}
			raw, err := os.ReadFile(wantPath)
			if err != nil {
				t.Fatalf("%s log missing at %s: %v", tc.action, wantPath, err)
			}
			var entry hookLogEntry
			if err := json.Unmarshal(bytes.TrimSpace(raw), &entry); err != nil {
				t.Fatalf("%s log JSON: %v", tc.action, err)
			}
			if entry.Status != "skipped" || entry.Reason != "memory_disabled" {
				t.Fatalf("%s log = %+v, want skipped/memory_disabled", tc.action, entry)
			}
		})
	}
}

func TestForkWorkersSwitchDecidesJobCreationAndPreservesTurnAndSessionEnd(t *testing.T) {
	dir := t.TempDir()
	offCfg := filepath.Join(dir, "off.json")
	if err := os.WriteFile(offCfg, []byte(`{"scopes":["박광석"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scratchDir := filepath.Join(dir, "scratch")
	turnsDir := filepath.Join(dir, "turns")
	statePath, _ := resolveSessionStatePath(false, scratchDir, "s-off", "")
	if err := saveSessionState(statePath, sessionState{
		Model: "claude-opus-5-5",
		Turn:  turnState{Index: 1, Prompt: "test prompt"},
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		action string
		stdin  string
	}{
		{"claude-stop", `{"session_id":"s-off","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"last_assistant_message":"ok"}`},
		{"claude-pre-compact", `{"session_id":"s-off","scratchpad_dir":` + mustJSON(t, scratchDir) + `}`},
		{"claude-session-end", `{"session_id":"s-off","scratchpad_dir":` + mustJSON(t, scratchDir) + `}`},
	} {
		subDir := t.TempDir()
		logPath := filepath.Join(subDir, "hook.log")
		var stdout, stderr bytes.Buffer
		args := []string{"hook", tc.action, "-config", offCfg, "-log", logPath, "-turns-dir", turnsDir}
		if err := run(args, strings.NewReader(tc.stdin), &stdout, &stderr); err != nil {
			t.Fatalf("%s failed: %v", tc.action, err)
		}
		raw, err := os.ReadFile(filepath.Join(subDir, "logs", "s-off.jsonl"))
		if err != nil {
			t.Fatalf("%s session log missing: %v", tc.action, err)
		}
		var entry hookLogEntry
		_ = json.Unmarshal(bytes.TrimSpace(raw), &entry)
		if entry.WorkerStarted || entry.Turn != 1 {
			t.Fatalf("%s unexpected entry with forkWorkers off: %+v", tc.action, entry)
		}
	}

	turnsPath, _ := resolveTurnRecordPath("s-off", turnsDir)
	if _, err := os.Stat(turnsPath); err != nil {
		t.Fatalf("expected claude-stop to still record turn: %v", err)
	}
	st, err := loadSessionState(statePath)
	if err != nil || !st.SessionEnded {
		t.Fatalf("expected claude-session-end to still mark sessionEnded, st=%+v err=%v", st, err)
	}

	onJob := gatherJob{Trigger: "stop", SessionID: "s-off", StatePath: statePath, ModelAlias: "opus"}
	if shouldStartGatherWorker(hookConfig{ForkWorkers: false}, onJob) {
		t.Fatal("expected false when forkWorkers is false")
	}
	if !shouldStartGatherWorker(hookConfig{ForkWorkers: true}, onJob) {
		t.Fatal("expected true when forkWorkers is true and model is high tier")
	}
}

func TestWorkersExitImmediatelyWhenSwitchDisabled(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name       string
		cfgRaw     string
		wantReason string
	}{
		{"memory off", `{"memory":false,"forkWorkers":true}`, "memory_disabled"},
		{"forkWorkers off", `{"memory":true,"forkWorkers":false}`, "fork_workers_disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := filepath.Join(dir, tc.name+".json")
			_ = os.WriteFile(cfgPath, []byte(tc.cfgRaw), 0o600)
			var entry hookLogEntry
			var stderr bytes.Buffer
			failGate := func(context.Context, string, string, []claudecli.InjectedMemory) (bool, claudecli.CallMetrics, error) {
				t.Fatal("gate must not run when switch is disabled")
				return false, claudecli.CallMetrics{}, nil
			}
			failGather := func(context.Context, string, string, []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error) {
				t.Fatal("gather must not run when switch is disabled")
				return claudecli.GatherReport{}, claudecli.CallMetrics{}, nil
			}
			job := gatherJob{Trigger: "stop", SessionID: "s1", StatePath: filepath.Join(dir, "state.json"), ModelAlias: "opus", ConfigPath: cfgPath}
			runGatherWorker(context.Background(), job, failGate, failGather, time.Hour, &entry, &stderr)
			if entry.Status != "skipped" || entry.Reason != tc.wantReason {
				t.Fatalf("gather worker entry = %+v, want skipped/%s", entry, tc.wantReason)
			}

			var rwEntry hookLogEntry
			if checkWorkerSwitches(cfgPath, &rwEntry) || rwEntry.Status != "skipped" || rwEntry.Reason != tc.wantReason {
				t.Fatalf("rewrite worker switch check = %+v, want skipped/%s", rwEntry, tc.wantReason)
			}
		})
	}
}
