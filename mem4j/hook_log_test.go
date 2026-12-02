package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

func TestHookLogRoutingAndSanitization(t *testing.T) {
	dir := t.TempDir()
	sharedPath := filepath.Join(dir, "hook.log")

	appendHookLog(sharedPath, "", hookLogEntry{Event: "claude-user-prompt", Status: "error", Error: "decode stdin"})
	appendHookLog(sharedPath, "sess-1", hookLogEntry{
		Event:      "claude-user-prompt",
		Turn:       2,
		Status:     "ok",
		JudgeModel: claudecli.JudgeModel,
	})
	rawID := "../evil/sess:99"
	appendHookLog(sharedPath, rawID, hookLogEntry{Event: "claude-stop", Turn: 4, Status: "ok"})

	sharedRaw, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("read shared log: %v", err)
	}
	if !strings.Contains(string(sharedRaw), `"error":"decode stdin"`) {
		t.Fatalf("shared log missing error entry: %s", string(sharedRaw))
	}

	sessRaw, err := os.ReadFile(filepath.Join(dir, "logs", "sess-1.jsonl"))
	if err != nil {
		t.Fatalf("read session log: %v", err)
	}
	var entry hookLogEntry
	if err := json.Unmarshal(bytes.TrimSpace(sessRaw), &entry); err != nil {
		t.Fatalf("unmarshal session log: %v", err)
	}
	if entry.Turn != 2 || entry.JudgeModel != "haiku" {
		t.Fatalf("unexpected session log entry: %+v", entry)
	}

	sanitizedPath := filepath.Join(dir, "logs", sanitizeStateID(rawID)+".jsonl")
	if _, err := os.Stat(sanitizedPath); err != nil {
		t.Fatalf("expected sanitized session log at %s: %v", sanitizedPath, err)
	}
}

func TestSessionLogDoesNotRotateAtSharedLimit(t *testing.T) {
	dir := t.TempDir()
	sharedPath := filepath.Join(dir, "hook.log")

	appendHookLogWithLimit(sharedPath, "sess-no-rot", hookLogEntry{Event: "first", Turn: 1, Status: "ok"}, 50)
	appendHookLogWithLimit(sharedPath, "sess-no-rot", hookLogEntry{Event: "second", Turn: 2, Status: "ok"}, 50)

	sessPath := filepath.Join(dir, "logs", "sess-no-rot.jsonl")
	if _, err := os.Stat(sessPath + ".1"); !os.IsNotExist(err) {
		t.Fatalf("session log must not rotate, backup stat err=%v", err)
	}
	raw, err := os.ReadFile(sessPath)
	if err != nil {
		t.Fatalf("read session log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected both entries in session log without rotation, got %d lines", len(lines))
	}
}
