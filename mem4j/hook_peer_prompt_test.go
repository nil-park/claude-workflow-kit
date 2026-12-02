package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

func TestIsPeerPrompt(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
		want   bool
	}{
		{
			name:   "peer block",
			prompt: "<cross-session-message from=\"agy-1\" from-name=\"agy-1\" from-mode=\"prompting\">\nreply-42.md\n</cross-session-message>",
			want:   true,
		},
		{
			name:   "peer block with surrounding whitespace",
			prompt: " \n\t<cross-session-message from=\"agy-1\">reply-42.md</cross-session-message>\r\n ",
			want:   true,
		},
		{
			name:   "user prompt mentioning tag in middle",
			prompt: "Please inspect <cross-session-message from=\"agy-1\">body</cross-session-message> handling.",
			want:   false,
		},
		{
			name:   "prefix only",
			prompt: "<cross-session-message from=\"agy-1\">body",
			want:   false,
		},
		{
			name:   "empty",
			prompt: "",
			want:   false,
		},
		{
			name:   "whitespace only",
			prompt: "   \n\t ",
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPeerPrompt(tc.prompt); got != tc.want {
				t.Errorf("isPeerPrompt(%q) = %v, want %v", tc.prompt, got, tc.want)
			}
		})
	}
}

func TestPeerPromptSkipsRecallAndPreservesNotificationFiles(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"scopes":["박광석"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scratchDir := filepath.Join(dir, "scratch")
	logPath := filepath.Join(dir, "hook.log")
	statePath, err := resolveSessionStatePath(false, scratchDir, "s-peer", "")
	if err != nil {
		t.Fatal(err)
	}

	ts := time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)
	notifPath := notificationPathForState(statePath)
	if err := appendNotification(notifPath, "새 사실 1건을 저장했다.", ts); err != nil {
		t.Fatal(err)
	}
	pendingPath := pendingInstructionPathForState(statePath)
	if err := appendPendingInstruction(pendingPath, claudecli.InstructionProposal{
		Scopes: []string{"박광석"},
		Title:  "제안 지침",
		Body:   "본문",
		Reason: "사유",
	}, ts); err != nil {
		t.Fatal(err)
	}

	peerPrompt := "<cross-session-message from=\"agy-1\" from-name=\"agy-1\" from-mode=\"prompting\">\nC:/tmp/reply-43.md\n</cross-session-message>"
	stdin := `{"session_id":"s-peer","scratchpad_dir":` + mustJSON(t, scratchDir) + `,"prompt":` + mustJSON(t, peerPrompt) + `}`
	var stdout, stderr bytes.Buffer
	if err := run(
		[]string{"hook", "claude-user-prompt", "-config", cfgPath, "-log", logPath},
		strings.NewReader(stdin),
		&stdout, &stderr,
	); err != nil {
		t.Fatalf("claude-user-prompt failed: %v (stderr=%q)", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout for peer prompt, got %q", stdout.String())
	}

	st, err := loadSessionState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Turn.Index != 1 || st.Turn.Prompt != peerPrompt {
		t.Fatalf("unexpected turn state: %+v", st.Turn)
	}

	notifs, err := consumeNotifications(notifPath)
	if err != nil || len(notifs) != 1 || notifs[0].Text != "새 사실 1건을 저장했다." {
		t.Fatalf("expected notification file preserved, got %+v (err=%v)", notifs, err)
	}
	pending, err := consumePendingInstructions(pendingPath)
	if err != nil || len(pending) != 1 || pending[0].Title != "제안 지침" {
		t.Fatalf("expected pending instruction file preserved, got %+v (err=%v)", pending, err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "logs", "s-peer.jsonl"))
	if err != nil {
		t.Fatalf("read session log: %v", err)
	}
	var entry hookLogEntry
	if err := json.Unmarshal(bytes.TrimSpace(raw), &entry); err != nil {
		t.Fatalf("unmarshal session log: %v", err)
	}
	if entry.Status != "skipped" || entry.Reason != "peer_prompt" || entry.Turn != 1 {
		t.Fatalf("session log = %+v, want skipped/peer_prompt turn=1", entry)
	}
}
