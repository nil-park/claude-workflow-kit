package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEncodeClaudeProjectPathAndParentFallback(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`C:\Git\claude-workflow-kit`, "C--Git-claude-workflow-kit"},
		{`C:\Git\claude-workflow-kit\`, "C--Git-claude-workflow-kit"},
		{"/home/user/repo", "-home-user-repo"},
		{"/home/user/repo/", "-home-user-repo"},
		{"/home/user/my.repo_1", "-home-user-my-repo-1"},
	}
	for _, tc := range cases {
		if got := encodeClaudeProjectPath(tc.in); got != tc.want {
			t.Errorf("encodeClaudeProjectPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	root := t.TempDir()
	parentDir := filepath.Join(root, "repo")
	childDir := filepath.Join(parentDir, "sub", "deep")
	projectsRoot := filepath.Join(root, "projects")
	projFolder := filepath.Join(projectsRoot, encodeClaudeProjectPath(parentDir))
	if err := os.MkdirAll(projFolder, 0o700); err != nil {
		t.Fatal(err)
	}

	older := filepath.Join(projFolder, "sess-old.jsonl")
	newer := filepath.Join(projFolder, "sess-new.jsonl")
	if err := os.WriteFile(older, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(older, now.Add(-10*time.Minute), now.Add(-10*time.Minute))
	_ = os.Chtimes(newer, now, now)

	got, err := findLatestSessionInDir(projectsRoot, childDir)
	if err != nil {
		t.Fatalf("findLatestSessionInDir failed: %v", err)
	}
	if got.SessionID != "sess-new" || got.TranscriptPath != newer || got.ProjectDir != projFolder {
		t.Fatalf("unexpected resolved session: %+v", got)
	}

	byID, err := findSessionByID(projectsRoot, childDir, "sess-old")
	if err != nil || byID.TranscriptPath != older || byID.ProjectDir != projFolder {
		t.Fatalf("findSessionByID unexpected: got=%+v err=%v", byID, err)
	}
	if _, err := findSessionByID(projectsRoot, childDir, "missing-session"); err == nil || !strings.Contains(err.Error(), "missing-session") {
		t.Fatalf("expected error naming missing-session, got %v", err)
	}
}

func TestViewParsingDedupAndPricing(t *testing.T) {
	b := newViewStateBuilder()

	trLines := []string{
		`{"type":"user","timestamp":"2026-12-03T12:00:00Z","cwd":"C:\\Git\\repo","message":{"content":"hello world"}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:01Z","message":{"content":[{"type":"tool_result","tool_use_id":"1","content":"ok"}]}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:02Z","isCompactSummary":true,"message":{"content":"This session is being continued"}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:03Z","message":{"content":"<command-name>/compact</command-name>"}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:00:05Z","message":{"id":"msg-1","model":"claude-opus-5-5","usage":{"input_tokens":1000,"cache_creation_input_tokens":5000,"cache_creation":{"ephemeral_5m_input_tokens":2000,"ephemeral_1h_input_tokens":3000},"cache_read_input_tokens":10000,"output_tokens":500}}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:00:06Z","message":{"id":"msg-1","model":"claude-opus-5-5","usage":{"input_tokens":1000,"cache_creation_input_tokens":5000,"cache_creation":{"ephemeral_5m_input_tokens":2000,"ephemeral_1h_input_tokens":3000},"cache_read_input_tokens":10000,"output_tokens":500}}}`,
		`{"type":"queue-operation","operation":"remove","timestamp":"2026-12-03T12:01:00Z","content":"queued prompt"}`,
		`{"type":"user","timestamp":"2026-12-03T12:02:00Z","isMeta":true,"message":{"content":"Another Claude session sent a message:\n<cross-session-message from=\"peer\">hi</cross-session-message>"}}`,
	}
	for _, line := range trLines {
		b.ingestTranscriptLine(line)
	}

	if len(b.prompts) != 3 {
		t.Fatalf("prompts = %d, want 3: %+v", len(b.prompts), b.prompts)
	}
	if b.prompts[0].Kind != "user" || b.prompts[1].Kind != "queued" || b.prompts[2].Kind != "peer" {
		t.Fatalf("unexpected prompt kinds: %+v", b.prompts)
	}

	logLines := []string{
		`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["statement:a"],"judgeCandidates":["statement:a"],"judgeKept":["statement:a"],"augment":true,"judgeMs":500,"judgeModel":"haiku","judgeTokens":{"input":10,"cacheCreation1h":1000,"cacheRead":200,"output":20},"judgeCostUsd":0.0025,"durationMs":600}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-augment-worker","turn":1,"status":"ok","augmentMs":1200,"augmentModel":"haiku","augmentTokens":{"input":100,"cacheCreation":2000,"cacheRead":10000,"output":50},"augmentCostUsd":0.002675,"durationMs":1250}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-post-tool-use","turn":1,"status":"ok","matchedKeys":["statement:async1"],"droppedKeys":["event:dup1"],"durationMs":15}`,
		`{"ts":"2026-12-03T12:00:04Z","event":"claude-distill-rerun","turn":1,"status":"set","trigger":"session-end"}`,
		`{"ts":"2026-12-03T12:00:05Z","event":"claude-distill-worker","turn":1,"status":"ok","trigger":"session-end","turnRange":"1..1","changeCount":1,"distillMs":2000,"distillModel":"opus","distillTokens":{"input":100,"cacheCreation5m":1000,"cacheCreation1h":2000,"cacheRead":5000,"output":100},"durationMs":2050}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-1", "")
	if snap.CWD != `C:\Git\repo` || snap.Model != "claude-opus-5-5" {
		t.Fatalf("unexpected meta: cwd=%q model=%q", snap.CWD, snap.Model)
	}

	byCat := make(map[string]viewCategoryRow)
	for _, r := range snap.Summary.Rows {
		byCat[r.Category] = r
	}

	// Main: deduped to 1 message -> (1000*4 + 2000*5 + 3000*8 + 10000*0.2 + 500*20) / 1e6 = 0.050
	mainRow := byCat["main"]
	if mainRow.Tokens.Input != 1000 || mainRow.Tokens.CacheWrite5m != 2000 || mainRow.Tokens.CacheWrite1h != 3000 {
		t.Fatalf("unexpected main tokens: %+v", mainRow.Tokens)
	}
	assertApproxUSD(t, "main", mainRow.CostUSD, 0.050)

	// Judge uses logged judgeCostUsd directly.
	assertApproxUSD(t, "judge", byCat["judge"].CostUSD, 0.0025)

	// Augment uses logged augmentCostUsd directly.
	assertApproxUSD(t, "augment", byCat["augment"].CostUSD, 0.002675)

	// Distill opus: (100*4 + 1000*5 + 2000*8 + 5000*0.20 + 100*20) / 1e6 = 0.0244
	assertApproxUSD(t, "distill", byCat["distill"].CostUSD, 0.0244)

	if snap.Summary.BackgroundMainRatio == nil {
		t.Fatal("expected background/main ratio")
	}
	wantRatio := ((0.0025 + 0.002675 + 0.0244) / 0.050) * 100.0
	if math.Abs(*snap.Summary.BackgroundMainRatio-wantRatio) > 1e-6 {
		t.Fatalf("ratio = %v, want %v", *snap.Summary.BackgroundMainRatio, wantRatio)
	}

	foundRerun := false
	foundPostToolInject := false
	for _, g := range snap.Turns {
		for _, it := range g.Items {
			if it.Event == "claude-distill-rerun" && strings.Contains(it.Message, "set") {
				foundRerun = true
			}
			if it.Badge == "inject" && strings.Contains(it.Message, "PostToolUse") && strings.Contains(it.Message, "statement:async1") {
				foundPostToolInject = true
			}
		}
	}
	if !foundRerun {
		t.Fatal("expected claude-distill-rerun row in timeline")
	}
	if !foundPostToolInject {
		t.Fatal("expected PostToolUse async recall inject row in timeline")
	}
}

func TestUnknownModelLeavesCostEmpty(t *testing.T) {
	if _, ok := estimateCostUSD("unknown-model-x", viewTokens{Input: 1000}, false); ok {
		t.Fatal("expected unknown model to return ok=false")
	}
	b := newViewStateBuilder()
	b.ingestTranscriptLine(`{"type":"assistant","timestamp":"2026-12-03T12:00:05Z","message":{"id":"m1","model":"custom-model","usage":{"input_tokens":500,"output_tokens":100}}}`)
	snap := buildSnapshot(b, "s", "")
	if snap.Summary.Rows[0].Tokens.Input != 500 || snap.Summary.Rows[0].CostUSD != nil {
		t.Fatalf("expected tokens present and cost nil for unknown model, got %+v", snap.Summary.Rows[0])
	}
}

func TestCollapsePostToolUse(t *testing.T) {
	items := []viewItem{
		{Event: "claude-post-tool-use", Message: "PostToolUse hook ok", DurationMs: 100, Count: 1},
		{Event: "claude-post-tool-use", Message: "PostToolUse hook ok", DurationMs: 200, Count: 1},
		{Event: "claude-post-tool-use", Message: "PostToolUse hook ok", DurationMs: 300, Count: 1},
		{Event: "claude-post-tool-use", Message: "PostToolUse hook skipped (no_identifiers)", DurationMs: 2, Count: 1},
		{Event: "claude-stop", Message: "Stop hook ok", DurationMs: 5, Count: 1},
	}
	got := collapsePostToolUse(items)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(got), got)
	}
	if got[0].Count != 3 || got[0].DurationMs != 200 {
		t.Fatalf("collapsed row = %+v, want count=3 mean=200", got[0])
	}
	if got[1].Count != 1 || got[2].Event != "claude-stop" {
		t.Fatalf("unexpected trailing rows: %+v", got[1:])
	}
}

func hookSuccessTranscriptLine(t *testing.T, uuid, ts, hookEvent, command, stdout string) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"type":      "attachment",
		"uuid":      uuid,
		"timestamp": ts,
		"attachment": map[string]any{
			"type":       "hook_success",
			"hookEvent":  hookEvent,
			"command":    command,
			"content":    "",
			"stdout":     stdout,
			"stderr":     "",
			"exitCode":   0,
			"durationMs": 12,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func hookAdditionalContextStdout(t *testing.T, hookEvent, body string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     hookEvent,
			"additionalContext": body,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestViewInjectAttachmentParsingAndLinking(t *testing.T) {
	b := newViewStateBuilder()

	trLines := []string{
		hookSuccessTranscriptLine(t, "att-start", "2026-12-03T12:00:00.000Z", "SessionStart",
			"/usr/local/bin/mem4j hook claude-session-start",
			hookAdditionalContextStdout(t, "SessionStart", "session line 1\nsession line 2")),
		// Non-mem4j echo SessionStart hook -> ignored.
		hookSuccessTranscriptLine(t, "att-echo", "2026-12-03T12:00:00.050Z", "SessionStart",
			"echo 'Context was just compacted.'",
			"Context was just compacted."),
		// Non-UserPromptSubmit hook_additional_context -> ignored.
		`{"type":"attachment","uuid":"att-legacy","timestamp":"2026-12-03T12:00:00.100Z","attachment":{"type":"hook_additional_context","hookEvent":"SessionStart","content":["ignored"]}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:01.000Z","cwd":"C:\\Git\\repo","message":{"content":"first prompt"}}`,
		// UserPromptSubmit reads from hook_additional_context.
		`{"type":"attachment","uuid":"att-up-1","timestamp":"2026-12-03T12:00:01.200Z","attachment":{"type":"hook_additional_context","hookEvent":"UserPromptSubmit","content":["recalled 한글"]}}`,
		// mem4j hook with empty additionalContext -> ignored.
		hookSuccessTranscriptLine(t, "att-empty", "2026-12-03T12:00:02.000Z", "PostToolUse",
			"mem4j hook claude-post-tool-use",
			hookAdditionalContextStdout(t, "PostToolUse", "")),
		hookSuccessTranscriptLine(t, "att-pt-far", "2026-12-03T12:00:05.000Z", "PostToolUse",
			"C:/Users/kwang/.local/bin/mem4j.exe hook claude-post-tool-use",
			hookAdditionalContextStdout(t, "PostToolUse", "earlier post-tool")),
		hookSuccessTranscriptLine(t, "att-pt-near", "2026-12-03T12:00:10.000Z", "PostToolUse",
			`"C:\Program Files\mem4j\mem4j.exe" hook claude-post-tool-use`,
			hookAdditionalContextStdout(t, "PostToolUse", "nearer post-tool")),
		// Non-mem4j Stop hook (e.g. anti-claudeism) -> ignored.
		hookSuccessTranscriptLine(t, "att-stop", "2026-12-03T12:00:20.000Z", "Stop",
			"한국어 문체 검수 중",
			hookAdditionalContextStdout(t, "Stop", "stop hook body")),
		// Turn 2: UserPromptSubmit hook_additional_context with no mem4j log entry -> not shown.
		`{"type":"user","timestamp":"2026-12-03T12:01:00.000Z","message":{"content":"second prompt"}}`,
		`{"type":"attachment","uuid":"att-up-nolog","timestamp":"2026-12-03T12:01:00.200Z","attachment":{"type":"hook_additional_context","hookEvent":"UserPromptSubmit","content":["other hook prompt context"]}}`,
		// Turn 3: UserPromptSubmit hook_additional_context with only skipped mem4j log entry -> not shown.
		`{"type":"user","timestamp":"2026-12-03T12:02:00.000Z","message":{"content":"third prompt"}}`,
		`{"type":"attachment","uuid":"att-up-skipped","timestamp":"2026-12-03T12:02:00.200Z","attachment":{"type":"hook_additional_context","hookEvent":"UserPromptSubmit","content":["skipped turn context"]}}`,
	}
	for _, line := range trLines {
		b.ingestTranscriptLine(line)
	}

	if len(b.attachments) != 6 {
		t.Fatalf("attachments = %d, want 6: %+v", len(b.attachments), b.attachments)
	}
	startBody, ok := b.injectBody("att-start")
	if b.attachments[0].Turn != 0 || !ok || startBody != "session line 1\nsession line 2" {
		t.Fatalf("unexpected SessionStart attachment: att=%+v ok=%v body=%q", b.attachments[0], ok, startBody)
	}
	if b.attachments[1].Turn != 1 || b.attachments[1].BodyLen != 11 {
		t.Fatalf("unexpected UserPromptSubmit attachment: %+v", b.attachments[1])
	}
	for _, ignoredID := range []string{"att-echo", "att-legacy", "att-empty", "att-stop"} {
		if _, found := b.injectBody(ignoredID); found {
			t.Fatalf("ignored attachment %q should not be stored", ignoredID)
		}
	}

	logLines := []string{
		`{"ts":"2026-12-03T12:00:01.050Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["statement:a"],"judgeKept":["statement:a"],"durationMs":50}`,
		`{"ts":"2026-12-03T12:00:09.900Z","event":"claude-post-tool-use","turn":1,"status":"ok","matchedKeys":["statement:b"],"durationMs":10}`,
		`{"ts":"2026-12-03T12:02:00.100Z","event":"claude-user-prompt","turn":3,"status":"skipped","reason":"short","durationMs":1}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-1", "")
	rawSnap, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	for _, body := range []string{"session line 1", "recalled 한글", "nearer post-tool", "stop hook body"} {
		if strings.Contains(string(rawSnap), body) {
			t.Fatalf("snapshot JSON must not include inject body %q", body)
		}
	}

	byTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		byTurn[g.Turn] = g.Items
	}

	var foundStart, foundLinkedUP, foundLinkedPT, foundUnlinkedPT bool
	for _, it := range byTurn[0] {
		if it.Badge == "inject" && it.InjectID == "att-start" && it.Message == "SessionStart injected" && it.InjectLen == len("session line 1\nsession line 2") {
			foundStart = true
		}
		if it.InjectID == "att-echo" {
			t.Fatalf("non-mem4j SessionStart hook should not produce an inject row: %+v", it)
		}
	}
	for _, it := range byTurn[1] {
		switch it.InjectID {
		case "att-up-1":
			if it.Message == "UserPromptSubmit injected [statement:a]" && it.InjectLen == 11 {
				foundLinkedUP = true
			}
		case "att-pt-near":
			if it.Message == "PostToolUse injected [statement:b]" && it.InjectLen == len("nearer post-tool") {
				foundLinkedPT = true
			}
		case "att-pt-far":
			if it.Message == "PostToolUse injected" && it.InjectLen == len("earlier post-tool") {
				foundUnlinkedPT = true
			}
		case "att-stop", "att-empty":
			t.Fatalf("ignored hook %q should not produce an inject row: %+v", it.InjectID, it)
		}
	}
	for _, turn := range []int{2, 3} {
		for _, it := range byTurn[turn] {
			if it.Badge == "inject" {
				t.Fatalf("turn %d should have no inject row, got %+v", turn, it)
			}
		}
	}
	if !foundStart || !foundLinkedUP || !foundLinkedPT || !foundUnlinkedPT {
		t.Fatalf("missing expected inject rows: start=%v up=%v ptNear=%v ptFar=%v; turns=%+v",
			foundStart, foundLinkedUP, foundLinkedPT, foundUnlinkedPT, snap.Turns)
	}
}

func TestViewInjectKeyFiltering(t *testing.T) {
	b := newViewStateBuilder()

	// Turn 1: UserPromptSubmit with all matches dropped and empty judgeKept -> no inject row.
	// Turn 2: UserPromptSubmit with mixed matches -> only non-dropped reminders + judgeKept.
	// Turn 3: PostToolUse with all matches dropped -> no inject row.
	// Turn 4: PostToolUse with mixed matches -> only non-dropped matches.
	logLines := []string{
		`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["reminder:dup","statement:s1"],"droppedKeys":["reminder:dup","statement:s1"],"judgeCandidates":["statement:s1"],"durationMs":10}`,
		`{"ts":"2026-12-03T12:00:02Z","event":"claude-user-prompt","turn":2,"status":"ok","matchedKeys":["reminder:new","reminder:old","statement:s1","event:e1"],"droppedKeys":["reminder:old"],"judgeCandidates":["statement:s1","event:e1"],"judgeKept":["event:e1"],"durationMs":10}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-post-tool-use","turn":3,"status":"ok","matchedKeys":["statement:dup"],"droppedKeys":["statement:dup"],"durationMs":5}`,
		`{"ts":"2026-12-03T12:00:04Z","event":"claude-post-tool-use","turn":4,"status":"ok","matchedKeys":["statement:kept","event:dup"],"droppedKeys":["event:dup"],"durationMs":5}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-filter", "")
	injectByTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		for _, it := range g.Items {
			if it.Badge == "inject" {
				injectByTurn[g.Turn] = append(injectByTurn[g.Turn], it)
			}
		}
	}

	if len(injectByTurn[1]) != 0 {
		t.Fatalf("turn 1 should have no inject row, got %+v", injectByTurn[1])
	}
	if len(injectByTurn[2]) != 1 || injectByTurn[2][0].Message != "UserPromptSubmit injected [reminder:new, event:e1]" {
		t.Fatalf("turn 2 inject row = %+v, want UserPromptSubmit injected [reminder:new, event:e1]", injectByTurn[2])
	}
	if len(injectByTurn[3]) != 0 {
		t.Fatalf("turn 3 should have no inject row, got %+v", injectByTurn[3])
	}
	if len(injectByTurn[4]) != 1 || injectByTurn[4][0].Message != "PostToolUse injected [statement:kept]" {
		t.Fatalf("turn 4 inject row = %+v, want PostToolUse injected [statement:kept]", injectByTurn[4])
	}
}

func TestViewJudgeAndHookDroppedKeyMessages(t *testing.T) {
	b := newViewStateBuilder()
	logLines := []string{
		// Turn 1: judge ran with both judgeDropped and droppedKeys.
		`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["statement:a","event:b","reminder:c"],"droppedKeys":["reminder:c"],"judgeCandidates":["statement:a","event:b","statement:kept"],"judgeKept":["statement:kept"],"judgeDropped":["statement:a","event:b"],"judgeModel":"haiku","judgeMs":1200,"durationMs":1300}`,
		// Turn 2: judge ran with neither judgeDropped nor droppedKeys.
		`{"ts":"2026-12-03T12:00:02Z","event":"claude-user-prompt","turn":2,"status":"ok","judgeCandidates":["statement:k"],"judgeKept":["statement:k"],"judgeModel":"haiku","judgeMs":500,"durationMs":550}`,
		// Turn 3: judge did not run, but droppedKeys is non-empty -> duplicate list on UserPromptSubmit hook row.
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-user-prompt","turn":3,"status":"ok","matchedKeys":["reminder:dup"],"droppedKeys":["reminder:dup"],"durationMs":20}`,
		// Turn 4: PostToolUse with duplicates + two inactive PostToolUse ok rows (the inactive ones are hidden).
		`{"ts":"2026-12-03T12:00:04Z","event":"claude-post-tool-use","turn":4,"status":"ok","matchedKeys":["statement:x","event:dup"],"droppedKeys":["event:dup"],"durationMs":15}`,
		`{"ts":"2026-12-03T12:00:05Z","event":"claude-post-tool-use","turn":4,"status":"ok","durationMs":10}`,
		`{"ts":"2026-12-03T12:00:06Z","event":"claude-post-tool-use","turn":4,"status":"ok","durationMs":20}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-drop", "")
	byTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		byTurn[g.Turn] = g.Items
	}

	findEvent := func(turn int, event string) []viewItem {
		var out []viewItem
		for _, it := range byTurn[turn] {
			if it.Event == event {
				out = append(out, it)
			}
		}
		return out
	}

	t1Judge := findEvent(1, "judge")
	wantT1Judge := "judge kept 1/3 haiku (1.2s); judge dropped [statement:a, event:b]; duplicate [reminder:c]"
	if len(t1Judge) != 1 || t1Judge[0].Message != wantT1Judge {
		t.Fatalf("turn 1 judge = %+v, want %q", t1Judge, wantT1Judge)
	}
	t1Hook := findEvent(1, "claude-user-prompt")
	if len(t1Hook) != 1 || strings.Contains(t1Hook[0].Message, "duplicate") {
		t.Fatalf("turn 1 hook should not repeat duplicate list when judge ran: %+v", t1Hook)
	}

	t2Judge := findEvent(2, "judge")
	wantT2Judge := "judge kept 1/1 haiku (500ms)"
	if len(t2Judge) != 1 || t2Judge[0].Message != wantT2Judge {
		t.Fatalf("turn 2 judge = %+v, want %q", t2Judge, wantT2Judge)
	}

	t3Hook := findEvent(3, "claude-user-prompt")
	wantT3Hook := "UserPromptSubmit hook ok (20ms); duplicate [reminder:dup]"
	if len(t3Hook) != 1 || t3Hook[0].Message != wantT3Hook {
		t.Fatalf("turn 3 hook = %+v, want %q", t3Hook, wantT3Hook)
	}

	t4Post := findEvent(4, "claude-post-tool-use")
	if len(t4Post) != 1 || t4Post[0].Message != "PostToolUse hook ok; duplicate [event:dup]" || t4Post[0].Count != 1 {
		t.Fatalf("turn 4 post-tool-use unexpected: %+v", t4Post)
	}
}

func TestViewMergeMainItems(t *testing.T) {
	b := newViewStateBuilder()

	trLines := []string{
		`{"type":"user","timestamp":"2026-12-03T12:00:00Z","cwd":"C:\\Git\\repo","message":{"content":"turn 1"}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:00:05Z","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":1000,"cache_creation":{"ephemeral_5m_input_tokens":2000,"ephemeral_1h_input_tokens":0},"cache_read_input_tokens":5000,"output_tokens":200}}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:00:10Z","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":500,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":1000},"cache_read_input_tokens":5000,"output_tokens":300}}}`,
		`{"type":"user","timestamp":"2026-12-03T12:01:00Z","message":{"content":"turn 2"}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:01:05Z","message":{"id":"m3","model":"claude-opus-5-5","usage":{"input_tokens":1000,"output_tokens":100}}}`,
		`{"type":"assistant","timestamp":"2026-12-03T12:01:08Z","message":{"id":"m4","model":"custom-unknown","usage":{"input_tokens":200,"output_tokens":50}}}`,
		`{"type":"user","timestamp":"2026-12-03T12:02:00Z","message":{"content":"turn 3"}}`,
	}
	for _, line := range trLines {
		b.ingestTranscriptLine(line)
	}
	// Add a hook row after the last main item in turn 1, and one in turn 3 (no main items).
	b.ingestHookLogLine(`{"ts":"2026-12-03T12:00:20Z","event":"claude-distill-worker","turn":1,"status":"ok","trigger":"pre-compact","durationMs":100}`)
	b.ingestHookLogLine(`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","durationMs":10}`)
	b.ingestHookLogLine(`{"ts":"2026-12-03T12:02:01Z","event":"claude-user-prompt","turn":3,"status":"ok","durationMs":10}`)

	snap := buildSnapshot(b, "sess-merge", "")
	byTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		byTurn[g.Turn] = g.Items
	}

	// Turn 1: two main items merged into one first item; later gather-worker follows it.
	t1 := byTurn[1]
	if len(t1) != 3 {
		t.Fatalf("turn 1 items = %d, want 3: %+v", len(t1), t1)
	}
	m := t1[0]
	wantTok := viewTokens{Input: 1500, CacheWrite5m: 2000, CacheWrite1h: 1000, CacheRead: 10000, Output: 500}
	if m.Category != "main" || m.Badge != "main" || m.Mode != "sync" || m.Event != "assistant" {
		t.Fatalf("merged main metadata unexpected: %+v", m)
	}
	if m.Timestamp != "2026-12-03T12:00:10Z" {
		t.Fatalf("merged main timestamp = %q, want 2026-12-03T12:00:10Z", m.Timestamp)
	}
	if m.Tokens == nil || *m.Tokens != wantTok {
		t.Fatalf("merged main tokens = %+v, want %+v", m.Tokens, wantTok)
	}
	if m.Message != formatTokenSummary(wantTok) {
		t.Fatalf("merged main message = %q, want %q", m.Message, formatTokenSummary(wantTok))
	}
	// m1: (1000*4 + 2000*5 + 5000*0.2 + 200*20) / 1e6 = 0.019
	// m2: (500*4 + 1000*8 + 5000*0.2 + 300*20) / 1e6 = 0.017
	assertApproxUSD(t, "turn 1 merged main", m.CostUSD, 0.036)
	if t1[1].Event != "claude-distill-worker" || t1[2].Event != "claude-user-prompt" {
		t.Fatalf("turn 1 non-main order unexpected: %+v", t1[1:])
	}

	// Turn 2: unknown model on second main item clears merged cost.
	t2 := byTurn[2]
	if len(t2) != 1 || t2[0].Category != "main" {
		t.Fatalf("turn 2 items unexpected: %+v", t2)
	}
	if t2[0].Tokens == nil || t2[0].Tokens.Input != 1200 || t2[0].Tokens.Output != 150 {
		t.Fatalf("turn 2 merged tokens = %+v, want input=1200 output=150", t2[0].Tokens)
	}
	if t2[0].CostUSD != nil {
		t.Fatalf("turn 2 merged cost = %v, want nil", *t2[0].CostUSD)
	}

	// Turn 3: no main items -> unchanged.
	t3 := byTurn[3]
	if len(t3) != 1 || t3[0].Event != "claude-user-prompt" {
		t.Fatalf("turn 3 items unexpected: %+v", t3)
	}

	// Summary still aggregates all unmerged main items (turn 1 + turn 2).
	mainSummary := snap.Summary.Rows[0]
	if mainSummary.Category != "main" || mainSummary.Tokens.Input != 2700 || mainSummary.Tokens.Output != 650 || mainSummary.CostUSD != nil {
		t.Fatalf("summary main row unexpected: %+v", mainSummary)
	}
}

func TestViewHideInactiveHookRows(t *testing.T) {
	b := newViewStateBuilder()

	logLines := []string{
		// Turn 1: inactive PostToolUse (ok without keys, skipped no_identifiers) and Stop (ok, skipped) -> all hidden.
		`{"ts":"2026-12-03T12:00:01Z","event":"claude-post-tool-use","turn":1,"status":"ok","durationMs":5}`,
		`{"ts":"2026-12-03T12:00:02Z","event":"claude-post-tool-use","turn":1,"status":"skipped","reason":"no_identifiers","durationMs":1}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-stop","turn":1,"status":"ok","durationMs":4}`,
		`{"ts":"2026-12-03T12:00:04Z","event":"claude-stop","turn":1,"status":"skipped","reason":"memory_disabled","durationMs":1}`,
		// Turn 2: PostToolUse ok with toolName and duplicate keys only -> hook row kept with tool name, no inject row.
		`{"ts":"2026-12-03T12:01:01Z","event":"claude-post-tool-use","turn":2,"status":"ok","toolName":"Write","matchedKeys":["statement:dup"],"droppedKeys":["statement:dup"],"durationMs":8}`,
		// Turn 3: PostToolUse ok without toolName and with injected keys -> old hook message kept + inject row.
		`{"ts":"2026-12-03T12:02:01Z","event":"claude-post-tool-use","turn":3,"status":"ok","matchedKeys":["statement:new"],"durationMs":9}`,
		// Turn 4: PostToolUse (with toolName) and Stop with status error -> both rows kept.
		`{"ts":"2026-12-03T12:03:01Z","event":"claude-post-tool-use","turn":4,"status":"error","reason":"decode","toolName":"Bash","durationMs":2}`,
		`{"ts":"2026-12-03T12:03:02Z","event":"claude-stop","turn":4,"status":"error","reason":"write_failed","durationMs":3}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-hide", "")
	byTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		byTurn[g.Turn] = g.Items
	}

	if len(byTurn[1]) != 0 {
		t.Fatalf("turn 1 should have no rows, got %+v", byTurn[1])
	}
	if len(byTurn[2]) != 1 || byTurn[2][0].Event != "claude-post-tool-use" || byTurn[2][0].Message != "PostToolUse Write hook ok; duplicate [statement:dup]" {
		t.Fatalf("turn 2 unexpected: %+v", byTurn[2])
	}
	if len(byTurn[3]) != 2 {
		t.Fatalf("turn 3 len = %d, want 2 (hook + inject): %+v", len(byTurn[3]), byTurn[3])
	}
	var t3Hook, t3Inject bool
	for _, it := range byTurn[3] {
		if it.Event == "claude-post-tool-use" && it.Message == "PostToolUse hook ok" {
			t3Hook = true
		}
		if it.Badge == "inject" && it.Message == "PostToolUse injected [statement:new]" {
			t3Inject = true
		}
	}
	if !t3Hook || !t3Inject {
		t.Fatalf("turn 3 missing expected rows: %+v", byTurn[3])
	}
	if len(byTurn[4]) != 2 {
		t.Fatalf("turn 4 len = %d, want 2 (error rows): %+v", len(byTurn[4]), byTurn[4])
	}
	var t4Post, t4Stop bool
	for _, it := range byTurn[4] {
		if it.Event == "claude-post-tool-use" && it.Message == "PostToolUse Bash hook error (decode)" {
			t4Post = true
		}
		if it.Event == "claude-stop" && strings.Contains(it.Message, "error") {
			t4Stop = true
		}
	}
	if !t4Post || !t4Stop {
		t.Fatalf("turn 4 missing error rows: %+v", byTurn[4])
	}
}

func TestViewSkipsInterruptedPromptLines(t *testing.T) {
	b := newViewStateBuilder()

	trLines := []string{
		`{"type":"user","timestamp":"2026-12-03T12:00:00Z","cwd":"C:\\Git\\repo","message":{"content":"first prompt"}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:10Z","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:20Z","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`,
		`{"type":"user","timestamp":"2026-12-03T12:01:00Z","message":{"content":"second prompt"}}`,
	}
	for _, line := range trLines {
		b.ingestTranscriptLine(line)
	}
	b.ingestHookLogLine(`{"ts":"2026-12-03T12:01:01Z","event":"claude-user-prompt","turn":2,"status":"ok","durationMs":15}`)

	if len(b.prompts) != 2 {
		t.Fatalf("prompts = %d, want 2: %+v", len(b.prompts), b.prompts)
	}
	if b.prompts[1].Turn != 2 || b.prompts[1].Text != "second prompt" {
		t.Fatalf("second prompt = %+v, want turn=2 text=second prompt", b.prompts[1])
	}

	snap := buildSnapshot(b, "sess-interrupt", "")
	var turn2 *viewTurnGroup
	for i := range snap.Turns {
		if snap.Turns[i].Turn == 2 {
			turn2 = &snap.Turns[i]
			break
		}
	}
	if turn2 == nil || turn2.Text != "second prompt" {
		t.Fatalf("turn 2 group unexpected: %+v", turn2)
	}
	if len(turn2.Items) != 1 || turn2.Items[0].Event != "claude-user-prompt" {
		t.Fatalf("turn 2 items = %+v, want claude-user-prompt row", turn2.Items)
	}
}

func TestViewInjectRowModes(t *testing.T) {
	b := newViewStateBuilder()

	// Turn 1: UserPromptSubmit log-based inject (sync) + PostToolUse log-based inject (async).
	b.ingestTranscriptLine(`{"type":"user","timestamp":"2026-12-04T00:00:00Z","cwd":"C:\\Git\\repo","message":{"content":"turn 1"}}`)
	b.ingestHookLogLine(`{"ts":"2026-12-04T00:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["reminder:r1"],"durationMs":10}`)
	b.ingestHookLogLine(`{"ts":"2026-12-04T00:00:02Z","event":"claude-post-tool-use","turn":1,"status":"ok","toolName":"Read","matchedKeys":["statement:s1"],"durationMs":5}`)

	// Turn 2: unlinked PostToolUse hook_success attachment -> async inject row.
	b.ingestTranscriptLine(`{"type":"user","timestamp":"2026-12-04T00:01:00Z","message":{"content":"turn 2"}}`)
	b.ingestTranscriptLine(`{"type":"attachment","uuid":"att-post-unlinked","timestamp":"2026-12-04T00:01:01Z","attachment":{"type":"hook_success","hookEvent":"PostToolUse","command":"mem4j hook claude-post-tool-use","stdout":"{\"hookSpecificOutput\":{\"additionalContext\":\"async body\"}}"}}`)

	snap := buildSnapshot(b, "sess-inject-mode", "")
	byTurn := make(map[int][]viewItem)
	for _, g := range snap.Turns {
		byTurn[g.Turn] = g.Items
	}

	var gotUserPrompt, gotPostLog bool
	for _, it := range byTurn[1] {
		if it.Badge != "inject" {
			continue
		}
		switch it.HookEvent {
		case "UserPromptSubmit":
			gotUserPrompt = true
			if it.Mode != "sync" {
				t.Fatalf("UserPromptSubmit inject mode = %q, want sync", it.Mode)
			}
		case "PostToolUse":
			gotPostLog = true
			if it.Mode != "async" {
				t.Fatalf("PostToolUse log inject mode = %q, want async", it.Mode)
			}
		}
	}
	if !gotUserPrompt || !gotPostLog {
		t.Fatalf("turn 1 missing expected inject rows (userPrompt=%v, postLog=%v): %+v", gotUserPrompt, gotPostLog, byTurn[1])
	}

	var gotPostUnlinked bool
	for _, it := range byTurn[2] {
		if it.Badge == "inject" && it.HookEvent == "PostToolUse" {
			gotPostUnlinked = true
			if it.Mode != "async" {
				t.Fatalf("PostToolUse unlinked attachment inject mode = %q, want async", it.Mode)
			}
		}
	}
	if !gotPostUnlinked {
		t.Fatalf("turn 2 missing unlinked PostToolUse inject row: %+v", byTurn[2])
	}
}

func TestViewDistillDisplayNames(t *testing.T) {
	b := newViewStateBuilder()

	logLines := []string{
		`{"ts":"2026-12-04T00:00:01Z","event":"claude-pre-compact","turn":1,"status":"ok","workerStarted":true,"durationMs":10}`,
		`{"ts":"2026-12-04T00:00:02Z","event":"claude-session-end","turn":1,"status":"ok","workerStarted":true,"durationMs":10}`,
		`{"ts":"2026-12-04T00:00:03Z","event":"claude-distill-rerun","turn":1,"status":"set","trigger":"session-end"}`,
		`{"ts":"2026-12-04T00:00:04Z","event":"claude-distill-worker","turn":1,"status":"ok","trigger":"pre-compact","distillModel":"opus","durationMs":120}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-distill", "")

	var distillRow *viewCategoryRow
	for i := range snap.Summary.Rows {
		if snap.Summary.Rows[i].Category == "distill" {
			distillRow = &snap.Summary.Rows[i]
			break
		}
	}
	if distillRow == nil || distillRow.Label != "Distill" {
		t.Fatalf("distill summary row = %+v, want label Distill", distillRow)
	}

	var gotPreCompact, gotSessionEnd, gotRerun, gotWorker bool
	for _, g := range snap.Turns {
		for _, it := range g.Items {
			switch it.Event {
			case "claude-pre-compact":
				gotPreCompact = true
				if !strings.Contains(it.Message, "started distill worker") {
					t.Fatalf("pre-compact message = %q, want started distill worker", it.Message)
				}
			case "claude-session-end":
				gotSessionEnd = true
				if !strings.Contains(it.Message, "started distill worker") {
					t.Fatalf("session-end message = %q, want started distill worker", it.Message)
				}
			case "claude-distill-rerun":
				gotRerun = true
				if !strings.HasPrefix(it.Message, "distill rerun mark ") {
					t.Fatalf("distill-rerun message = %q, want prefix distill rerun mark", it.Message)
				}
			case "claude-distill-worker":
				gotWorker = true
				if it.Category != "distill" {
					t.Fatalf("distill-worker category = %q, want distill", it.Category)
				}
				if !strings.HasPrefix(it.Message, "distill worker ") {
					t.Fatalf("distill-worker message = %q, want prefix distill worker", it.Message)
				}
			}
		}
	}
	if !gotPreCompact || !gotSessionEnd || !gotRerun || !gotWorker {
		t.Fatalf("missing expected rows (preCompact=%v, sessionEnd=%v, rerun=%v, worker=%v)", gotPreCompact, gotSessionEnd, gotRerun, gotWorker)
	}
}

func TestViewAugmentLegacyAndNewLogs(t *testing.T) {
	b := newViewStateBuilder()

	logLines := []string{
		`{"ts":"2026-12-04T00:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","judgeCandidates":["statement:a"],"judgeKept":["statement:a"],"rewrite":true,"judgeModel":"haiku","judgeMs":300,"durationMs":350}`,
		`{"ts":"2026-12-04T00:00:02Z","event":"claude-rewrite-worker","turn":1,"status":"ok","rewrittenQuery":"legacy query","rewriteMs":1000,"rewriteModel":"haiku","rewriteTokens":{"input":100,"cacheCreation1h":1000,"cacheRead":2000,"output":50},"durationMs":1050}`,
		`{"ts":"2026-12-04T00:01:01Z","event":"claude-user-prompt","turn":2,"status":"ok","judgeCandidates":["statement:b"],"judgeKept":["statement:b"],"augment":true,"judgeModel":"haiku","judgeMs":250,"durationMs":300}`,
		`{"ts":"2026-12-04T00:01:02Z","event":"claude-augment-worker","turn":2,"status":"ok","augmentedQuery":"new query","augmentMs":800,"augmentModel":"haiku","augmentTokens":{"input":200,"cacheCreation1h":500,"cacheRead":1000,"output":40},"augmentCostUsd":0.0012,"durationMs":850}`,
	}
	for _, line := range logLines {
		b.ingestHookLogLine(line)
	}

	snap := buildSnapshot(b, "sess-augment-compat", "")

	var augRow *viewCategoryRow
	for i := range snap.Summary.Rows {
		if snap.Summary.Rows[i].Category == "augment" {
			augRow = &snap.Summary.Rows[i]
			break
		}
	}
	if augRow == nil || augRow.Label != "Augment" {
		t.Fatalf("augment summary row = %+v, want label Augment", augRow)
	}
	if augRow.Tokens.Input != 300 || augRow.Tokens.CacheWrite1h != 1500 || augRow.Tokens.CacheRead != 3000 || augRow.Tokens.Output != 90 {
		t.Fatalf("augment summary tokens = %+v, want combined legacy+new", augRow.Tokens)
	}
	// Legacy rewrite: (100*0.50 + 1000*1.00 + 2000*0.05 + 50*2.50) / 1e6 = 0.001275
	// New augment: logged augmentCostUsd = 0.0012
	assertApproxUSD(t, "augment summary", augRow.CostUSD, 0.002475)

	var gotLegacyWorker, gotNewWorker, gotLegacyJudge, gotNewJudge bool
	for _, g := range snap.Turns {
		for _, it := range g.Items {
			switch it.Event {
			case "claude-rewrite-worker":
				gotLegacyWorker = true
				if it.Category != "augment" || it.Badge != "fork" {
					t.Fatalf("legacy worker row = %+v, want category=augment badge=fork", it)
				}
				assertApproxUSD(t, "legacy worker", it.CostUSD, 0.001275)
				if !strings.HasPrefix(it.Message, "augment worker ") || !strings.Contains(it.Message, "legacy query") {
					t.Fatalf("legacy worker message = %q", it.Message)
				}
			case "claude-augment-worker":
				gotNewWorker = true
				if it.Category != "augment" || it.Badge != "augment" {
					t.Fatalf("new worker row = %+v, want category=augment badge=augment", it)
				}
				assertApproxUSD(t, "new worker", it.CostUSD, 0.0012)
				if !strings.HasPrefix(it.Message, "augment worker ") || !strings.Contains(it.Message, "new query") {
					t.Fatalf("new worker message = %q", it.Message)
				}
			case "judge":
				if g.Turn == 1 && strings.Contains(it.Message, "augment=true") {
					gotLegacyJudge = true
				}
				if g.Turn == 2 && strings.Contains(it.Message, "augment=true") {
					gotNewJudge = true
				}
			}
		}
	}
	if !gotLegacyWorker || !gotNewWorker || !gotLegacyJudge || !gotNewJudge {
		t.Fatalf("missing expected rows (legacyWorker=%v, newWorker=%v, legacyJudge=%v, newJudge=%v)",
			gotLegacyWorker, gotNewWorker, gotLegacyJudge, gotNewJudge)
	}
}

func TestLineTailerOffsetsAndPartialLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, []byte("{\"a\":1}\n{\"a\":2"), 0o600); err != nil {
		t.Fatal(err)
	}
	tailer := newLineTailer(path)
	lines, reset, err := tailer.readAppendedLines()
	if err != nil || reset || len(lines) != 1 || lines[0] != `{"a":1}` {
		t.Fatalf("first read: lines=%v reset=%v err=%v", lines, reset, err)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("}\n{\"a\":3}\n")
	_ = f.Close()

	lines, reset, err = tailer.readAppendedLines()
	if err != nil || reset || len(lines) != 2 || lines[0] != `{"a":2}` || lines[1] != `{"a":3}` {
		t.Fatalf("second read: lines=%v reset=%v err=%v", lines, reset, err)
	}

	// No new bytes -> no lines.
	lines, reset, err = tailer.readAppendedLines()
	if err != nil || reset || len(lines) != 0 {
		t.Fatalf("idle read: lines=%v reset=%v err=%v", lines, reset, err)
	}

	// File truncated -> reset=true.
	if err := os.WriteFile(path, []byte("{\"b\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, reset, err = tailer.readAppendedLines()
	if err != nil || !reset || len(lines) != 1 || lines[0] != `{"b":1}` {
		t.Fatalf("truncated read: lines=%v reset=%v err=%v", lines, reset, err)
	}
}

func TestViewServerEndpointsAndSSE(t *testing.T) {
	dir := t.TempDir()
	trPath := filepath.Join(dir, "sess-1.jsonl")
	logPath := filepath.Join(dir, "sess-1-log.jsonl")
	_ = os.WriteFile(trPath, []byte(
		`{"type":"user","timestamp":"2026-12-03T12:00:00Z","cwd":"/repo","message":{"content":"hi"}}`+"\n"+
			`{"type":"attachment","uuid":"inj-1","timestamp":"2026-12-03T12:00:01Z","attachment":{"type":"hook_additional_context","hookEvent":"UserPromptSubmit","content":["first line","second line"]}}`+"\n",
	), 0o600)
	_ = os.WriteFile(logPath, []byte(`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","durationMs":10}`+"\n"), 0o600)

	vs := newViewServer(resolvedViewSession{
		SessionID:      "sess-1",
		TranscriptPath: trPath,
		ProjectDir:     dir,
		HookLogPath:    logPath,
	})
	vs.pollOnce()

	h := vs.handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mem4j view") {
		t.Fatalf("GET / failed: code=%d", rec.Code)
	}

	recState := httptest.NewRecorder()
	h.ServeHTTP(recState, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var snap viewSnapshot
	if err := json.Unmarshal(recState.Body.Bytes(), &snap); err != nil || snap.SessionID != "sess-1" || len(snap.Turns) != 1 {
		t.Fatalf("GET /api/state unexpected: err=%v snap=%+v", err, snap)
	}

	recInject := httptest.NewRecorder()
	h.ServeHTTP(recInject, httptest.NewRequest(http.MethodGet, "/api/inject/inj-1", nil))
	if recInject.Code != http.StatusOK {
		t.Fatalf("GET /api/inject/inj-1 code = %d, want 200", recInject.Code)
	}
	if ct := recInject.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("GET /api/inject/inj-1 content-type = %q, want text/plain", ct)
	}
	if cc := recInject.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET /api/inject/inj-1 cache-control = %q, want no-store", cc)
	}
	if recInject.Body.String() != "first line\nsecond line" {
		t.Fatalf("GET /api/inject/inj-1 body = %q, want %q", recInject.Body.String(), "first line\nsecond line")
	}

	recMissing := httptest.NewRecorder()
	h.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/inject/does-not-exist", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("GET /api/inject/does-not-exist code = %d, want 404", recMissing.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx)
	recSSE := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(recSSE, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(recSSE.Body.String(), "event: state\ndata: ") {
		t.Fatalf("SSE response missing initial state event: %q", recSSE.Body.String())
	}
}

func assertApproxUSD(t *testing.T, label string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s cost is nil, want %v", label, want)
	}
	if math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s cost = %v, want %v", label, *got, want)
	}
}
