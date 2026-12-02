package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestResolveMainModelFromTranscriptAndFallback(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "session.jsonl")
	lines := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","isSidechain":false,"message":{"model":"claude-sonnet-4-6"}}`,
		`{"type":"assistant","isSidechain":true,"message":{"model":"claude-haiku-4-5"}}`,
		`{"type":"assistant","isSidechain":false,"message":{"model":"claude-opus-5-5"}}`,
		`not-valid-json`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveMainModel(transcript, "claude-sonnet-4"); got != "claude-opus-5-5" {
		t.Fatalf("resolveMainModel(transcript) = %q, want claude-opus-5-5", got)
	}
	if got := resolveMainModel(filepath.Join(dir, "missing.jsonl"), "claude-opus-4-6"); got != "claude-opus-4-6" {
		t.Fatalf("resolveMainModel(fallback) = %q, want claude-opus-4-6", got)
	}
	if got := resolveMainModel("", ""); got != "" {
		t.Fatalf("resolveMainModel(empty) = %q, want empty", got)
	}
}

func setupAsyncState(t *testing.T, sessionID string, st sessionState) (scratchDir, statePath, resultPath, logPath string) {
	t.Helper()
	dir := t.TempDir()
	scratchDir = filepath.Join(dir, "scratch")
	logPath = filepath.Join(dir, "hook.log")
	var err error
	statePath, err = resolveSessionStatePath(false, scratchDir, sessionID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSessionState(statePath, st); err != nil {
		t.Fatal(err)
	}
	return scratchDir, statePath, asyncRecallPathForState(statePath), logPath
}

func TestPostToolUseDeliversAsyncRecallAndFiltersInjected(t *testing.T) {
	scratchDir, statePath, resultPath, logPath := setupAsyncState(t, "sess-async", sessionState{
		Scopes:       []string{"박광석", "코드 작성"},
		InjectedKeys: []string{"statement:s1"},
		Turn:         turnState{Index: 3, Prompt: "이거 왜 안됨?", InjectedKeys: []string{"statement:s1"}},
	})
	if err := saveAsyncRecallResult(resultPath, asyncRecallResult{
		Turn:  3,
		Query: "mem4j state lock Windows retry",
		Reminders: []Reminder{
			{Key: "r1", Title: "잠금 규칙", Body: "잠금 본문", Scopes: []string{"박광석"}, Score: 0.91},
		},
		Statements: []Statement{
			{Key: "s1", Title: "이미 주입됨", Body: "중복 본문", Entities: []string{"mem4j"}, Score: 0.89},
			{Key: "s2", Title: "Windows 잠금 경합", Body: "새 사실 본문", Entities: []string{"mem4j"}, Score: 0.86},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	in := `{"session_id":"sess-async","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"tool_name":"Bash","tool_input":{"command":"ls -la"}}`
	if err := run([]string{"hook", "claude-post-tool-use", "-log", logPath}, strings.NewReader(in), &stdout, &stderr); err != nil {
		t.Fatalf("claude-post-tool-use failed: %v (stderr=%q)", err, stderr.String())
	}

	var parsed claudeHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid PostToolUse output %q: %v", stdout.String(), err)
	}
	ctx := parsed.HookSpecificOutput.AdditionalContext
	if parsed.HookSpecificOutput.HookEventName != "PostToolUse" ||
		!strings.Contains(ctx, "mem4j state lock Windows retry") ||
		!strings.Contains(ctx, "잠금 본문") || !strings.Contains(ctx, "새 사실 본문") ||
		strings.Contains(ctx, "중복 본문") {
		t.Fatalf("unexpected PostToolUse output: %+v", parsed)
	}
	if _, err := os.Stat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("expected result file deleted after delivery, err=%v", err)
	}
	st, err := loadSessionState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, wantKey := range []string{"statement:s1", "reminder:r1", "statement:s2"} {
		if !slices.Contains(st.InjectedKeys, wantKey) || !slices.Contains(st.Turn.InjectedKeys, wantKey) {
			t.Fatalf("missing key %q in state (session=%v turn=%v)", wantKey, st.InjectedKeys, st.Turn.InjectedKeys)
		}
	}
	if len(st.Turn.InjectedItems) != 2 || st.Turn.InjectedItems[0].Body != "잠금 본문" || st.Turn.InjectedItems[1].Body != "새 사실 본문" {
		t.Fatalf("unexpected Turn.InjectedItems: %+v", st.Turn.InjectedItems)
	}
}

func TestPostToolUseDeletesStaleAsyncRecallAndUserPromptCleansLeftover(t *testing.T) {
	scratchDir, _, resultPath, logPath := setupAsyncState(t, "sess-stale", sessionState{
		Turn: turnState{Index: 5, Prompt: "current prompt"},
	})
	if err := saveAsyncRecallResult(resultPath, asyncRecallResult{
		Turn:       4,
		Query:      "stale query",
		Statements: []Statement{{Key: "s1", Title: "old", Body: "old body", Score: 0.9}},
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	in := `{"session_id":"sess-stale","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"tool_name":"Bash","tool_input":{"command":"ls"}}`
	if err := run([]string{"hook", "claude-post-tool-use", "-log", logPath}, strings.NewReader(in), &stdout, &stderr); err != nil || stdout.Len() != 0 {
		t.Fatalf("stale delivery: err=%v stdout=%q", err, stdout.String())
	}
	if _, err := os.Stat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale result file deleted, err=%v", err)
	}

	if err := saveAsyncRecallResult(resultPath, asyncRecallResult{Turn: 5, Query: "leftover"}); err != nil {
		t.Fatal(err)
	}
	promptIn := `{"session_id":"sess-stale","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"prompt":"응"}`
	if err := run([]string{"hook", "claude-user-prompt", "-log", logPath}, strings.NewReader(promptIn), &stdout, &stderr); err != nil {
		t.Fatalf("claude-user-prompt failed: %v", err)
	}
	if _, err := os.Stat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("expected claude-user-prompt to delete leftover result file, err=%v", err)
	}
}

func TestPostToolUseEmitsAsyncRecallWhenStateLockHeld(t *testing.T) {
	origWait := stateLockMaxWait
	stateLockMaxWait = 40 * time.Millisecond
	t.Cleanup(func() { stateLockMaxWait = origWait })

	scratchDir, statePath, resultPath, logPath := setupAsyncState(t, "sess-lock", sessionState{
		InjectedKeys: []string{"statement:s1"},
		Turn:         turnState{Index: 2, Prompt: "test"},
	})
	if err := os.WriteFile(statePath+".lock", []byte("99999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveAsyncRecallResult(resultPath, asyncRecallResult{
		Turn:  2,
		Query: "lock fallback query",
		Statements: []Statement{
			{Key: "s1", Title: "dup", Body: "dup body", Score: 0.9},
			{Key: "s2", Title: "kept", Body: "kept body", Score: 0.85},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	in := `{"session_id":"sess-lock","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"tool_name":"Bash","tool_input":{"command":"ls"}}`
	if err := run([]string{"hook", "claude-post-tool-use", "-log", logPath}, strings.NewReader(in), &stdout, &stderr); err != nil {
		t.Fatalf("claude-post-tool-use failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "kept body") || strings.Contains(stdout.String(), "dup body") {
		t.Fatalf("expected unlocked fallback emission, got %q", stdout.String())
	}
}

func TestClaudeSessionStartClearsSessionEnded(t *testing.T) {
	dir := t.TempDir()
	scratchDir := filepath.Join(dir, "scratch")
	cfgPath := filepath.Join(dir, "config.json")
	logPath := filepath.Join(dir, "hook.log")
	if err := os.WriteFile(cfgPath, []byte(`{"scopes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath, _ := resolveSessionStatePath(false, scratchDir, "sess-resume", "")
	if err := saveSessionState(statePath, sessionState{SessionEnded: true}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	in := `{"session_id":"sess-resume","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"source":"resume","model":"claude-opus-5-5"}`
	if err := run([]string{"hook", "claude-session-start", "-config", cfgPath, "-log", logPath}, strings.NewReader(in), &stdout, &stderr); err != nil {
		t.Fatalf("claude-session-start failed: %v (stderr=%q)", err, stderr.String())
	}
	st, err := loadSessionState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.SessionEnded {
		t.Fatal("expected claude-session-start to clear SessionEnded")
	}
}
