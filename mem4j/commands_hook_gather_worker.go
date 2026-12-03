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

type gatherRunFunc func(ctx context.Context, sessionID, model string, turns []claudecli.GatherTurnInput) (claudecli.GatherReport, claudecli.CallMetrics, error)

func parseGatherWorkerHook(args []string) (parsedCommand, error) {
	if len(args) != 1 || args[0] == "" {
		return parsedCommand{}, errors.New("usage: mem4j hook claude-distill-worker <job-file>")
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
	entry := hookLogEntry{Event: "claude-distill-worker", Status: "ok"}
	logPath, sessionID := "", ""
	defer func() {
		entry.DurationMs = time.Since(start).Milliseconds()
		appendHookLog(logPath, sessionID, entry)
	}()

	job, err := loadGatherJob(jobPath)
	_ = os.Remove(jobPath)
	if err != nil {
		logWorkerError(&entry, stderr, fmt.Errorf("load gather job: %w", err))
		return
	}
	logPath, sessionID = job.LogPath, job.SessionID
	entry.Trigger = job.Trigger

	runGatherWorker(context.Background(), job, claudecli.RunGather, &entry, stderr)
}

func runGatherWorker(
	ctx context.Context,
	job gatherJob,
	gatherFn gatherRunFunc,
	entry *hookLogEntry,
	stderr io.Writer,
) {
	entry.Turn = job.TurnIndex
	if !checkWorkerSwitches(job.ConfigPath, entry) {
		return
	}

	if job.Trigger == "pre-compact" {
		if _, err := executeGatherPass(ctx, job, gatherFn, entry); err != nil {
			logWorkerError(entry, stderr, err)
		}
		return
	}

	unlock, acquired, err := tryAcquireGatherLock(job.StatePath)
	if err != nil {
		logWorkerError(entry, stderr, err)
		return
	}
	if !acquired {
		if err := setGatherRerunMark(job.StatePath); err != nil {
			logWorkerError(entry, stderr, err)
			return
		}
		appendGatherRerunLog(job, "set")
		entry.Queued = true
		entry.Status = "skipped"
		entry.Reason = "queued"
		return
	}

	for {
		for {
			if _, err := executeGatherPass(ctx, job, gatherFn, entry); err != nil {
				unlock()
				logWorkerError(entry, stderr, err)
				return
			}
			if !consumeGatherRerunMark(job.StatePath) {
				break
			}
			appendGatherRerunLog(job, "consumed")
		}
		unlock()
		if !hasGatherRerunMark(job.StatePath) {
			return
		}
		unlock, acquired, err = tryAcquireGatherLock(job.StatePath)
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
		appendGatherRerunLog(job, "consumed")
	}
}

func appendGatherRerunLog(job gatherJob, status string) {
	appendHookLog(job.LogPath, job.SessionID, hookLogEntry{
		Event:   "claude-distill-rerun",
		Turn:    job.TurnIndex,
		Status:  status,
		Trigger: job.Trigger,
	})
}
