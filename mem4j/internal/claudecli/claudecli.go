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
	AugmentTimeout = 90 * time.Second
	JudgeModel     = "haiku"
	AugmentModel   = "haiku"

	DisableAllHooksSettings = `{"disableAllHooks":true}`
	JudgeSchema             = `{"type":"object","properties":{"keep":{"type":"array","items":{"type":"integer"}},"augment":{"type":"boolean"}},"required":["keep","augment"],"additionalProperties":false}`
	AugmentSchema           = `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`
)

type CacheCreationUsage struct {
	Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens,omitempty"`
	Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens,omitempty"`
}

type TokenUsage struct {
	InputTokens              int                 `json:"input_tokens,omitempty"`
	CacheCreationInputTokens int                 `json:"cache_creation_input_tokens,omitempty"`
	CacheCreation            *CacheCreationUsage `json:"cache_creation,omitempty"`
	CacheReadInputTokens     int                 `json:"cache_read_input_tokens,omitempty"`
	OutputTokens             int                 `json:"output_tokens,omitempty"`
}

func (u TokenUsage) IsZero() bool {
	return u.InputTokens == 0 && u.CacheCreationInputTokens == 0 &&
		u.CacheCreation5m() == 0 && u.CacheCreation1h() == 0 &&
		u.CacheReadInputTokens == 0 && u.OutputTokens == 0
}

func (u TokenUsage) CacheCreation5m() int {
	if u.CacheCreation != nil {
		return u.CacheCreation.Ephemeral5mInputTokens
	}
	return 0
}

func (u TokenUsage) CacheCreation1h() int {
	if u.CacheCreation != nil && (u.CacheCreation.Ephemeral5mInputTokens > 0 || u.CacheCreation.Ephemeral1hInputTokens > 0) {
		return u.CacheCreation.Ephemeral1hInputTokens
	}
	return u.CacheCreationInputTokens
}

type CallMetrics struct {
	Tokens  TokenUsage
	CostUSD float64
}

type JudgeResult struct {
	Keep    []int
	Augment bool
}

type cliEnvelope struct {
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	Usage            *TokenUsage     `json:"usage"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
}

func (e cliEnvelope) metrics() CallMetrics {
	m := CallMetrics{CostUSD: e.TotalCostUSD}
	if e.Usage != nil {
		m.Tokens = *e.Usage
	}
	return m
}

func JudgeArgs() []string {
	return []string{
		"-p",
		"--model", JudgeModel,
		"--no-session-persistence",
		"--strict-mcp-config",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
		"--json-schema", JudgeSchema,
	}
}

func AugmentArgs() []string {
	return []string{
		"-p",
		"--model", AugmentModel,
		"--no-session-persistence",
		"--strict-mcp-config",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
		"--json-schema", AugmentSchema,
	}
}

func extractStructuredPayload(raw []byte, label string) ([]byte, CallMetrics, error) {
	var env cliEnvelope
	if err := json.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, CallMetrics{}, fmt.Errorf("parse claude %s envelope: %w", label, err)
	}
	metrics := env.metrics()
	if env.IsError {
		return nil, metrics, fmt.Errorf("claude %s returned error: %s", label, strings.TrimSpace(env.Result))
	}
	payload := bytes.TrimSpace(env.StructuredOutput)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		if trimmed := strings.TrimSpace(env.Result); trimmed != "" {
			payload = []byte(trimmed)
		}
	}
	if len(payload) == 0 {
		return nil, metrics, fmt.Errorf("claude %s output missing structured_output", label)
	}
	return payload, metrics, nil
}

func ParseJudgeOutput(raw []byte) (JudgeResult, CallMetrics, error) {
	payload, metrics, err := extractStructuredPayload(raw, "judge")
	if err != nil {
		return JudgeResult{}, metrics, err
	}
	var parsed struct {
		Keep    []int `json:"keep"`
		Augment *bool `json:"augment"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return JudgeResult{}, metrics, fmt.Errorf("parse claude judge payload: %w", err)
	}
	if parsed.Keep == nil || parsed.Augment == nil {
		return JudgeResult{}, metrics, errors.New("claude judge output missing required fields")
	}
	return JudgeResult{Keep: parsed.Keep, Augment: *parsed.Augment}, metrics, nil
}

func ParseAugmentOutput(raw []byte) (string, CallMetrics, error) {
	payload, metrics, err := extractStructuredPayload(raw, "augment")
	if err != nil {
		return "", metrics, err
	}
	var parsed struct {
		Query *string `json:"query"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", metrics, fmt.Errorf("parse claude augment payload: %w", err)
	}
	if parsed.Query == nil {
		return "", metrics, errors.New("claude augment output missing required fields")
	}
	return strings.TrimSpace(*parsed.Query), metrics, nil
}

func RunJudge(ctx context.Context, prompt string, activeScopes []string, candidates []JudgeCandidate) (JudgeResult, CallMetrics, error) {
	runCtx, cancel := context.WithTimeout(ctx, JudgeTimeout)
	defer cancel()
	out, err := runClaude(runCtx, JudgeArgs(), BuildJudgeInput(prompt, activeScopes, candidates))
	if err != nil {
		return JudgeResult{}, CallMetrics{}, err
	}
	return ParseJudgeOutput(out)
}

func RunAugment(ctx context.Context, turns []AugmentTurn, prompt string) (string, CallMetrics, error) {
	runCtx, cancel := context.WithTimeout(ctx, AugmentTimeout)
	defer cancel()
	out, err := runClaude(runCtx, AugmentArgs(), BuildAugmentInput(turns, prompt))
	if err != nil {
		return "", CallMetrics{}, err
	}
	return ParseAugmentOutput(out)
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
