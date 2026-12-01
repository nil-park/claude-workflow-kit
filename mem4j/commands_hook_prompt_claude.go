package main

import (
	"context"
	"fmt"
	"io"
)

func runClaudePromptHook(opts hookOptions, in promptHookInput, statePath string, entry *hookLogEntry, stdout, stderr io.Writer) {
	var st sessionState
	if err := updateSessionState(statePath, func(cur *sessionState) {
		cur.Turn = turnState{
			Index:  cur.Turn.Index + 1,
			Prompt: in.prompt,
		}
		st = *cur
	}); err != nil {
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		st, _ = loadSessionState(statePath)
	}

	notifs, notifErr := consumeNotifications(notificationPathForState(statePath))
	if notifErr != nil {
		entry.Status = "error"
		appendEntryError(entry, notifErr)
		fmt.Fprintln(stderr, "mem4j hook:", notifErr)
	}
	notifBlock := formatNotificationBlock(notifs)

	if !shouldRecallPrompt(in.prompt) {
		if notifBlock == "" {
			entry.Status = "skipped"
			entry.Reason = "short_prompt"
			return
		}
		if err := writeClaudeHookOutput(stdout, "UserPromptSubmit", notifBlock); err != nil {
			entry.Status = "error"
			appendEntryError(entry, err)
			fmt.Fprintln(stderr, "mem4j hook:", err)
		}
		return
	}

	activeScopes := resolvePromptScopes(opts.configPath, st.Scopes, in.workDirs, entry, stderr)

	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	s, closeStore, err := openStore(ctx, opts.credPath)
	if err != nil {
		failOpenHook(false, entry, stdout, stderr, err)
		if notifBlock != "" {
			_ = writeClaudeHookOutput(stdout, "UserPromptSubmit", notifBlock)
		}
		return
	}
	defer closeStore()

	reminders, statements, events, err := recallPromptItems(ctx, s, opts, activeScopes, in.prompt)
	if err != nil {
		failOpenHook(false, entry, stdout, stderr, err)
		if notifBlock != "" {
			_ = writeClaudeHookOutput(stdout, "UserPromptSubmit", notifBlock)
		}
		return
	}
	recordPromptMatches(entry, reminders, statements, events)

	var keptR []Reminder
	var keptS []Statement
	var keptE []Event
	var dropped []string
	if err := updateSessionState(statePath, func(cur *sessionState) {
		var added []string
		keptR, keptS, keptE, added, dropped = filterOutInjected(cur.InjectedKeys, reminders, statements, events)
		cur.InjectedKeys = appendUniqueStrings(cur.InjectedKeys, added)
		cur.Turn.InjectedKeys = appendUniqueStrings(cur.Turn.InjectedKeys, added)
	}); err != nil {
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		keptR, keptS, keptE, _, dropped = filterOutInjected(st.InjectedKeys, reminders, statements, events)
	}
	entry.DroppedKeys = dropped

	promptMsg := formatPromptContext(activeScopes, keptR, keptS, keptE)
	out := prependNotificationBlock(notifBlock, promptMsg)
	if err := writeClaudeHookOutput(stdout, "UserPromptSubmit", out); err != nil {
		entry.Status = "error"
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
	}
}
