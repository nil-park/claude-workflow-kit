package main

import (
	"slices"
)

type viewCategoryRow struct {
	Category   string     `json:"category"`
	Label      string     `json:"label"`
	Tokens     viewTokens `json:"tokens"`
	CostUSD    *float64   `json:"costUsd"`
	LatencyP50 *int64     `json:"latencyP50Ms"`
	LatencyP90 *int64     `json:"latencyP90Ms"`
}

type viewSummary struct {
	Rows                []viewCategoryRow `json:"rows"`
	BackgroundMainRatio *float64          `json:"backgroundMainRatio"`
}

type viewTurnGroup struct {
	Turn      int        `json:"turn"`
	Timestamp string     `json:"timestamp"`
	Text      string     `json:"text"`
	Kind      string     `json:"kind"`
	Items     []viewItem `json:"items"`
}

type viewSnapshot struct {
	SessionID      string          `json:"sessionId"`
	CWD            string          `json:"cwd"`
	Model          string          `json:"model"`
	StartedAt      string          `json:"startedAt"`
	LastAt         string          `json:"lastAt"`
	NewerSessionID string          `json:"newerSessionId,omitempty"`
	Summary        viewSummary     `json:"summary"`
	Turns          []viewTurnGroup `json:"turns"`
}

// mergeMainItems combines all Category=="main" items in a turn into one item
// placed first, preserving the order of all other items.
func mergeMainItems(items []viewItem) []viewItem {
	var merged viewItem
	var sumTokens viewTokens
	var sumCost float64
	foundMain := false
	hasCost := false
	unknownCost := false
	rest := make([]viewItem, 0, len(items))

	for _, it := range items {
		if it.Category != "main" {
			rest = append(rest, it)
			continue
		}
		if !foundMain {
			merged = it
			merged.Count = 1
			foundMain = true
		} else if it.Timestamp > merged.Timestamp {
			merged.Timestamp = it.Timestamp
		}
		if it.Tokens != nil {
			sumTokens.add(*it.Tokens)
		}
		if it.CostUSD != nil {
			sumCost += *it.CostUSD
			hasCost = true
		} else if it.Tokens != nil && !it.Tokens.isZero() {
			unknownCost = true
		}
	}
	if !foundMain {
		return items
	}

	tok := sumTokens
	merged.Tokens = &tok
	merged.Message = formatTokenSummary(sumTokens)
	if hasCost && !unknownCost {
		c := sumCost
		merged.CostUSD = &c
	} else {
		merged.CostUSD = nil
	}

	out := make([]viewItem, 0, 1+len(rest))
	out = append(out, merged)
	out = append(out, rest...)
	return out
}

// collapsePostToolUse merges consecutive claude-post-tool-use entries with the
// same message into a single row with Count and mean DurationMs.
func collapsePostToolUse(items []viewItem) []viewItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]viewItem, 0, len(items))
	i := 0
	for i < len(items) {
		cur := items[i]
		if cur.Event != "claude-post-tool-use" {
			out = append(out, cur)
			i++
			continue
		}
		count := max(cur.Count, 1)
		totalDur := cur.DurationMs * int64(count)
		j := i + 1
		for j < len(items) && items[j].Event == "claude-post-tool-use" && items[j].Message == cur.Message {
			c := max(items[j].Count, 1)
			count += c
			totalDur += items[j].DurationMs * int64(c)
			j++
		}
		cur.Count = count
		cur.DurationMs = totalDur / int64(count)
		out = append(out, cur)
		i = j
	}
	return out
}

func computeSummary(items []viewItem) viewSummary {
	order := []struct {
		key   string
		label string
	}{
		{"main", "Main"},
		{"judge", "Judge"},
		{"augment", "Augment"},
		{"distill", "Distill"},
	}

	type acc struct {
		tokens      viewTokens
		cost        float64
		hasCost     bool
		unknownCost bool
		latencies   []int64
	}
	byCat := make(map[string]*acc, len(order))
	for _, c := range order {
		byCat[c.key] = &acc{}
	}

	for _, it := range items {
		a, ok := byCat[it.Category]
		if !ok {
			continue
		}
		if it.Tokens != nil {
			a.tokens.add(*it.Tokens)
		}
		if it.CostUSD != nil {
			a.cost += *it.CostUSD
			a.hasCost = true
		} else if it.Tokens != nil && !it.Tokens.isZero() {
			a.unknownCost = true
		}
		if it.LatencyMs != nil {
			a.latencies = append(a.latencies, *it.LatencyMs)
		}
	}

	rows := make([]viewCategoryRow, 0, len(order)+1)
	var totalTokens viewTokens
	var totalCost float64
	totalHasCost := false
	totalUnknownCost := false

	for _, c := range order {
		a := byCat[c.key]
		totalTokens.add(a.tokens)
		var costPtr *float64
		if a.hasCost && !a.unknownCost {
			v := a.cost
			costPtr = &v
			totalCost += v
			totalHasCost = true
		} else if a.unknownCost {
			totalUnknownCost = true
		}
		rows = append(rows, viewCategoryRow{
			Category:   c.key,
			Label:      c.label,
			Tokens:     a.tokens,
			CostUSD:    costPtr,
			LatencyP50: percentileMs(a.latencies, 0.50),
			LatencyP90: percentileMs(a.latencies, 0.90),
		})
	}

	var totalCostPtr *float64
	if totalHasCost && !totalUnknownCost {
		v := totalCost
		totalCostPtr = &v
	}
	rows = append(rows, viewCategoryRow{
		Category: "total",
		Label:    "Total",
		Tokens:   totalTokens,
		CostUSD:  totalCostPtr,
	})

	var ratioPtr *float64
	mainAcc := byCat["main"]
	if mainAcc.hasCost && !mainAcc.unknownCost && mainAcc.cost > 0 {
		bgCost := 0.0
		bgUnknown := false
		for _, k := range []string{"judge", "augment", "distill"} {
			if byCat[k].unknownCost {
				bgUnknown = true
				break
			}
			bgCost += byCat[k].cost
		}
		if !bgUnknown {
			r := (bgCost / mainAcc.cost) * 100.0
			ratioPtr = &r
		}
	}

	return viewSummary{
		Rows:                rows,
		BackgroundMainRatio: ratioPtr,
	}
}

func buildSnapshot(b *viewStateBuilder, sessionID, newerSessionID string) viewSnapshot {
	linkedItems := linkInjectAttachments(b.items, b.attachments, b.userPromptActiveTurns, b.nextSeq)
	itemsByTurn := make(map[int][]viewItem)
	maxTurn := len(b.prompts)
	for _, it := range linkedItems {
		t := it.Turn
		if t < 0 {
			t = 0
		}
		if t > maxTurn {
			maxTurn = t
		}
		itemsByTurn[t] = append(itemsByTurn[t], it)
	}

	promptByTurn := make(map[int]viewPrompt, len(b.prompts))
	for _, p := range b.prompts {
		promptByTurn[p.Turn] = p
	}

	turns := make([]viewTurnGroup, 0, maxTurn+1)
	for t := maxTurn; t >= 0; t-- {
		p, hasPrompt := promptByTurn[t]
		rawItems := itemsByTurn[t]
		if !hasPrompt && len(rawItems) == 0 {
			continue
		}
		sorted := slices.Clone(rawItems)
		slices.SortStableFunc(sorted, func(a, b viewItem) int {
			if a.Timestamp != b.Timestamp {
				if a.Timestamp > b.Timestamp {
					return -1
				}
				return 1
			}
			if a.Seq > b.Seq {
				return -1
			}
			if a.Seq < b.Seq {
				return 1
			}
			return 0
		})
		merged := mergeMainItems(sorted)
		collapsed := collapsePostToolUse(merged)
		group := viewTurnGroup{
			Turn:  t,
			Items: collapsed,
		}
		if hasPrompt {
			group.Timestamp = p.Timestamp
			group.Text = p.Text
			group.Kind = p.Kind
		} else if len(collapsed) > 0 {
			group.Timestamp = collapsed[len(collapsed)-1].Timestamp
		}
		turns = append(turns, group)
	}

	return viewSnapshot{
		SessionID:      sessionID,
		CWD:            b.cwd,
		Model:          b.model,
		StartedAt:      b.startedAt,
		LastAt:         b.lastAt,
		NewerSessionID: newerSessionID,
		Summary:        computeSummary(b.items),
		Turns:          turns,
	}
}
