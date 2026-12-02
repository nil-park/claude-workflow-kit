package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const asyncRecallFileName = "mem4j-async-recall.json"

type asyncRecallResult struct {
	Turn       int         `json:"turn"`
	Query      string      `json:"query"`
	Reminders  []Reminder  `json:"reminders,omitempty"`
	Statements []Statement `json:"statements,omitempty"`
	Events     []Event     `json:"events,omitempty"`
}

func asyncRecallPathForState(statePath string) string {
	if statePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), asyncRecallFileName)
}

func saveAsyncRecallResult(path string, res asyncRecallResult) error {
	return writeJSONFileAtomic(path, ".mem4j-async-recall-*.tmp", res)
}

func loadAsyncRecallResult(path string) (asyncRecallResult, bool, error) {
	if path == "" {
		return asyncRecallResult{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return asyncRecallResult{}, false, nil
		}
		return asyncRecallResult{}, false, err
	}
	var res asyncRecallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return asyncRecallResult{}, false, err
	}
	return res, true, nil
}

func removeAsyncRecallResult(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

type asyncDeliveryPlan struct {
	stale   bool
	scopes  []string
	keptR   []Reminder
	keptS   []Statement
	keptE   []Event
	added   []string
	dropped []string
}

func planAsyncDelivery(res asyncRecallResult, st sessionState) asyncDeliveryPlan {
	if res.Turn != st.Turn.Index {
		return asyncDeliveryPlan{stale: true}
	}
	keptR, keptS, keptE, added, dropped := filterOutInjected(st.InjectedKeys, res.Reminders, res.Statements, res.Events)
	return asyncDeliveryPlan{
		scopes:  st.Scopes,
		keptR:   keptR,
		keptS:   keptS,
		keptE:   keptE,
		added:   added,
		dropped: dropped,
	}
}

func loadAndPlanAsyncDelivery(resultPath, statePath string) (asyncRecallResult, sessionState, asyncDeliveryPlan, bool, error) {
	res, found, err := loadAsyncRecallResult(resultPath)
	if err != nil || !found {
		return asyncRecallResult{}, sessionState{}, asyncDeliveryPlan{}, false, err
	}
	st, err := loadSessionState(statePath)
	if err != nil {
		return asyncRecallResult{}, sessionState{}, asyncDeliveryPlan{}, false, err
	}
	return res, st, planAsyncDelivery(res, st), true, nil
}

func deliverAsyncRecall(statePath string, entry *hookLogEntry, stdout, stderr io.Writer) bool {
	resultPath := asyncRecallPathForState(statePath)
	if resultPath == "" {
		return false
	}
	if _, err := os.Stat(resultPath); err != nil {
		return false
	}

	var (
		res   asyncRecallResult
		plan  asyncDeliveryPlan
		found bool
	)
	lockErr := withStateLock(statePath, func() error {
		var st sessionState
		var err error
		res, st, plan, found, err = loadAndPlanAsyncDelivery(resultPath, statePath)
		if err != nil || !found {
			return err
		}
		if !plan.stale {
			st.InjectedKeys = appendUniqueStrings(st.InjectedKeys, plan.added)
			st.Turn.InjectedKeys = appendUniqueStrings(st.Turn.InjectedKeys, plan.added)
			st.Turn.InjectedItems = append(st.Turn.InjectedItems, injectedItemsForItems(plan.keptR, plan.keptS, plan.keptE)...)
			if err := saveSessionState(statePath, st); err != nil {
				return err
			}
		}
		removeAsyncRecallResult(resultPath)
		return nil
	})
	if lockErr != nil {
		appendEntryError(entry, lockErr)
		fmt.Fprintln(stderr, "mem4j hook:", lockErr)
		var err error
		res, _, plan, found, err = loadAndPlanAsyncDelivery(resultPath, statePath)
		if err != nil || !found {
			return false
		}
		removeAsyncRecallResult(resultPath)
	}
	if !found {
		return false
	}
	if plan.stale {
		entry.Reason = "stale_async_recall"
		return true
	}

	recordPromptMatches(entry, res.Reminders, res.Statements, res.Events)
	entry.DroppedKeys = plan.dropped
	out := formatAsyncPromptContext(plan.scopes, res.Query, plan.keptR, plan.keptS, plan.keptE)
	if err := writeClaudeHookOutput(stdout, "PostToolUse", out); err != nil {
		entry.Status = "error"
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
	}
	return true
}
