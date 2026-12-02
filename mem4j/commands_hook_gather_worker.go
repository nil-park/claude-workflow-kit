package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

type gatherGateFunc func(ctx context.Context, prompt, lastAssistantMsg string, injected []claudecli.InjectedMemory) (bool, claudecli.CallMetrics, error)
type gatherRunFunc func(ctx context.Context, sessionID, model string, turns []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error)

func parseGatherWorkerHook(args []string) (parsedCommand, error) {
	if len(args) != 1 || args[0] == "" {
		return parsedCommand{}, errors.New("usage: mem4j hook claude-gather-worker <job-file>")
	}
	jobPath := args[0]
	return parsedCommand{
		execNoStore: func(_, stderr io.Writer) error {
			runGatherWorkerHook(jobPath, stderr)
			return nil
		},
	}, nil
}

func runGatherWorkerHook(jobPath string, stderr io.Writer) {
	start := time.Now()
	entry := hookLogEntry{Event: "claude-gather-worker", Status: "ok"}
	logPath := ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, entry)
	}()

	job, err := loadGatherJob(jobPath)
	_ = os.Remove(jobPath)
	if err != nil {
		logWorkerError(&entry, stderr, fmt.Errorf("load gather job: %w", err))
		return
	}
	logPath = job.LogPath
	entry.Trigger = job.Trigger

	runGatherWorker(context.Background(), job, claudecli.RunGatherGate, claudecli.RunGather, gatherLockStaleAge, &entry, stderr)
}

func runGatherWorker(
	ctx context.Context,
	job gatherJob,
	gateFn gatherGateFunc,
	gatherFn gatherRunFunc,
	staleAge time.Duration,
	entry *hookLogEntry,
	stderr io.Writer,
) {
	if !checkWorkerSwitches(job.ConfigPath, entry) {
		return
	}
	if job.Trigger == "stop" {
		gateStart := time.Now()
		approved, gateMetrics, err := gateFn(ctx, job.Prompt, job.LastAssistantMessage, toClaudeInjected(job.InjectedItems))
		entry.GateMs = time.Since(gateStart).Milliseconds()
		entry.GateTokens = tokenUsageFromCLI(gateMetrics.Tokens)
		entry.GateCostUSD = gateMetrics.CostUSD
		if err != nil {
			logWorkerError(entry, stderr, err)
			return
		}
		entry.Gate = boolPtr(approved)
		if !approved {
			entry.Status = "skipped"
			entry.Reason = "gate_rejected"
			return
		}
	}

	if job.Trigger == "pre-compact" {
		if _, err := executeGatherPass(ctx, job, gatherFn, entry); err != nil {
			logWorkerError(entry, stderr, err)
		}
		return
	}

	unlock, acquired, err := tryAcquireGatherLock(job.StatePath, staleAge)
	if err != nil {
		logWorkerError(entry, stderr, err)
		return
	}
	if !acquired {
		if err := setGatherRerunMark(job.StatePath); err != nil {
			logWorkerError(entry, stderr, err)
			return
		}
		entry.Queued = true
		entry.Status = "skipped"
		entry.Reason = "queued"
		return
	}

	for {
		for {
			touchGatherLock(job.StatePath)
			if _, err := executeGatherPass(ctx, job, gatherFn, entry); err != nil {
				unlock()
				logWorkerError(entry, stderr, err)
				return
			}
			if !consumeGatherRerunMark(job.StatePath) {
				break
			}
		}
		unlock()
		if !hasGatherRerunMark(job.StatePath) {
			return
		}
		unlock, acquired, err = tryAcquireGatherLock(job.StatePath, staleAge)
		if err != nil {
			logWorkerError(entry, stderr, err)
			return
		}
		if !acquired {
			return
		}
		if !consumeGatherRerunMark(job.StatePath) {
			unlock()
			return
		}
	}
}

func executeGatherPass(ctx context.Context, job gatherJob, gatherFn gatherRunFunc, entry *hookLogEntry) (bool, error) {
	st, err := loadSessionState(job.StatePath)
	if err != nil {
		return false, err
	}
	turnsPath, err := resolveTurnRecordPath(job.SessionID, job.TurnsDir)
	if err != nil {
		return false, err
	}
	turns, err := loadTurnsAfter(turnsPath, st.LastGatheredTurn)
	if err != nil {
		return false, err
	}
	if len(turns) == 0 {
		if entry.TurnRange == "" {
			entry.Status = "skipped"
			entry.Reason = "no_turns"
		}
		return false, nil
	}

	inputs := make([]claudecli.GatherTurnInput, 0, len(turns))
	for _, t := range turns {
		inputs = append(inputs, claudecli.GatherTurnInput{
			Turn:         t.Turn,
			Prompt:       t.Prompt,
			InjectedKeys: t.InjectedKeys,
		})
	}
	gatherStart := time.Now()
	report, gatherMetrics, err := gatherFn(ctx, job.SessionID, job.ModelAlias, inputs)
	entry.GatherMs += time.Since(gatherStart).Milliseconds()
	addTokenUsage(&entry.GatherTokens, gatherMetrics.Tokens)
	if err != nil {
		return false, err
	}

	now := time.Now()
	afterState, _ := loadSessionState(job.StatePath)
	if !afterState.SessionEnded {
		notifPath := notificationPathForState(job.StatePath)
		for _, line := range report.Changes {
			if err := appendNotification(notifPath, line, now); err != nil {
				return false, err
			}
		}
		pendingPath := pendingInstructionPathForState(job.StatePath)
		for _, prop := range report.InstructionProposals {
			if err := appendPendingInstruction(pendingPath, prop, now); err != nil {
				return false, err
			}
		}
	}
	if err := appendGatherTurnRecords(turnsPath, turns, report, now); err != nil {
		return false, err
	}
	maxTurn := turns[len(turns)-1].Turn
	if err := advanceLastGatheredTurn(job.StatePath, maxTurn); err != nil {
		return false, err
	}

	entry.TurnRange = updateTurnRange(entry.TurnRange, turns[0].Turn, maxTurn)
	entry.ChangeCount += len(report.Changes)
	entry.ProposalCount += len(report.InstructionProposals)
	return true, nil
}
