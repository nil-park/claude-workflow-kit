package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type GatherTurnInput struct {
	Turn         int
	Prompt       string
	InjectedKeys []string
}

type InstructionProposal struct {
	Scopes []string `json:"scopes"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Reason string   `json:"reason"`
}

type TurnUsage struct {
	Turn     int      `json:"turn"`
	UsedKeys []string `json:"usedKeys"`
}

type GatherReport struct {
	Changes              []string              `json:"changes"`
	InstructionProposals []InstructionProposal `json:"instructionProposals"`
	Usage                []TurnUsage           `json:"usage"`
}

func GatherArgs(sessionID, model string) []string {
	return []string{
		"-p",
		"--resume", sessionID,
		"--fork-session",
		"--model", model,
		"--no-session-persistence",
		"--settings", DisableAllHooksSettings,
		"--tools", "Bash",
		"--allowedTools", "Bash(mem4j *)",
		"--permission-mode", "dontAsk",
		"--output-format", "json",
	}
}

func extractLastJSONObject(text string) ([]byte, error) {
	var last []byte
	for i := 0; i < len(text); {
		idx := strings.IndexByte(text[i:], '{')
		if idx < 0 {
			break
		}
		start := i + idx
		dec := json.NewDecoder(strings.NewReader(text[start:]))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == nil && len(raw) > 0 && raw[0] == '{' {
			last = bytes.TrimSpace(raw)
			if offset := int(dec.InputOffset()); offset > 0 {
				i = start + offset
				continue
			}
		}
		i = start + 1
	}
	if len(last) == 0 {
		return nil, errors.New("claude gather output missing JSON object")
	}
	return last, nil
}

func ParseGatherOutput(raw []byte) (GatherReport, CallMetrics, error) {
	var env cliEnvelope
	if err := json.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return GatherReport{}, CallMetrics{}, fmt.Errorf("parse claude gather envelope: %w", err)
	}
	metrics := env.metrics()
	if env.IsError {
		return GatherReport{}, metrics, fmt.Errorf("claude gather returned error: %s", strings.TrimSpace(env.Result))
	}
	payload, err := extractLastJSONObject(env.Result)
	if err != nil {
		return GatherReport{}, metrics, err
	}
	var parsed struct {
		Changes              []string `json:"changes"`
		InstructionProposals []struct {
			Scopes []string `json:"scopes"`
			Title  *string  `json:"title"`
			Body   *string  `json:"body"`
			Reason *string  `json:"reason"`
		} `json:"instructionProposals"`
		Usage []struct {
			Turn     *int     `json:"turn"`
			UsedKeys []string `json:"usedKeys"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return GatherReport{}, metrics, fmt.Errorf("parse claude gather payload: %w", err)
	}
	if parsed.Changes == nil || parsed.InstructionProposals == nil || parsed.Usage == nil {
		return GatherReport{}, metrics, errors.New("claude gather output missing required fields")
	}
	proposals := make([]InstructionProposal, 0, len(parsed.InstructionProposals))
	for _, p := range parsed.InstructionProposals {
		if p.Scopes == nil || p.Title == nil || p.Body == nil || p.Reason == nil {
			return GatherReport{}, metrics, errors.New("claude gather proposal missing required fields")
		}
		proposals = append(proposals, InstructionProposal{
			Scopes: p.Scopes,
			Title:  *p.Title,
			Body:   *p.Body,
			Reason: *p.Reason,
		})
	}
	usage := make([]TurnUsage, 0, len(parsed.Usage))
	for _, u := range parsed.Usage {
		if u.Turn == nil || u.UsedKeys == nil {
			return GatherReport{}, metrics, errors.New("claude gather usage entry missing required fields")
		}
		usage = append(usage, TurnUsage{Turn: *u.Turn, UsedKeys: u.UsedKeys})
	}
	return GatherReport{
		Changes:              parsed.Changes,
		InstructionProposals: proposals,
		Usage:                usage,
	}, metrics, nil
}

func RunGather(ctx context.Context, sessionID, model string, turns []GatherTurnInput) (GatherReport, CallMetrics, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(model) == "" {
		return GatherReport{}, CallMetrics{}, errors.New("session ID and model are required for gathering worker")
	}
	out, err := runClaude(ctx, GatherArgs(sessionID, model), BuildGatherInput(turns))
	if err != nil {
		return GatherReport{}, CallMetrics{}, err
	}
	return ParseGatherOutput(out)
}
