package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

const (
	gatherLockFileName  = "mem4j-gather.lock"
	gatherRerunFileName = "mem4j-gather.rerun"
	gatherLockStaleAge  = claudecli.GatherTimeout + 2*time.Minute
)

type gatherTurnRecord struct {
	Kind      string   `json:"kind"`
	Timestamp string   `json:"ts"`
	Turn      int      `json:"turn"`
	UsedKeys  []string `json:"usedKeys,omitempty"`
	Changes   []string `json:"changes,omitempty"`
}

func gatherLockPathForState(statePath string) string {
	if statePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), gatherLockFileName)
}

func gatherRerunPathForState(statePath string) string {
	if statePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), gatherRerunFileName)
}

func tryAcquireGatherLock(statePath string, staleAge time.Duration) (func(), bool, error) {
	lockPath := gatherLockPathForState(statePath)
	if lockPath == "" {
		return func() {}, true, nil
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, false, fmt.Errorf("create gather lock dir: %w", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, true, nil
		}
		if !errors.Is(err, os.ErrExist) && !errors.Is(err, os.ErrPermission) {
			return nil, false, fmt.Errorf("create gather lock %s: %w", lockPath, err)
		}
		if attempt == 0 && removeStaleLock(lockPath, staleAge) {
			continue
		}
		return nil, false, nil
	}
	return nil, false, nil
}

func touchGatherLock(statePath string) {
	lockPath := gatherLockPathForState(statePath)
	if lockPath == "" {
		return
	}
	now := time.Now()
	_ = os.Chtimes(lockPath, now, now)
}

func setGatherRerunMark(statePath string) error {
	markPath := gatherRerunPathForState(statePath)
	if markPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(markPath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(markPath, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func hasGatherRerunMark(statePath string) bool {
	markPath := gatherRerunPathForState(statePath)
	if markPath == "" {
		return false
	}
	_, err := os.Stat(markPath)
	return err == nil
}

func consumeGatherRerunMark(statePath string) bool {
	markPath := gatherRerunPathForState(statePath)
	if markPath == "" {
		return false
	}
	return os.Remove(markPath) == nil
}

// loadTurnsAfter returns turns with number > lastGatheredTurn from a session
// turn-record JSONL file, keeping the last turn line per turn number.
func loadTurnsAfter(turnsPath string, lastGatheredTurn int) ([]turnRecord, error) {
	if turnsPath == "" {
		return nil, nil
	}
	f, err := os.Open(turnsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	byTurn := make(map[int]turnRecord)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw struct {
			Kind string `json:"kind"`
			turnRecord
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		if raw.Kind != "" || raw.Turn <= lastGatheredTurn {
			continue
		}
		byTurn[raw.Turn] = raw.turnRecord
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	turnNums := make([]int, 0, len(byTurn))
	for n := range byTurn {
		turnNums = append(turnNums, n)
	}
	slices.Sort(turnNums)
	out := make([]turnRecord, 0, len(turnNums))
	for _, n := range turnNums {
		out = append(out, byTurn[n])
	}
	return out, nil
}

func appendGatherTurnRecords(turnsPath string, turns []turnRecord, report claudecli.GatherReport, now time.Time) error {
	if turnsPath == "" || len(turns) == 0 {
		return nil
	}
	usageByTurn := make(map[int][]string, len(report.Usage))
	for _, u := range report.Usage {
		usageByTurn[u.Turn] = u.UsedKeys
	}
	ts := now.UTC().Format(time.RFC3339)
	lastIdx := len(turns) - 1
	for i, t := range turns {
		var changes []string
		if i == lastIdx {
			changes = report.Changes
		}
		rec := gatherTurnRecord{
			Kind:      "gather",
			Timestamp: ts,
			Turn:      t.Turn,
			UsedKeys:  usageByTurn[t.Turn],
			Changes:   changes,
		}
		if err := appendJSONLFile(turnsPath, rec); err != nil {
			return err
		}
	}
	return nil
}

func advanceLastGatheredTurn(statePath string, maxTurn int) error {
	if statePath == "" || maxTurn <= 0 {
		return nil
	}
	return updateSessionState(statePath, func(cur *sessionState) {
		if maxTurn > cur.LastGatheredTurn {
			cur.LastGatheredTurn = maxTurn
		}
	})
}
