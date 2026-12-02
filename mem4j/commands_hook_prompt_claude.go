package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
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
	entry.Turn = st.Turn.Index
	removeAsyncRecallResult(asyncRecallPathForState(statePath))

	if isPeerPrompt(in.prompt) {
		entry.Status = "skipped"
		entry.Reason = "peer_prompt"
		return
	}

	notifs, notifErr := consumeNotifications(notificationPathForState(statePath))
	if notifErr != nil {
		entry.Status = "error"
		appendEntryError(entry, notifErr)
		fmt.Fprintln(stderr, "mem4j hook:", notifErr)
	}
	pending, pendingErr := consumePendingInstructions(pendingInstructionPathForState(statePath))
	if pendingErr != nil {
		entry.Status = "error"
		appendEntryError(entry, pendingErr)
		fmt.Fprintln(stderr, "mem4j hook:", pendingErr)
	}
	notifBlock := prependNotificationBlock(formatNotificationBlock(notifs), formatPendingInstructionBlock(pending))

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

	cfg, activeScopes := resolvePromptConfigAndScopes(opts.configPath, st.Scopes, in.workDirs, entry, stderr)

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

	newR, newS, newE, _, dupDropped := filterOutInjected(st.InjectedKeys, reminders, statements, events)
	entry.DroppedKeys = dupDropped

	outcome, judgeErr := runJudgeFilter(context.Background(), in.prompt, activeScopes, newS, newE, claudecli.RunJudge)
	entry.JudgeMs = outcome.judgeMs
	entry.JudgeModel = claudecli.JudgeModel
	entry.JudgeTokens = tokenUsageFromCLI(outcome.metrics.Tokens)
	entry.JudgeCostUSD = outcome.metrics.CostUSD
	entry.JudgeCandidates = outcome.candidateKeys
	entry.JudgeKept = outcome.keptKeys
	entry.JudgeDropped = outcome.droppedKeys
	entry.Rewrite = boolPtr(outcome.rewrite)
	if judgeErr != nil {
		appendEntryError(entry, judgeErr)
		fmt.Fprintln(stderr, "mem4j hook:", judgeErr)
	}

	injectedKeys := typedKeysForItems(newR, outcome.keptStatements, outcome.keptEvents)
	injectedItems := injectedItemsForItems(newR, outcome.keptStatements, outcome.keptEvents)
	if len(injectedKeys) > 0 {
		if err := updateSessionState(statePath, func(cur *sessionState) {
			cur.InjectedKeys = appendUniqueStrings(cur.InjectedKeys, injectedKeys)
			cur.Turn.InjectedKeys = appendUniqueStrings(cur.Turn.InjectedKeys, injectedKeys)
			cur.Turn.InjectedItems = append(cur.Turn.InjectedItems, injectedItems...)
		}); err != nil {
			appendEntryError(entry, err)
			fmt.Fprintln(stderr, "mem4j hook:", err)
		}
	}

	if shouldStartRewriteWorker(cfg, outcome.rewrite) {
		launchRewriteWorker(opts, in, statePath, st, activeScopes, entry, stderr)
	}

	promptMsg := formatPromptContext(activeScopes, newR, outcome.keptStatements, outcome.keptEvents)
	out := prependNotificationBlock(notifBlock, promptMsg)
	if err := writeClaudeHookOutput(stdout, "UserPromptSubmit", out); err != nil {
		entry.Status = "error"
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
	}
}

func isPeerPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	return strings.HasPrefix(trimmed, "<cross-session-message ") &&
		strings.HasSuffix(trimmed, "</cross-session-message>")
}

func shouldStartRewriteWorker(cfg hookConfig, judgeRewrite bool) bool {
	return cfg.forkWorkersEnabled() && judgeRewrite
}

func launchRewriteWorker(opts hookOptions, in promptHookInput, statePath string, st sessionState, activeScopes []string, entry *hookLogEntry, stderr io.Writer) {
	mainModel := resolveMainModelAlias(in.transcriptPath, st.Model)
	if mainModel == "" || in.sessionID == "" || statePath == "" {
		return
	}
	jobPath := rewriteJobPathForState(statePath, st.Turn.Index)
	job := rewriteJob{
		SessionID:      in.sessionID,
		StatePath:      statePath,
		TranscriptPath: in.transcriptPath,
		Prompt:         in.prompt,
		TurnIndex:      st.Turn.Index,
		MainModel:      mainModel,
		ActiveScopes:   activeScopes,
		LogPath:        opts.logPath,
		StateDir:       opts.stateDir,
		ConfigPath:     opts.configPath,
		CredPath:       opts.credPath,
		GCPCredPath:    opts.gcpCredPath,
		Threshold:      opts.threshold,
		Limit:          opts.limit,
	}
	if err := saveRewriteJob(jobPath, job); err != nil {
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		return
	}
	if err := startDetachedRewriteWorker(jobPath); err != nil {
		_ = os.Remove(jobPath)
		appendEntryError(entry, err)
		fmt.Fprintln(stderr, "mem4j hook:", err)
		return
	}
	entry.WorkerStarted = true
}
