package main

import (
	"context"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

type judgeFunc func(ctx context.Context, prompt string, activeScopes []string, candidates []claudecli.JudgeCandidate) (claudecli.JudgeResult, claudecli.CallMetrics, error)

type judgeOutcome struct {
	keptStatements []Statement
	keptEvents     []Event
	candidateKeys  []string
	keptKeys       []string
	droppedKeys    []string
	rewrite        bool
	judgeMs        int64
	metrics        claudecli.CallMetrics
}

func buildJudgeCandidates(statements []Statement, events []Event) ([]claudecli.JudgeCandidate, []string) {
	total := len(statements) + len(events)
	candidates := make([]claudecli.JudgeCandidate, 0, total)
	keys := make([]string, 0, total)
	num := 1
	for _, s := range statements {
		candidates = append(candidates, claudecli.JudgeCandidate{
			Number:   num,
			Kind:     "statement",
			Title:    s.Title,
			Entities: s.Entities,
			Body:     s.Body,
		})
		keys = append(keys, "statement:"+s.Key)
		num++
	}
	for _, e := range events {
		candidates = append(candidates, claudecli.JudgeCandidate{
			Number:     num,
			Kind:       "event",
			Title:      e.Title,
			Entities:   e.Entities,
			OccurredAt: e.OccurredAt,
			Body:       e.Body,
		})
		keys = append(keys, "event:"+e.Key)
		num++
	}
	return candidates, keys
}

func applyJudgeKeep(statements []Statement, events []Event, keep []int) ([]Statement, []Event, []string, []string) {
	total := len(statements) + len(events)
	keepSet := make(map[int]struct{}, len(keep))
	for _, n := range keep {
		if n >= 1 && n <= total {
			keepSet[n] = struct{}{}
		}
	}

	var keptS []Statement
	var keptE []Event
	var keptKeys, droppedKeys []string
	num := 1
	for _, s := range statements {
		tk := "statement:" + s.Key
		if _, ok := keepSet[num]; ok {
			keptS = append(keptS, s)
			keptKeys = append(keptKeys, tk)
		} else {
			droppedKeys = append(droppedKeys, tk)
		}
		num++
	}
	for _, e := range events {
		tk := "event:" + e.Key
		if _, ok := keepSet[num]; ok {
			keptE = append(keptE, e)
			keptKeys = append(keptKeys, tk)
		} else {
			droppedKeys = append(droppedKeys, tk)
		}
		num++
	}
	return keptS, keptE, keptKeys, droppedKeys
}

// runJudgeFilter filters Statement and Event candidates via judgeFn. On any
// error it fails open: all candidates are kept and rewrite stays false.
func runJudgeFilter(
	ctx context.Context,
	prompt string,
	activeScopes []string,
	statements []Statement,
	events []Event,
	judgeFn judgeFunc,
) (judgeOutcome, error) {
	candidates, candidateKeys := buildJudgeCandidates(statements, events)
	start := time.Now()
	res, metrics, err := judgeFn(ctx, prompt, activeScopes, candidates)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return judgeOutcome{
			keptStatements: statements,
			keptEvents:     events,
			candidateKeys:  candidateKeys,
			keptKeys:       candidateKeys,
			rewrite:        false,
			judgeMs:        elapsed,
			metrics:        metrics,
		}, err
	}
	keptS, keptE, keptKeys, droppedKeys := applyJudgeKeep(statements, events, res.Keep)
	return judgeOutcome{
		keptStatements: keptS,
		keptEvents:     keptE,
		candidateKeys:  candidateKeys,
		keptKeys:       keptKeys,
		droppedKeys:    droppedKeys,
		rewrite:        res.Rewrite,
		judgeMs:        elapsed,
		metrics:        metrics,
	}, nil
}

func typedKeysForItems(reminders []Reminder, statements []Statement, events []Event) []string {
	keys := make([]string, 0, len(reminders)+len(statements)+len(events))
	for _, r := range reminders {
		keys = append(keys, "reminder:"+r.Key)
	}
	for _, s := range statements {
		keys = append(keys, "statement:"+s.Key)
	}
	for _, e := range events {
		keys = append(keys, "event:"+e.Key)
	}
	return keys
}

func injectedItemsForItems(reminders []Reminder, statements []Statement, events []Event) []injectedItem {
	items := make([]injectedItem, 0, len(reminders)+len(statements)+len(events))
	for _, r := range reminders {
		items = append(items, injectedItem{Kind: "reminder", Title: r.Title, Body: r.Body})
	}
	for _, s := range statements {
		items = append(items, injectedItem{Kind: "statement", Title: s.Title, Body: s.Body})
	}
	for _, e := range events {
		items = append(items, injectedItem{Kind: "event", Title: e.Title, Body: e.Body})
	}
	return items
}

func boolPtr(v bool) *bool {
	return &v
}
