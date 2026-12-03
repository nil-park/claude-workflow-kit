package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type viewInjectAttachment struct {
	ID        string
	Turn      int
	HookEvent string
	Timestamp string
	BodyLen   int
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

func formatKeyInjectMessage(hookEvent string, keys []string) string {
	return fmt.Sprintf("%s injected [%s]", hookEvent, strings.Join(keys, ", "))
}

func (b *viewStateBuilder) ingestInjectAttachment(id, hookEvent, timestamp string, content []string) bool {
	id = strings.TrimSpace(id)
	body := strings.Join(content, "\n")
	if id == "" || strings.TrimSpace(body) == "" {
		return false
	}
	if _, exists := b.injectBodies[id]; exists {
		return false
	}
	b.injectBodies[id] = body
	b.attachments = append(b.attachments, viewInjectAttachment{
		ID:        id,
		Turn:      len(b.prompts),
		HookEvent: strings.TrimSpace(hookEvent),
		Timestamp: timestamp,
		BodyLen:   utf8.RuneCountInString(body),
	})
	b.noteTime(timestamp)
	return true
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

func linkInjectAttachments(baseItems []viewItem, attachments []viewInjectAttachment, nextSeq int) []viewItem {
	items := slices.Clone(baseItems)
	if len(attachments) == 0 {
		return items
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
			if att.Turn != it.Turn || att.HookEvent != it.HookEvent {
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
		if usedAtt[j] {
			continue
		}
		seq++
		eventLabel := att.HookEvent
		if eventLabel == "" {
			eventLabel = "hook"
		}
		items = append(items, viewItem{
			Seq:       seq,
			Turn:      att.Turn,
			Timestamp: att.Timestamp,
			Badge:     "inject",
			Mode:      "sync",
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
