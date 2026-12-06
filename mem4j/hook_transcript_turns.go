package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

const (
	augmentRecentTurnCount   = 3
	maxAugmentUserRunes      = 2000
	maxAugmentAssistantRunes = 2000
)

type transcriptPromptEntry struct {
	Type             string
	Operation        string
	IsSidechain      bool
	IsMeta           bool
	IsCompactSummary bool
	Content          json.RawMessage
	MessageContent   json.RawMessage
	HasMessage       bool
}

// classifyTranscriptPrompt returns the prompt text and kind ("user", "peer", or
// "queued") when the transcript entry counts as a turn prompt. Both view_parse.go
// and the augment worker extractor share this rule so turn counting stays aligned.
func classifyTranscriptPrompt(e transcriptPromptEntry) (text, kind string, ok bool) {
	if e.Type == "queue-operation" && e.Operation == "remove" {
		t := extractJSONString(e.Content)
		if strings.TrimSpace(t) == "" {
			return "", "", false
		}
		return t, "queued", true
	}
	if e.Type == "user" && !e.IsCompactSummary && !e.IsSidechain && e.HasMessage {
		t, isToolOnly := extractUserPromptText(e.MessageContent)
		if isToolOnly || strings.TrimSpace(t) == "" {
			return "", "", false
		}
		trimmed := strings.TrimLeft(t, " \t\r\n")
		if strings.HasPrefix(trimmed, "<local-command-") ||
			strings.HasPrefix(trimmed, "<command-name>") ||
			strings.HasPrefix(trimmed, "[Request interrupted by user") {
			return "", "", false
		}
		if e.IsMeta && !strings.Contains(t, "<cross-session-message") {
			return "", "", false
		}
		k := "user"
		if e.IsMeta {
			k = "peer"
		}
		return t, k, true
	}
	return "", "", false
}

func extractAssistantTextBlocks(raw json.RawMessage) string {
	if s := strings.TrimSpace(extractJSONString(raw)); s != "" {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) == 0 {
		return ""
	}
	var parts []string
	for _, blk := range blocks {
		if blk.Type == "text" {
			if t := strings.TrimSpace(blk.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func truncateHeadRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func truncateTailRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[len(runes)-maxRunes:])
}

func extractRecentTranscriptTurns(path, currentPrompt string) ([]claudecli.AugmentTurn, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	const ringCap = augmentRecentTurnCount + 1
	turns := make([]claudecli.AugmentTurn, 0, ringCap)

	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var raw struct {
				Type             string          `json:"type"`
				Operation        string          `json:"operation"`
				IsSidechain      bool            `json:"isSidechain"`
				IsMeta           bool            `json:"isMeta"`
				IsCompactSummary bool            `json:"isCompactSummary"`
				Content          json.RawMessage `json:"content"`
				Message          *struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(trimmed, &raw) == nil {
				var msgContent json.RawMessage
				if raw.Message != nil {
					msgContent = raw.Message.Content
				}
				if text, _, ok := classifyTranscriptPrompt(transcriptPromptEntry{
					Type:             raw.Type,
					Operation:        raw.Operation,
					IsSidechain:      raw.IsSidechain,
					IsMeta:           raw.IsMeta,
					IsCompactSummary: raw.IsCompactSummary,
					Content:          raw.Content,
					MessageContent:   msgContent,
					HasMessage:       raw.Message != nil,
				}); ok {
					turn := claudecli.AugmentTurn{
						User: truncateHeadRunes(strings.TrimSpace(text), maxAugmentUserRunes),
					}
					if len(turns) == ringCap {
						copy(turns, turns[1:])
						turns[ringCap-1] = turn
					} else {
						turns = append(turns, turn)
					}
				} else if raw.Type == "assistant" && !raw.IsSidechain && raw.Message != nil && len(turns) > 0 {
					if text := extractAssistantTextBlocks(raw.Message.Content); text != "" {
						cur := &turns[len(turns)-1]
						if cur.Assistant == "" {
							cur.Assistant = text
						} else {
							cur.Assistant += "\n" + text
						}
						cur.Assistant = truncateTailRunes(cur.Assistant, maxAugmentAssistantRunes)
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, readErr
		}
	}

	curPrompt := truncateHeadRunes(strings.TrimSpace(currentPrompt), maxAugmentUserRunes)
	if len(turns) > 0 && curPrompt != "" && turns[len(turns)-1].User == curPrompt {
		turns = turns[:len(turns)-1]
	}
	if len(turns) > augmentRecentTurnCount {
		turns = turns[len(turns)-augmentRecentTurnCount:]
	}
	return turns, nil
}
