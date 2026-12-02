package main

import (
	"context"
	"time"

	"github.com/nil-park/claude-workflow-kit/mem4j/internal/claudecli"
)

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
	entry.GatherModel = job.ModelAlias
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
