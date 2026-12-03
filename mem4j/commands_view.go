package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func parseViewCommand(args []string) (parsedCommand, error) {
	fs := flag.NewFlagSet("view", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sessionID := fs.String("session", "", "Claude Code session ID (defaults to latest session in current directory)")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	sid := *sessionID
	return parsedCommand{
		execNoStore: func(stdout, stderr io.Writer) error {
			return runViewCommand(sid, stdout, stderr)
		},
	}, nil
}

func runViewCommand(sessionID string, stdout, stderr io.Writer) error {
	projectsRoot, err := defaultClaudeProjectsDir()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}

	var resolved resolvedViewSession
	if sessionID != "" {
		resolved, err = findSessionByID(projectsRoot, cwd, sessionID)
		if err != nil {
			return err
		}
	} else {
		resolved, err = findLatestSessionInDir(projectsRoot, cwd)
		if err != nil {
			return err
		}
	}

	hookLogPath, _, err := resolveHookLogPath("", resolved.SessionID)
	if err != nil {
		return err
	}
	resolved.HookLogPath = hookLogPath

	vs := newViewServer(resolved)
	vs.pollOnce()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen on 127.0.0.1:0: %w", err)
	}
	defer ln.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go vs.runPoller(ctx, time.Second)

	srv := &http.Server{
		Handler:           vs.handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	fmt.Fprintf(stdout, "http://%s\n", ln.Addr().String())
	if stderr != nil {
		fmt.Fprintf(stderr, "mem4j view: session %s\n", resolved.SessionID)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
