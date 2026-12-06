package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractRecentTranscriptTurns(t *testing.T) {
	lines := []string{
		// Turn 1 (should be dropped because more than 3 turns precede current prompt).
		`{"type":"user","message":{"content":"turn 1 oldest"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"answer 1"}]}}`,
		// Turn 2: regular prompt + progress text before tool_use + tool_result + thinking + final text.
		`{"type":"user","message":{"content":"turn 2 check lock"}}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"internal thought"},{"type":"text","text":"Reading hook_state_lock.go first."},{"type":"tool_use","id":"t1","name":"Read","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"file body"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Found the retry loop in hook_state_lock.go."}]}}`,
		// Sidechain entries (ignored).
		`{"type":"user","isSidechain":true,"message":{"content":"sidechain prompt"}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"sidechain reply"}]}}`,
		// Interrupt marker (ignored).
		`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		// Turn 3: peer cross-session message (counted).
		`{"type":"user","isMeta":true,"message":{"content":"Another Claude session sent a message:\n<cross-session-message from=\"peer\">reply-1 ready</cross-session-message>"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Reviewed reply-1."}]}}`,
		// Turn 4: queued prompt (counted).
		`{"type":"queue-operation","operation":"remove","content":"turn 4 queued"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Handled queued prompt."}]}}`,
		// Current prompt already appended with no assistant text yet (dropped before taking 3).
		`{"type":"user","message":{"content":"  이거 왜 안됨?  "}}`,
	}

	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	turns, err := extractRecentTranscriptTurns(path, "이거 왜 안됨?")
	if err != nil {
		t.Fatalf("extractRecentTranscriptTurns failed: %v", err)
	}
	if len(turns) != 3 {
		t.Fatalf("len(turns) = %d, want 3: %+v", len(turns), turns)
	}
	if turns[0].User != "turn 2 check lock" {
		t.Fatalf("turn 0 user = %q, want turn 2 check lock", turns[0].User)
	}
	wantAssistant0 := "Reading hook_state_lock.go first.\nFound the retry loop in hook_state_lock.go."
	if turns[0].Assistant != wantAssistant0 {
		t.Fatalf("turn 0 assistant = %q, want %q", turns[0].Assistant, wantAssistant0)
	}
	if !strings.Contains(turns[1].User, "<cross-session-message") || turns[1].Assistant != "Reviewed reply-1." {
		t.Fatalf("turn 1 unexpected: %+v", turns[1])
	}
	if turns[2].User != "turn 4 queued" || turns[2].Assistant != "Handled queued prompt." {
		t.Fatalf("turn 2 unexpected: %+v", turns[2])
	}
}

func TestExtractRecentTranscriptTurnsDropsInProgressCurrentTurn(t *testing.T) {
	lines := []string{
		`{"type":"user","message":{"content":"turn 1"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"ans 1"}]}}`,
		`{"type":"user","message":{"content":"turn 2"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"ans 2"}]}}`,
		`{"type":"user","message":{"content":"turn 3"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"ans 3"}]}}`,
		`{"type":"user","message":{"content":"이거 왜 안됨?"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Checking the logs now."}]}}`,
	}
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	turns, err := extractRecentTranscriptTurns(path, "이거 왜 안됨?")
	if err != nil {
		t.Fatalf("extractRecentTranscriptTurns failed: %v", err)
	}
	if len(turns) != 3 {
		t.Fatalf("len(turns) = %d, want 3: %+v", len(turns), turns)
	}
	if turns[0].User != "turn 1" || turns[1].User != "turn 2" || turns[2].User != "turn 3" {
		t.Fatalf("expected turns 1..3 after dropping in-progress current turn, got %+v", turns)
	}
}

func TestIsValidAugmentQuery(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  bool
	}{
		{"valid single line", "mem4j Windows state lock retry", true},
		{"empty", "", false},
		{"newline", "first line\nsecond line", false},
		{"carriage return", "first line\r\nsecond line", false},
		{"exact max runes", strings.Repeat("가", maxAugmentQueryRunes), true},
		{"over max runes", strings.Repeat("가", maxAugmentQueryRunes+1), false},
	}
	for _, tc := range cases {
		if got := isValidAugmentQuery(tc.query); got != tc.want {
			t.Errorf("%s: isValidAugmentQuery = %v, want %v", tc.name, got, tc.want)
		}
	}
}
