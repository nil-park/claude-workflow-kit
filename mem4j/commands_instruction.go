package main

import (
	"context"
	"errors"
	"fmt"
	"io"
)

func parseInstructionRecall(args []string) (parsedCommand, error) {
	fs, cred := newFlagSet("instruction recall")
	statePath := fs.String("state", "", "session state file to merge active scopes into")
	var scopes scopeList
	fs.Var(&scopes, "scope", "active scope name, repeatable")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	if len(scopes) == 0 && *statePath == "" {
		return parsedCommand{}, errors.New("instruction recall requires at least one -scope or -state")
	}
	return parsedCommand{
		credPath: *cred,
		exec: func(ctx context.Context, s *store, stdout, stderr io.Writer) error {
			active := []string(scopes)
			if *statePath != "" {
				if err := withStateLock(*statePath, func() error {
					st, err := loadSessionState(*statePath)
					if err != nil {
						return err
					}
					active = mergeScopeSlices(st.Scopes, scopes)
					if len(active) == 0 {
						return errors.New("instruction recall: no scopes specified or stored in state")
					}
					st.Scopes = active
					return saveSessionState(*statePath, st)
				}); err != nil {
					return err
				}
			}
			candidates, err := s.fetchCandidates(ctx, active)
			if err != nil {
				return err
			}
			merged := Merge(candidates, active)
			if len(merged) == 0 {
				missing, err := s.missingScopes(ctx, active)
				if err != nil {
					return err
				}
				writeEmptyMergeNotice(stderr, missing)
				return nil
			}
			writeMerged(stdout, merged)
			return nil
		},
	}, nil
}

func parseInstructionCreate(args []string, stdin io.Reader) (parsedCommand, error) {
	fs, cred := newFlagSet("instruction create")
	key := fs.String("key", "", "unique instruction key")
	title := fs.String("title", "", "short instruction title")
	body := fs.String("body", "", "instruction body text")
	file := fs.String("file", "", "path to body file, or '-' for stdin")
	var scopes scopeList
	fs.Var(&scopes, "scope", "scope name, repeatable")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	k, t := normalizeText(*key), normalizeText(*title)
	if k == "" || t == "" || len(scopes) == 0 {
		return parsedCommand{}, errors.New("instruction create requires -key, -title, and at least one -scope")
	}
	text, provided, err := resolveTextInput(fs, "body", *body, *file, stdin)
	if err != nil {
		return parsedCommand{}, err
	}
	if !provided || text == "" {
		return parsedCommand{}, errors.New("instruction create requires a non-empty -body or -file")
	}
	return parsedCommand{
		credPath: *cred,
		exec: func(ctx context.Context, s *store, stdout, _ io.Writer) error {
			if err := s.createInstruction(ctx, k, t, text, scopes); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "created instruction %q\n", k)
			return nil
		},
	}, nil
}

func parseInstructionEdit(args []string, stdin io.Reader) (parsedCommand, error) {
	fs, cred := newFlagSet("instruction edit")
	key := fs.String("key", "", "instruction key")
	title := fs.String("title", "", "new instruction title")
	body := fs.String("body", "", "new instruction body text")
	file := fs.String("file", "", "path to new body file, or '-' for stdin")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	k := normalizeText(*key)
	if k == "" {
		return parsedCommand{}, errors.New("instruction edit requires -key")
	}
	var newTitle *string
	if flagProvided(fs, "title") {
		t := normalizeText(*title)
		if t == "" {
			return parsedCommand{}, errors.New("instruction edit: -title cannot be empty")
		}
		newTitle = &t
	}
	text, bodyProvided, err := resolveTextInput(fs, "body", *body, *file, stdin)
	if err != nil {
		return parsedCommand{}, err
	}
	var newBody *string
	if bodyProvided {
		if text == "" {
			return parsedCommand{}, errors.New("instruction edit: body cannot be empty")
		}
		newBody = &text
	}
	if newTitle == nil && newBody == nil {
		return parsedCommand{}, errors.New("instruction edit requires at least one of -title, -body, or -file")
	}
	return parsedCommand{
		credPath: *cred,
		exec: func(ctx context.Context, s *store, stdout, _ io.Writer) error {
			if err := s.editInstruction(ctx, k, newTitle, newBody); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "updated instruction %q\n", k)
			return nil
		},
	}, nil
}

func parseInstructionLink(args []string, link bool) (parsedCommand, error) {
	cmdName := "instruction unlink"
	if link {
		cmdName = "instruction link"
	}
	fs, cred := newFlagSet(cmdName)
	key := fs.String("key", "", "instruction key")
	scope := fs.String("scope", "", "scope name")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	k, sc := normalizeText(*key), normalizeText(*scope)
	if k == "" || sc == "" {
		return parsedCommand{}, fmt.Errorf("%s requires -key and -scope", cmdName)
	}
	return parsedCommand{
		credPath: *cred,
		exec: func(ctx context.Context, s *store, stdout, _ io.Writer) error {
			if link {
				if err := s.linkInstruction(ctx, k, sc); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "linked %q to %q\n", k, sc)
				return nil
			}
			if err := s.unlinkInstruction(ctx, k, sc); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "unlinked %q from %q\n", k, sc)
			return nil
		},
	}, nil
}

func parseInstructionDelete(args []string) (parsedCommand, error) {
	fs, cred := newFlagSet("instruction delete")
	key := fs.String("key", "", "instruction key")
	if err := parseFlags(fs, args); err != nil {
		return parsedCommand{}, err
	}
	k := normalizeText(*key)
	if k == "" {
		return parsedCommand{}, errors.New("instruction delete requires -key")
	}
	return parsedCommand{
		credPath: *cred,
		exec: func(ctx context.Context, s *store, stdout, _ io.Writer) error {
			if err := s.deleteInstruction(ctx, k); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "deleted instruction %q\n", k)
			return nil
		},
	}, nil
}
