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
		`{"ts":"2026-12-03T12:00:01Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["statement:a"],"judgeCandidates":["statement:a"],"judgeKept":["statement:a"],"rewrite":true,"judgeMs":500,"judgeModel":"haiku","judgeTokens":{"input":10,"cacheCreation1h":1000,"cacheRead":200,"output":20},"judgeCostUsd":0.0025,"durationMs":600}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-rewrite-worker","turn":1,"status":"ok","rewriteMs":1200,"rewriteModel":"haiku","rewriteTokens":{"input":100,"cacheCreation":2000,"cacheRead":10000,"output":50},"durationMs":1250}`,
		`{"ts":"2026-12-03T12:00:03Z","event":"claude-post-tool-use","turn":1,"status":"ok","matchedKeys":["statement:async1"],"droppedKeys":["event:dup1"],"durationMs":15}`,
		`{"ts":"2026-12-03T12:00:04Z","event":"claude-gather-rerun","turn":1,"status":"set","trigger":"session-end"}`,
		`{"ts":"2026-12-03T12:00:05Z","event":"claude-gather-worker","turn":1,"status":"ok","trigger":"session-end","turnRange":"1..1","changeCount":1,"gatherMs":2000,"gatherModel":"opus","gatherTokens":{"input":100,"cacheCreation5m":1000,"cacheCreation1h":2000,"cacheRead":5000,"output":100},"durationMs":2050}`,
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

	// Rewrite uses haiku over-100K pricing; legacy cacheCreation maps to 1h.
	// (100*0.50 + 2000*1.00 + 10000*0.05 + 50*2.50) / 1e6 = 0.002675
	assertApproxUSD(t, "rewrite", byCat["rewrite"].CostUSD, 0.002675)

	// Gather opus: (100*4 + 1000*5 + 2000*8 + 5000*0.20 + 100*20) / 1e6 = 0.0244
	assertApproxUSD(t, "gather", byCat["gather"].CostUSD, 0.0244)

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
			if it.Event == "claude-gather-rerun" && strings.Contains(it.Message, "set") {
				foundRerun = true
			}
			if it.Badge == "inject" && strings.Contains(it.Message, "PostToolUse") && strings.Contains(it.Message, "statement:async1") {
				foundPostToolInject = true
			}
		}
	}
	if !foundRerun {
		t.Fatal("expected claude-gather-rerun row in timeline")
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

func TestViewInjectAttachmentParsingAndLinking(t *testing.T) {
	b := newViewStateBuilder()

	trLines := []string{
		`{"type":"attachment","uuid":"att-start","timestamp":"2026-12-03T12:00:00.000Z","attachment":{"type":"hook_additional_context","hookEvent":"SessionStart","content":["session line 1","session line 2"]}}`,
		`{"type":"attachment","uuid":"att-other","timestamp":"2026-12-03T12:00:00.100Z","attachment":{"type":"other_type","hookEvent":"SessionStart","content":["ignored"]}}`,
		`{"type":"user","timestamp":"2026-12-03T12:00:01.000Z","cwd":"C:\\Git\\repo","message":{"content":"first prompt"}}`,
		`{"type":"attachment","uuid":"att-up-1","timestamp":"2026-12-03T12:00:01.200Z","attachment":{"type":"hook_additional_context","hookEvent":"UserPromptSubmit","content":["recalled 한글"]}}`,
		`{"type":"attachment","uuid":"att-pt-far","timestamp":"2026-12-03T12:00:05.000Z","attachment":{"type":"hook_additional_context","hookEvent":"PostToolUse","content":["earlier post-tool"]}}`,
		`{"type":"attachment","uuid":"att-pt-near","timestamp":"2026-12-03T12:00:10.000Z","attachment":{"type":"hook_additional_context","hookEvent":"PostToolUse","content":["nearer post-tool"]}}`,
		`{"type":"attachment","uuid":"att-stop","timestamp":"2026-12-03T12:00:20.000Z","attachment":{"type":"hook_additional_context","hookEvent":"Stop","content":["stop hook body"]}}`,
	}
	for _, line := range trLines {
		b.ingestTranscriptLine(line)
	}

	if len(b.attachments) != 5 {
		t.Fatalf("attachments = %d, want 5: %+v", len(b.attachments), b.attachments)
	}
	startBody, ok := b.injectBody("att-start")
	if b.attachments[0].Turn != 0 || !ok || startBody != "session line 1\nsession line 2" {
		t.Fatalf("unexpected SessionStart attachment: att=%+v ok=%v body=%q", b.attachments[0], ok, startBody)
	}
	if b.attachments[1].Turn != 1 || b.attachments[1].BodyLen != 11 {
		t.Fatalf("unexpected UserPromptSubmit attachment: %+v", b.attachments[1])
	}

	logLines := []string{
		`{"ts":"2026-12-03T12:00:01.050Z","event":"claude-user-prompt","turn":1,"status":"ok","matchedKeys":["statement:a"],"judgeKept":["statement:a"],"durationMs":50}`,
		`{"ts":"2026-12-03T12:00:09.900Z","event":"claude-post-tool-use","turn":1,"status":"ok","matchedKeys":["statement:b"],"durationMs":10}`,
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

	var foundStart, foundLinkedUP, foundLinkedPT, foundUnlinkedPT, foundStop bool
	for _, it := range byTurn[0] {
		if it.Badge == "inject" && it.InjectID == "att-start" && it.Message == "SessionStart injected" && it.InjectLen == len("session line 1\nsession line 2") {
			foundStart = true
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
		case "att-stop":
			if it.Message == "Stop injected" && it.InjectLen == len("stop hook body") {
				foundStop = true
			}
		}
	}
	if !foundStart || !foundLinkedUP || !foundLinkedPT || !foundUnlinkedPT || !foundStop {
		t.Fatalf("missing expected inject rows: start=%v up=%v ptNear=%v ptFar=%v stop=%v; turns=%+v",
			foundStart, foundLinkedUP, foundLinkedPT, foundUnlinkedPT, foundStop, snap.Turns)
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
