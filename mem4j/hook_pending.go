package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

const pendingInstructionFileName = "mem4j-pending-instructions.jsonl"

type pendingInstructionEntry struct {
	Timestamp string   `json:"ts"`
	Scopes    []string `json:"scopes"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Reason    string   `json:"reason"`
}

func pendingInstructionPathForState(statePath string) string {
	if statePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), pendingInstructionFileName)
}

func appendPendingInstruction(path string, prop claudecli.InstructionProposal, now time.Time) error {
	title := strings.TrimSpace(normalizeText(prop.Title))
	body := strings.TrimSpace(normalizeText(prop.Body))
	if path == "" || (title == "" && body == "") {
		return nil
	}
	scopes := make([]string, 0, len(prop.Scopes))
	for _, s := range prop.Scopes {
		if n := strings.TrimSpace(normalizeText(s)); n != "" {
			scopes = append(scopes, n)
		}
	}
	return appendJSONLFile(path, pendingInstructionEntry{
		Timestamp: now.UTC().Format(time.RFC3339),
		Scopes:    scopes,
		Title:     title,
		Body:      body,
		Reason:    strings.TrimSpace(normalizeText(prop.Reason)),
	})
}

func consumePendingInstructions(path string) ([]pendingInstructionEntry, error) {
	return consumeJSONLQueue(path, func(e pendingInstructionEntry) bool {
		return strings.TrimSpace(e.Title) != "" || strings.TrimSpace(e.Body) != ""
	})
}

func formatPendingInstructionBlock(entries []pendingInstructionEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("다음은 백그라운드 갈무리 워커가 제안해 사용자 확인을 기다리는 상시 지침(Instruction) 변경이다.\n")
	for _, e := range entries {
		b.WriteByte('\n')
		fmt.Fprintf(&b, "<pending_instruction title=%q scopes=%q>\n", e.Title, strings.Join(e.Scopes, ", "))
		if e.Reason != "" {
			fmt.Fprintf(&b, "사유: %s\n\n", e.Reason)
		}
		b.WriteString(strings.TrimSpace(e.Body))
		b.WriteString("\n</pending_instruction>\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
