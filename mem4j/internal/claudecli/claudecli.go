package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	JudgeTimeout   = 20 * time.Second
	RewriteTimeout = 90 * time.Second

	DisableAllHooksSettings = `{"disableAllHooks":true}`
	JudgeSchema             = `{"type":"object","properties":{"keep":{"type":"array","items":{"type":"integer"}},"rewrite":{"type":"boolean"}},"required":["keep","rewrite"],"additionalProperties":false}`
)

type JudgeResult struct {
	Keep    []int
	Rewrite bool
}

type cliEnvelope struct {
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

func JudgeArgs() []string {
	return []string{
		"-p",
		"--model", "haiku",
		"--no-session-persistence",
		"--strict-mcp-config",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
		"--json-schema", JudgeSchema,
	}
}

func RewriteArgs(sessionID, model string) []string {
	return []string{
		"-p",
		"--resume", sessionID,
		"--fork-session",
		"--model", model,
		"--no-session-persistence",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
	}
}

func extractStructuredPayload(raw []byte, label string) ([]byte, error) {
	var env cliEnvelope
	if err := json.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, fmt.Errorf("parse claude %s envelope: %w", label, err)
	}
	if env.IsError {
		return nil, fmt.Errorf("claude %s returned error: %s", label, strings.TrimSpace(env.Result))
	}
	payload := bytes.TrimSpace(env.StructuredOutput)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		if trimmed := strings.TrimSpace(env.Result); trimmed != "" {
			payload = []byte(trimmed)
		}
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("claude %s output missing structured_output", label)
	}
	return payload, nil
}

func ParseJudgeOutput(raw []byte) (JudgeResult, error) {
	payload, err := extractStructuredPayload(raw, "judge")
	if err != nil {
		return JudgeResult{}, err
	}
	var parsed struct {
		Keep    []int `json:"keep"`
		Rewrite *bool `json:"rewrite"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return JudgeResult{}, fmt.Errorf("parse claude judge payload: %w", err)
	}
	if parsed.Keep == nil || parsed.Rewrite == nil {
		return JudgeResult{}, errors.New("claude judge output missing required fields")
	}
	return JudgeResult{Keep: parsed.Keep, Rewrite: *parsed.Rewrite}, nil
}

func ParseRewriteOutput(raw []byte) (string, error) {
	var env cliEnvelope
	if err := json.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return "", fmt.Errorf("parse claude rewrite envelope: %w", err)
	}
	if env.IsError {
		return "", fmt.Errorf("claude rewrite returned error: %s", strings.TrimSpace(env.Result))
	}
	return strings.TrimSpace(env.Result), nil
}

func RunJudge(ctx context.Context, prompt string, activeScopes []string, candidates []JudgeCandidate) (JudgeResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, JudgeTimeout)
	defer cancel()
	out, err := runClaude(runCtx, JudgeArgs(), BuildJudgeInput(prompt, activeScopes, candidates))
	if err != nil {
		return JudgeResult{}, err
	}
	return ParseJudgeOutput(out)
}

func RunRewrite(ctx context.Context, sessionID, model, prompt string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", errors.New("session ID is required for rewrite worker")
	}
	if strings.TrimSpace(model) == "" {
		return "", errors.New("model is required for rewrite worker")
	}
	runCtx, cancel := context.WithTimeout(ctx, RewriteTimeout)
	defer cancel()
	out, err := runClaude(runCtx, RewriteArgs(sessionID, model), BuildRewriteInput(prompt))
	if err != nil {
		return "", err
	}
	return ParseRewriteOutput(out)
}

func runClaude(ctx context.Context, args []string, stdin string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("run claude: %w: %s", err, errMsg)
		}
		return nil, fmt.Errorf("run claude: %w", err)
	}
	return stdout.Bytes(), nil
}
