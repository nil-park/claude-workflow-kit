package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFilterOutInjected(t *testing.T) {
	r, s, e, added, dropped := filterOutInjected(
		[]string{"reminder:r1", "statement:s1"},
		[]Reminder{{Key: "r1"}, {Key: "r2"}},
		[]Statement{{Key: "s1"}, {Key: "s2"}},
		[]Event{{Key: "e1"}},
	)
	if len(r) != 1 || r[0].Key != "r2" || len(s) != 1 || s[0].Key != "s2" || len(e) != 1 || e[0].Key != "e1" {
		t.Fatalf("unexpected filtered items: r=%v s=%v e=%v", r, s, e)
	}
	if !slices.Equal(added, []string{"reminder:r2", "statement:s2", "event:e1"}) {
		t.Fatalf("added = %v", added)
	}
	if !slices.Equal(dropped, []string{"reminder:r1", "statement:s1"}) {
		t.Fatalf("dropped = %v", dropped)
	}
}

func TestSessionStartCompactResetsInjectedKeysAndSavesModel(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"scopes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	statePath, err := resolveSessionStatePath(false, "", "s1", stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSessionState(statePath, sessionState{
		Scopes:       []string{},
		Model:        "claude-sonnet-4",
		InjectedKeys: []string{"reminder:r1", "statement:s1"},
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := run(
		[]string{"hook", "claude-session-start", "-config", cfgPath, "-state-dir", stateDir, "-log", filepath.Join(dir, "hook.log")},
		strings.NewReader(`{"session_id":"s1","source":"compact","model":"claude-opus-5"}`),
		&stdout, &stderr,
	); err != nil {
		t.Fatalf("claude-session-start failed: %v", err)
	}

	got, err := loadSessionState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "claude-opus-5" {
		t.Fatalf("model = %q, want claude-opus-5", got.Model)
	}
	if len(got.InjectedKeys) != 0 {
		t.Fatalf("expected InjectedKeys cleared on compact, got %v", got.InjectedKeys)
	}
}

func TestStateLockContentionAndStaleRemoval(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "mem4j-state.json")

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "statement:k" + string(rune('0'+idx))
			errs <- updateSessionState(statePath, func(st *sessionState) {
				st.InjectedKeys = appendUniqueStrings(st.InjectedKeys, []string{key})
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent update failed: %v", err)
		}
	}
	st, err := loadSessionState(statePath)
	if err != nil || len(st.InjectedKeys) != 8 {
		t.Fatalf("expected 8 keys after concurrent updates, got %v (err=%v)", st.InjectedKeys, err)
	}

	lockPath := statePath + ".lock"
	if err := os.WriteFile(lockPath, []byte("99999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := acquireStateLock(statePath, 40*time.Millisecond, time.Hour); err == nil {
		t.Fatal("expected active lock to time out")
	}
	staleTime := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(lockPath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireStateLock(statePath, 200*time.Millisecond, time.Minute)
	if err != nil {
		t.Fatalf("expected stale lock to be removed: %v", err)
	}
	unlock()
}
