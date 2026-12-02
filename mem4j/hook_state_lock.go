package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultStateLockMaxWait  = 2 * time.Second
	defaultStateLockStaleAge = 30 * time.Second
)

var stateLockMaxWait = defaultStateLockMaxWait

func withStateLock(statePath string, fn func() error) error {
	return withStateLockParams(statePath, stateLockMaxWait, defaultStateLockStaleAge, fn)
}

func withStateLockParams(statePath string, maxWait, staleAge time.Duration, fn func() error) error {
	if statePath == "" {
		return fn()
	}
	unlock, err := acquireStateLock(statePath, maxWait, staleAge)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func acquireStateLock(statePath string, maxWait, staleAge time.Duration) (func(), error) {
	lockPath := statePath + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, fmt.Errorf("create state lock dir: %w", err)
	}
	deadline := time.Now().Add(maxWait)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !errors.Is(err, os.ErrExist) && !errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("create state lock %s: %w", lockPath, err)
		}
		if removeStaleLock(lockPath, staleAge) {
			continue
		}
		if !time.Now().Before(deadline) {
			if errors.Is(err, os.ErrPermission) {
				return nil, fmt.Errorf("timed out waiting for state lock %s: %w", lockPath, err)
			}
			return nil, fmt.Errorf("timed out waiting for state lock %s", lockPath)
		}
		sleep := 10*time.Millisecond + time.Duration(rand.IntN(25))*time.Millisecond
		if rem := time.Until(deadline); rem < sleep {
			sleep = rem
		}
		if sleep > 0 {
			time.Sleep(sleep)
		}
	}
}

func removeStaleLock(lockPath string, staleAge time.Duration) bool {
	if staleAge <= 0 {
		return false
	}
	info, err := os.Stat(lockPath)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if time.Since(info.ModTime()) < staleAge {
		return false
	}
	return os.Remove(lockPath) == nil
}

func updateSessionState(statePath string, mutate func(*sessionState)) error {
	if statePath == "" {
		return nil
	}
	return withStateLock(statePath, func() error {
		st, err := loadSessionState(statePath)
		if err != nil {
			return err
		}
		mutate(&st)
		return saveSessionState(statePath, st)
	})
}

func appendUniqueStrings(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	seen := make(map[string]struct{}, len(dst)+len(src))
	out := make([]string, 0, len(dst)+len(src))
	for _, s := range dst {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range src {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func filterOutInjected(
	injectedKeys []string,
	reminders []Reminder,
	statements []Statement,
	events []Event,
) ([]Reminder, []Statement, []Event, []string, []string) {
	seen := make(map[string]struct{}, len(injectedKeys))
	for _, k := range injectedKeys {
		seen[k] = struct{}{}
	}
	var added, dropped []string
	keptR := filterKindByKey(reminders, "reminder:", func(r Reminder) string { return r.Key }, seen, &added, &dropped)
	keptS := filterKindByKey(statements, "statement:", func(s Statement) string { return s.Key }, seen, &added, &dropped)
	keptE := filterKindByKey(events, "event:", func(e Event) string { return e.Key }, seen, &added, &dropped)
	return keptR, keptS, keptE, added, dropped
}

func filterKindByKey[T any](items []T, prefix string, keyOf func(T) string, seen map[string]struct{}, added, dropped *[]string) []T {
	var kept []T
	for _, item := range items {
		tk := prefix + keyOf(item)
		if _, ok := seen[tk]; ok {
			*dropped = append(*dropped, tk)
			continue
		}
		seen[tk] = struct{}{}
		kept = append(kept, item)
		*added = append(*added, tk)
	}
	return kept
}

func pruneStaleStateFiles(dir, excludePath string, maxAge time.Duration, now time.Time) {
	if dir == "" {
		var err error
		dir, err = defaultStateDir()
		if err != nil {
			return
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cleanExclude := ""
	if excludePath != "" {
		cleanExclude = filepath.Clean(excludePath)
	}
	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		name := entry.Name()
		isStateJSON := strings.HasSuffix(name, ".json")
		isStateTmp := strings.HasPrefix(name, ".mem4j-state-") && strings.HasSuffix(name, ".tmp")
		if entry.IsDir() || (!isStateJSON && !isStateTmp) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		if cleanExclude != "" && filepath.Clean(fullPath) == cleanExclude {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		_ = os.Remove(fullPath)
	}
}
