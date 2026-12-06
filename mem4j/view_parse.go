package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

type viewPrompt struct {
	Turn      int    `json:"turn"`
	Timestamp string `json:"timestamp"`
	Text      string `json:"text"`
	Kind      string `json:"kind"`
}

type viewItem struct {
	Seq        int         `json:"-"`
	Turn       int         `json:"turn"`
	Timestamp  string      `json:"timestamp"`
	Badge      string      `json:"badge"`
	Mode       string      `json:"mode"`
	Category   string      `json:"category,omitempty"`
	Event      string      `json:"event,omitempty"`
	HookEvent  string      `json:"-"`
	Message    string      `json:"message"`
	Detail     string      `json:"detail,omitempty"`
	Tokens     *viewTokens `json:"tokens,omitempty"`
	CostUSD    *float64    `json:"costUsd,omitempty"`
	LatencyMs  *int64      `json:"latencyMs,omitempty"`
	DurationMs int64       `json:"durationMs,omitempty"`
	Count      int         `json:"count,omitempty"`
	InjectID   string      `json:"injectId,omitempty"`
	InjectLen  int         `json:"injectLen,omitempty"`
}

type viewStateBuilder struct {
	cwd                   string
	model                 string
	startedAt             string
	lastAt                string
	prompts               []viewPrompt
	items                 []viewItem
	attachments           []viewInjectAttachment
	injectBodies          map[string]string
	userPromptActiveTurns map[int]bool
	seenMsgIDs            map[string]bool
	nextSeq               int
}

func newViewStateBuilder() *viewStateBuilder {
	return &viewStateBuilder{
		injectBodies:          make(map[string]string),
		userPromptActiveTurns: make(map[int]bool),
		seenMsgIDs:            make(map[string]bool),
	}
}

func (b *viewStateBuilder) noteTime(ts string) {
	if ts == "" {
		return
	}
	if b.startedAt == "" || ts < b.startedAt {
		b.startedAt = ts
	}
	if b.lastAt == "" || ts > b.lastAt {
		b.lastAt = ts
	}
}

func (b *viewStateBuilder) addItem(item viewItem) {
	b.nextSeq++
	item.Seq = b.nextSeq
	if item.Count == 0 {
		item.Count = 1
	}
	b.items = append(b.items, item)
	b.noteTime(item.Timestamp)
}

func (b *viewStateBuilder) ingestTranscriptLine(line string) bool {
	var raw struct {
		Type             string          `json:"type"`
		UUID             string          `json:"uuid"`
		Timestamp        string          `json:"timestamp"`
		CWD              string          `json:"cwd"`
		IsSidechain      bool            `json:"isSidechain"`
		IsMeta           bool            `json:"isMeta"`
		IsCompactSummary bool            `json:"isCompactSummary"`
		Operation        string          `json:"operation"`
		Content          json.RawMessage `json:"content"`
		Attachment       *struct {
			Type      string          `json:"type"`
			HookEvent string          `json:"hookEvent"`
			Command   string          `json:"command"`
			Stdout    string          `json:"stdout"`
			Content   json.RawMessage `json:"content"`
		} `json:"attachment"`
		Message *struct {
			ID      string          `json:"id"`
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
			Usage   *struct {
				InputTokens              int `json:"input_tokens"`
				CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				CacheCreation            *struct {
					Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
					Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
				} `json:"cache_creation"`
				CacheReadInputTokens int `json:"cache_read_input_tokens"`
				OutputTokens         int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return false
	}
	if b.cwd == "" && strings.TrimSpace(raw.CWD) != "" {
		b.cwd = strings.TrimSpace(raw.CWD)
	}

	if raw.Type == "attachment" && !raw.IsSidechain && raw.Attachment != nil {
		switch raw.Attachment.Type {
		case "hook_success":
			return b.ingestHookSuccessAttachment(raw.UUID, raw.Attachment.HookEvent, raw.Timestamp, raw.Attachment.Command, raw.Attachment.Stdout)
		case "hook_additional_context":
			if strings.TrimSpace(raw.Attachment.HookEvent) == "UserPromptSubmit" {
				var content []string
				if err := json.Unmarshal(raw.Attachment.Content, &content); err != nil {
					return false
				}
				return b.ingestUserPromptContextAttachment(raw.UUID, raw.Timestamp, content)
			}
		}
	}

	if raw.Type == "queue-operation" && raw.Operation == "remove" {
		text := extractJSONString(raw.Content)
		if strings.TrimSpace(text) == "" {
			return false
		}
		b.appendPrompt(raw.Timestamp, text, "queued")
		return true
	}

	if raw.Type == "user" && !raw.IsCompactSummary && !raw.IsSidechain && raw.Message != nil {
		text, isToolOnly := extractUserPromptText(raw.Message.Content)
		if isToolOnly || strings.TrimSpace(text) == "" {
			return false
		}
		trimmed := strings.TrimLeft(text, " \t\r\n")
		if strings.HasPrefix(trimmed, "<local-command-") ||
			strings.HasPrefix(trimmed, "<command-name>") ||
			strings.HasPrefix(trimmed, "[Request interrupted by user") {
			return false
		}
		if raw.IsMeta && !strings.Contains(text, "<cross-session-message") {
			return false
		}
		kind := "user"
		if raw.IsMeta {
			kind = "peer"
		}
		b.appendPrompt(raw.Timestamp, text, kind)
		return true
	}

	if raw.Type == "assistant" && !raw.IsSidechain && raw.Message != nil && raw.Message.Usage != nil {
		mid := strings.TrimSpace(raw.Message.ID)
		if mid != "" {
			if b.seenMsgIDs[mid] {
				return false
			}
			b.seenMsgIDs[mid] = true
		}
		if m := strings.TrimSpace(raw.Message.Model); m != "" {
			b.model = m
		}
		u := raw.Message.Usage
		cw5m, cw1h := 0, u.CacheCreationInputTokens
		if u.CacheCreation != nil && (u.CacheCreation.Ephemeral5mInputTokens > 0 || u.CacheCreation.Ephemeral1hInputTokens > 0) {
			cw5m = u.CacheCreation.Ephemeral5mInputTokens
			cw1h = u.CacheCreation.Ephemeral1hInputTokens
		}
		tok := viewTokens{
			Input:        u.InputTokens,
			CacheWrite5m: cw5m,
			CacheWrite1h: cw1h,
			CacheRead:    u.CacheReadInputTokens,
			Output:       u.OutputTokens,
		}
		var costPtr *float64
		if c, ok := estimateCostUSD(raw.Message.Model, tok, false); ok {
			costPtr = &c
		}
		b.addItem(viewItem{
			Turn:      len(b.prompts),
			Timestamp: raw.Timestamp,
			Badge:     "main",
			Mode:      "sync",
			Category:  "main",
			Event:     "assistant",
			Message:   formatTokenSummary(tok),
			Tokens:    &tok,
			CostUSD:   costPtr,
		})
		return true
	}
	return false
}

func (b *viewStateBuilder) appendPrompt(ts, text, kind string) {
	b.prompts = append(b.prompts, viewPrompt{
		Turn:      len(b.prompts) + 1,
		Timestamp: ts,
		Text:      truncatePromptPreview(text, 160),
		Kind:      kind,
	})
	b.noteTime(ts)
}

type viewHookLogEntry struct {
	hookLogEntry
	LegacyRewrite        *bool           `json:"rewrite,omitempty"`
	LegacyRewrittenQuery string          `json:"rewrittenQuery,omitempty"`
	LegacyRewriteMs      int64           `json:"rewriteMs,omitempty"`
	LegacyRewriteModel   string          `json:"rewriteModel,omitempty"`
	LegacyRewriteTokens  *hookTokenUsage `json:"rewriteTokens,omitempty"`
}

func (b *viewStateBuilder) ingestHookLogLine(line string) bool {
	var raw viewHookLogEntry
	if err := json.Unmarshal([]byte(line), &raw); err != nil || raw.Event == "" {
		return false
	}
	e := raw.hookLogEntry
	if e.Augment == nil && raw.LegacyRewrite != nil {
		e.Augment = raw.LegacyRewrite
	}
	if e.AugmentedQuery == "" {
		e.AugmentedQuery = raw.LegacyRewrittenQuery
	}
	if e.AugmentMs == 0 {
		e.AugmentMs = raw.LegacyRewriteMs
	}
	if e.AugmentModel == "" {
		e.AugmentModel = raw.LegacyRewriteModel
	}
	if e.AugmentTokens == nil {
		e.AugmentTokens = raw.LegacyRewriteTokens
	}
	switch e.Event {
	case "claude-user-prompt":
		b.ingestUserPromptHook(e)
	case "claude-post-tool-use":
		return b.ingestPostToolUseHook(e)
	case "claude-stop":
		if e.Status == "ok" || e.Status == "skipped" {
			return false
		}
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      e.Event,
			Message:    formatHookStatus("Stop hook", e.Status, e.Reason, e.DurationMs),
			DurationMs: e.DurationMs,
		})
	case "claude-session-start":
		extra := ""
		if len(e.ActiveScopes) > 0 {
			extra = fmt.Sprintf("scopes: %d", len(e.ActiveScopes))
		}
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      e.Event,
			Message:    formatHookStatusWithExtra("SessionStart hook", e.Status, e.Reason, extra, e.DurationMs),
			DurationMs: e.DurationMs,
		})
	case "claude-pre-compact":
		extra := ""
		if e.WorkerStarted {
			extra = "started distill worker"
		}
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      e.Event,
			Message:    formatHookStatusWithExtra("PreCompact hook", e.Status, e.Reason, extra, e.DurationMs),
			DurationMs: e.DurationMs,
		})
	case "claude-session-end":
		extra := ""
		if e.WorkerStarted {
			extra = "started distill worker"
		}
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      e.Event,
			Message:    formatHookStatusWithExtra("SessionEnd hook", e.Status, e.Reason, extra, e.DurationMs),
			DurationMs: e.DurationMs,
		})
	case "claude-augment-worker":
		b.ingestAugmentWorkerLog(e, "augment")
	case "claude-rewrite-worker":
		b.ingestAugmentWorkerLog(e, "fork")
	case "claude-distill-worker":
		b.ingestGatherWorkerLog(e)
	case "claude-distill-rerun":
		msg := fmt.Sprintf("distill rerun mark %s", e.Status)
		if e.Trigger != "" {
			msg += fmt.Sprintf(" (%s)", e.Trigger)
		}
		b.addItem(viewItem{
			Turn:      e.Turn,
			Timestamp: e.Timestamp,
			Badge:     "hook",
			Mode:      "async",
			Event:     e.Event,
			Message:   msg,
		})
	default:
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      e.Event,
			Message:    formatHookStatus(e.Event, e.Status, e.Reason, e.DurationMs),
			DurationMs: e.DurationMs,
		})
	}
	return true
}

func (b *viewStateBuilder) ingestUserPromptHook(e hookLogEntry) {
	if e.Status != "skipped" {
		b.userPromptActiveTurns[e.Turn] = true
	}
	hasJudge := e.JudgeMs > 0 || e.JudgeTokens != nil || e.JudgeCostUSD > 0 || len(e.JudgeCandidates) > 0
	if hasJudge {
		tok := hookTokensToView(e.JudgeTokens)
		var costPtr *float64
		if e.JudgeCostUSD > 0 {
			c := e.JudgeCostUSD
			costPtr = &c
		}
		var latPtr *int64
		if e.JudgeMs > 0 {
			l := e.JudgeMs
			latPtr = &l
		}
		parts := []string{fmt.Sprintf("judge kept %d/%d", len(e.JudgeKept), len(e.JudgeCandidates))}
		if e.JudgeModel != "" {
			parts = append(parts, e.JudgeModel)
		}
		if e.Augment != nil && *e.Augment {
			parts = append(parts, "augment=true")
		}
		if e.JudgeMs > 0 {
			parts = append(parts, fmt.Sprintf("(%s)", formatDurationBrief(e.JudgeMs)))
		}
		judgeMsg := appendKeyLists(
			strings.Join(parts, " "),
			formatLabeledKeys("judge dropped", e.JudgeDropped),
			formatLabeledKeys("duplicate", e.DroppedKeys),
		)
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "judge",
			Mode:       "sync",
			Category:   "judge",
			Event:      "judge",
			Message:    judgeMsg,
			Tokens:     tok,
			CostUSD:    costPtr,
			LatencyMs:  latPtr,
			DurationMs: e.JudgeMs,
		})
	}

	hookMsg := formatHookStatus("UserPromptSubmit hook", e.Status, e.Reason, e.DurationMs)
	if !hasJudge && len(e.DroppedKeys) > 0 {
		hookMsg = appendKeyLists(hookMsg, formatLabeledKeys("duplicate", e.DroppedKeys))
	}
	b.addItem(viewItem{
		Turn:       e.Turn,
		Timestamp:  e.Timestamp,
		Badge:      "hook",
		Mode:       "sync",
		Event:      e.Event,
		Message:    hookMsg,
		DurationMs: e.DurationMs,
	})

	if keys := injectedKeysForHook("UserPromptSubmit", e); len(keys) > 0 {
		b.addItem(viewItem{
			Turn:      e.Turn,
			Timestamp: e.Timestamp,
			Badge:     "inject",
			Mode:      "sync",
			Event:     "inject",
			HookEvent: "UserPromptSubmit",
			Message:   formatKeyInjectMessage("UserPromptSubmit", keys),
		})
	}
}

func (b *viewStateBuilder) ingestPostToolUseHook(e hookLogEntry) bool {
	added := false
	keys := injectedKeysForHook("PostToolUse", e)
	if (e.Status != "ok" && e.Status != "skipped") || len(keys) > 0 || len(e.DroppedKeys) > 0 {
		prefix := "PostToolUse"
		if toolName := strings.TrimSpace(e.ToolName); toolName != "" {
			prefix += " " + toolName
		}
		msg := fmt.Sprintf("%s hook %s", prefix, e.Status)
		if e.Reason != "" {
			msg += fmt.Sprintf(" (%s)", e.Reason)
		}
		if len(e.DroppedKeys) > 0 {
			msg = appendKeyLists(msg, formatLabeledKeys("duplicate", e.DroppedKeys))
		}
		b.addItem(viewItem{
			Turn:       e.Turn,
			Timestamp:  e.Timestamp,
			Badge:      "hook",
			Mode:       "sync",
			Event:      "claude-post-tool-use",
			Message:    msg,
			DurationMs: e.DurationMs,
		})
		added = true
	}
	if len(keys) > 0 {
		b.addItem(viewItem{
			Turn:      e.Turn,
			Timestamp: e.Timestamp,
			Badge:     "inject",
			Mode:      "async",
			Event:     "inject",
			HookEvent: "PostToolUse",
			Message:   formatKeyInjectMessage("PostToolUse", keys),
		})
		added = true
	}
	return added
}

func (b *viewStateBuilder) ingestAugmentWorkerLog(e hookLogEntry, badge string) {
	tok := hookTokensToView(e.AugmentTokens)
	var costPtr *float64
	if tok != nil {
		if c, ok := estimateCostUSD(e.AugmentModel, *tok, true); ok {
			costPtr = &c
		}
	}
	var latPtr *int64
	if e.AugmentMs > 0 {
		l := e.AugmentMs
		latPtr = &l
	}
	parts := []string{"augment worker"}
	if e.AugmentModel != "" {
		parts = append(parts, e.AugmentModel)
	}
	parts = append(parts, e.Status)
	if e.Reason != "" {
		parts = append(parts, fmt.Sprintf("(%s)", e.Reason))
	}
	if e.AugmentedQuery != "" {
		parts = append(parts, fmt.Sprintf("%q", truncatePromptPreview(e.AugmentedQuery, 80)))
	}
	if e.DurationMs > 0 {
		parts = append(parts, fmt.Sprintf("(%s)", formatDurationBrief(e.DurationMs)))
	}
	b.addItem(viewItem{
		Turn:       e.Turn,
		Timestamp:  e.Timestamp,
		Badge:      badge,
		Mode:       "async",
		Category:   "augment",
		Event:      e.Event,
		Message:    strings.Join(parts, " "),
		Tokens:     tok,
		CostUSD:    costPtr,
		LatencyMs:  latPtr,
		DurationMs: e.DurationMs,
	})
}

func (b *viewStateBuilder) ingestGatherWorkerLog(e hookLogEntry) {
	tok := hookTokensToView(e.GatherTokens)
	var costPtr *float64
	if tok != nil {
		if c, ok := estimateCostUSD(e.GatherModel, *tok, false); ok {
			costPtr = &c
		}
	}
	var latPtr *int64
	if e.GatherMs > 0 {
		l := e.GatherMs
		latPtr = &l
	}
	parts := []string{"distill worker"}
	if e.GatherModel != "" {
		parts = append(parts, e.GatherModel)
	}
	parts = append(parts, e.Status)
	var details []string
	if e.Trigger != "" {
		details = append(details, e.Trigger)
	}
	if e.Reason != "" {
		details = append(details, e.Reason)
	}
	if e.TurnRange != "" {
		details = append(details, "turns "+e.TurnRange)
	}
	if e.ChangeCount > 0 {
		details = append(details, fmt.Sprintf("changes %d", e.ChangeCount))
	}
	if e.ProposalCount > 0 {
		details = append(details, fmt.Sprintf("proposals %d", e.ProposalCount))
	}
	if e.DurationMs > 0 {
		details = append(details, formatDurationBrief(e.DurationMs))
	}
	if len(details) > 0 {
		parts = append(parts, "("+strings.Join(details, ", ")+")")
	}
	b.addItem(viewItem{
		Turn:       e.Turn,
		Timestamp:  e.Timestamp,
		Badge:      "fork",
		Mode:       "async",
		Category:   "distill",
		Event:      e.Event,
		Message:    strings.Join(parts, " "),
		Tokens:     tok,
		CostUSD:    costPtr,
		LatencyMs:  latPtr,
		DurationMs: e.DurationMs,
	})
}

func hookTokensToView(u *hookTokenUsage) *viewTokens {
	if u == nil {
		return nil
	}
	cw5m, cw1h := u.CacheCreation5m, u.CacheCreation1h
	if cw5m == 0 && cw1h == 0 && u.CacheCreation > 0 {
		cw1h = u.CacheCreation
	}
	tok := viewTokens{
		Input:        u.Input,
		CacheWrite5m: cw5m,
		CacheWrite1h: cw1h,
		CacheRead:    u.CacheRead,
		Output:       u.Output,
	}
	if tok.isZero() {
		return nil
	}
	return &tok
}

func extractJSONString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func extractUserPromptText(raw json.RawMessage) (string, bool) {
	if s := extractJSONString(raw); s != "" {
		return s, false
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) == 0 {
		return "", false
	}
	allToolResults := true
	var parts []string
	for _, blk := range blocks {
		if blk.Type != "tool_result" {
			allToolResults = false
		}
		if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
			parts = append(parts, blk.Text)
		}
	}
	if allToolResults {
		return "", true
	}
	return strings.Join(parts, " "), false
}

func truncatePromptPreview(s string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	runes := []rune(cleaned)
	return string(runes[:maxRunes]) + "..."
}

func formatHookStatus(name, status, reason string, durationMs int64) string {
	return formatHookStatusWithExtra(name, status, reason, "", durationMs)
}

func formatHookStatusWithExtra(name, status, reason, extra string, durationMs int64) string {
	var details []string
	if reason != "" {
		details = append(details, reason)
	}
	if extra != "" {
		details = append(details, extra)
	}
	if durationMs > 0 {
		details = append(details, formatDurationBrief(durationMs))
	}
	out := name + " " + status
	if len(details) > 0 {
		out += " (" + strings.Join(details, ", ") + ")"
	}
	return out
}

func formatDurationBrief(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	secs := float64(ms) / 1000.0
	if secs < 60 {
		return fmt.Sprintf("%.1fs", secs)
	}
	mins := int(secs) / 60
	rem := int(secs) % 60
	return fmt.Sprintf("%dm %ds", mins, rem)
}

func formatTokenSummary(t viewTokens) string {
	parts := []string{fmt.Sprintf("in %s", formatCompactCount(t.Input))}
	if t.CacheWrite5m > 0 {
		parts = append(parts, fmt.Sprintf("cache-w5m %s", formatCompactCount(t.CacheWrite5m)))
	}
	if t.CacheWrite1h > 0 {
		parts = append(parts, fmt.Sprintf("cache-w1h %s", formatCompactCount(t.CacheWrite1h)))
	}
	if t.CacheRead > 0 {
		parts = append(parts, fmt.Sprintf("cache-r %s", formatCompactCount(t.CacheRead)))
	}
	parts = append(parts, fmt.Sprintf("out %s", formatCompactCount(t.Output)))
	return strings.Join(parts, ", ")
}

func formatCompactCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000.0)
	default:
		return fmt.Sprintf("%d", n)
	}
}
