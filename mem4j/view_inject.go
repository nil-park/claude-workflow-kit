package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type viewInjectAttachment struct {
	ID                    string
	Turn                  int
	HookEvent             string
	Timestamp             string
	BodyLen               int
	RequiresUserPromptLog bool
}

func (b *viewStateBuilder) injectBody(id string) (string, bool) {
	body, ok := b.injectBodies[id]
	return body, ok
}

func injectedKeysForHook(hookEvent string, e hookLogEntry) []string {
	dropped := make(map[string]bool, len(e.DroppedKeys))
	for _, k := range e.DroppedKeys {
		dropped[k] = true
	}
	seen := make(map[string]bool)
	var keys []string
	add := func(k string) {
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		keys = append(keys, k)
	}
	if hookEvent == "UserPromptSubmit" {
		for _, k := range e.MatchedKeys {
			if strings.HasPrefix(k, "reminder:") && !dropped[k] {
				add(k)
			}
		}
		for _, k := range e.JudgeKept {
			add(k)
		}
		return keys
	}
	for _, k := range e.MatchedKeys {
		if !dropped[k] {
			add(k)
		}
	}
	return keys
}

func formatLabeledKeys(label string, keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return fmt.Sprintf("%s [%s]", label, strings.Join(keys, ", "))
}

func appendKeyLists(base string, lists ...string) string {
	parts := []string{base}
	for _, l := range lists {
		if l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, "; ")
}

func formatKeyInjectMessage(hookEvent string, keys []string) string {
	return formatLabeledKeys(hookEvent+" injected", keys)
}

func isMem4jClaudeHookCommand(command string) bool {
	s := strings.TrimSpace(command)
	if s == "" {
		return false
	}
	var bin, rest string
	if s[0] == '"' || s[0] == '\'' {
		quote := s[0]
		end := strings.IndexByte(s[1:], quote)
		if end < 0 {
			return false
		}
		bin = s[1 : 1+end]
		rest = s[2+end:]
	} else {
		idx := strings.IndexAny(s, " \t")
		if idx < 0 {
			return false
		}
		bin = s[:idx]
		rest = s[idx:]
	}
	if i := strings.LastIndexAny(bin, `/\`); i >= 0 {
		bin = bin[i+1:]
	}
	base := strings.ToLower(bin)
	if base != "mem4j" && base != "mem4j.exe" {
		return false
	}
	args := strings.Fields(rest)
	return len(args) >= 2 && args[0] == "hook" && strings.HasPrefix(args[1], "claude-")
}

func (b *viewStateBuilder) recordInjectAttachment(id, hookEvent, timestamp, body string, requiresUserPromptLog bool) bool {
	id = strings.TrimSpace(id)
	if id == "" || strings.TrimSpace(body) == "" {
		return false
	}
	if _, exists := b.injectBodies[id]; exists {
		return false
	}
	b.injectBodies[id] = body
	b.attachments = append(b.attachments, viewInjectAttachment{
		ID:                    id,
		Turn:                  len(b.prompts),
		HookEvent:             strings.TrimSpace(hookEvent),
		Timestamp:             timestamp,
		BodyLen:               utf8.RuneCountInString(body),
		RequiresUserPromptLog: requiresUserPromptLog,
	})
	b.noteTime(timestamp)
	return true
}

func (b *viewStateBuilder) ingestHookSuccessAttachment(id, hookEvent, timestamp, command, stdout string) bool {
	if !isMem4jClaudeHookCommand(command) {
		return false
	}
	var out struct {
		HookSpecificOutput *struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.HookSpecificOutput == nil {
		return false
	}
	return b.recordInjectAttachment(id, hookEvent, timestamp, out.HookSpecificOutput.AdditionalContext, false)
}

func (b *viewStateBuilder) ingestUserPromptContextAttachment(id, timestamp string, content []string) bool {
	return b.recordInjectAttachment(id, "UserPromptSubmit", timestamp, strings.Join(content, "\n"), true)
}

func timestampDelta(a, b string) time.Duration {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	if errA != nil || errB != nil {
		return math.MaxInt64
	}
	d := ta.Sub(tb)
	if d < 0 {
		return -d
	}
	return d
}

func linkInjectAttachments(baseItems []viewItem, attachments []viewInjectAttachment, activeUserPromptTurns map[int]bool, nextSeq int) []viewItem {
	items := slices.Clone(baseItems)
	if len(attachments) == 0 {
		return items
	}

	eligible := make([]bool, len(attachments))
	for j, att := range attachments {
		eligible[j] = !att.RequiresUserPromptLog || activeUserPromptTurns[att.Turn]
	}

	type candidate struct {
		itemIdx int
		attIdx  int
		delta   time.Duration
	}
	var candidates []candidate
	for i, it := range items {
		if it.Badge != "inject" || it.InjectID != "" || it.HookEvent == "" {
			continue
		}
		for j, att := range attachments {
			if !eligible[j] || att.Turn != it.Turn || att.HookEvent != it.HookEvent {
				continue
			}
			candidates = append(candidates, candidate{
				itemIdx: i,
				attIdx:  j,
				delta:   timestampDelta(it.Timestamp, att.Timestamp),
			})
		}
	}

	slices.SortStableFunc(candidates, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(a.delta, b.delta),
			cmp.Compare(a.itemIdx, b.itemIdx),
			cmp.Compare(a.attIdx, b.attIdx),
		)
	})

	usedItem := make([]bool, len(items))
	usedAtt := make([]bool, len(attachments))
	for _, c := range candidates {
		if usedItem[c.itemIdx] || usedAtt[c.attIdx] {
			continue
		}
		usedItem[c.itemIdx] = true
		usedAtt[c.attIdx] = true
		items[c.itemIdx].InjectID = attachments[c.attIdx].ID
		items[c.itemIdx].InjectLen = attachments[c.attIdx].BodyLen
	}

	seq := nextSeq
	for j, att := range attachments {
		if !eligible[j] || usedAtt[j] {
			continue
		}
		seq++
		eventLabel := att.HookEvent
		if eventLabel == "" {
			eventLabel = "hook"
		}
		mode := "sync"
		if att.HookEvent == "PostToolUse" {
			mode = "async"
		}
		items = append(items, viewItem{
			Seq:       seq,
			Turn:      att.Turn,
			Timestamp: att.Timestamp,
			Badge:     "inject",
			Mode:      mode,
			Event:     "inject",
			HookEvent: att.HookEvent,
			Message:   fmt.Sprintf("%s injected", eventLabel),
			Count:     1,
			InjectID:  att.ID,
			InjectLen: att.BodyLen,
		})
	}
	return items
}
