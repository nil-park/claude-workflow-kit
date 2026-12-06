package claudecli

import (
	"slices"
	"strings"
	"testing"
)

func TestJudgeArgs(t *testing.T) {
	want := []string{
		"-p",
		"--model", "haiku",
		"--no-session-persistence",
		"--strict-mcp-config",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
		"--json-schema", JudgeSchema,
	}
	if got := JudgeArgs(); !slices.Equal(got, want) {
		t.Fatalf("JudgeArgs() =\n  %v\nwant:\n  %v", got, want)
	}
}

func TestAugmentArgs(t *testing.T) {
	want := []string{
		"-p",
		"--model", "haiku",
		"--no-session-persistence",
		"--strict-mcp-config",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
		"--json-schema", AugmentSchema,
	}
	got := AugmentArgs()
	if !slices.Equal(got, want) {
		t.Fatalf("AugmentArgs() =\n  %v\nwant:\n  %v", got, want)
	}
	if slices.Contains(got, "--resume") || slices.Contains(got, "--fork-session") {
		t.Fatalf("AugmentArgs() must not fork session: %v", got)
	}
}

func TestParseJudgeOutput(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want JudgeResult
	}{
		{
			name: "structured output with kept numbers",
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[1,3],"augment":true}}`,
			want: JudgeResult{Keep: []int{1, 3}, Augment: true},
		},
		{
			name: "structured output empty keep",
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[],"augment":false}}`,
			want: JudgeResult{Keep: []int{}, Augment: false},
		},
		{
			name: "out-of-range numbers pass parser for caller mapping",
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[0,2,99],"augment":false}}`,
			want: JudgeResult{Keep: []int{0, 2, 99}, Augment: false},
		},
		{
			name: "fallback JSON in result",
			raw:  `{"type":"result","is_error":false,"result":"{\"keep\":[2],\"augment\":false}"}`,
			want: JudgeResult{Keep: []int{2}, Augment: false},
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := ParseJudgeOutput([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseJudgeOutput failed: %v", err)
			}
			if !slices.Equal(got.Keep, tc.want.Keep) || got.Augment != tc.want.Augment {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"invalid JSON", `not json`},
		{"empty input", ``},
		{"is_error true", `{"is_error":true,"result":"rate limited","structured_output":{"keep":[1],"augment":true}}`},
		{"missing augment field", `{"is_error":false,"structured_output":{"keep":[1]}}`},
		{"missing keep field", `{"is_error":false,"structured_output":{"augment":true}}`},
		{"null keep field", `{"is_error":false,"structured_output":{"keep":null,"augment":false}}`},
		{"empty object", `{"is_error":false,"structured_output":{}}`},
		{"wrong keep element type", `{"is_error":false,"structured_output":{"keep":["1"],"augment":true}}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _, err := ParseJudgeOutput([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got %+v", tc.name, got)
			}
		})
	}
}

func TestParseAugmentOutput(t *testing.T) {
	got, metrics, err := ParseAugmentOutput([]byte(`{"type":"result","is_error":false,"structured_output":{"query":"  mem4j state lock retry on Windows  \n"},"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":15},"total_cost_usd":0.0012}`))
	if err != nil || got != "mem4j state lock retry on Windows" {
		t.Fatalf("got (%q, %v), want trimmed query", got, err)
	}
	if metrics.Tokens != (TokenUsage{InputTokens: 10, CacheCreationInputTokens: 20, CacheReadInputTokens: 300, OutputTokens: 15}) || metrics.CostUSD != 0.0012 {
		t.Fatalf("unexpected metrics: %+v", metrics)
	}
	fallback, _, err := ParseAugmentOutput([]byte(`{"type":"result","is_error":false,"result":"{\"query\":\"fallback query\"}"}`))
	if err != nil || fallback != "fallback query" {
		t.Fatalf("fallback got (%q, %v), want fallback query", fallback, err)
	}
	if _, _, err := ParseAugmentOutput([]byte(`{"is_error":true,"result":"failed"}`)); err == nil {
		t.Fatal("expected error when is_error is true")
	}
	if _, _, err := ParseAugmentOutput([]byte(`{"is_error":false,"structured_output":{}}`)); err == nil {
		t.Fatal("expected error when query field is missing")
	}
	if _, _, err := ParseAugmentOutput([]byte(`{bad`)); err == nil {
		t.Fatal("expected error on malformed JSON")
	}
}

func TestParseEnvelopeUsagePresentAbsentAndError(t *testing.T) {
	_, absent, err := ParseJudgeOutput([]byte(`{"is_error":false,"structured_output":{"keep":[],"augment":false}}`))
	if err != nil || !absent.Tokens.IsZero() || absent.CostUSD != 0 {
		t.Fatalf("absent usage: metrics=%+v err=%v", absent, err)
	}

	_, errMetrics, err := ParseJudgeOutput([]byte(`{"is_error":true,"result":"rate limit","usage":{"input_tokens":50,"output_tokens":5},"total_cost_usd":0.002}`))
	if err == nil || errMetrics.Tokens.InputTokens != 50 || errMetrics.Tokens.OutputTokens != 5 || errMetrics.CostUSD != 0.002 {
		t.Fatalf("error envelope usage: metrics=%+v err=%v", errMetrics, err)
	}

	_, badPayload, err := ParseJudgeOutput([]byte(`{"is_error":false,"structured_output":{},"usage":{"input_tokens":40,"cache_read_input_tokens":120,"output_tokens":8},"total_cost_usd":0.0015}`))
	if err == nil || badPayload.Tokens.InputTokens != 40 || badPayload.Tokens.CacheReadInputTokens != 120 || badPayload.CostUSD != 0.0015 {
		t.Fatalf("bad payload usage: metrics=%+v err=%v", badPayload, err)
	}

	_, splitMetrics, err := ParseAugmentOutput([]byte(`{"is_error":false,"structured_output":{"query":"q"},"usage":{"input_tokens":2,"cache_creation_input_tokens":36574,"cache_creation":{"ephemeral_5m_input_tokens":500,"ephemeral_1h_input_tokens":36074},"cache_read_input_tokens":10,"output_tokens":23}}`))
	if err != nil || splitMetrics.Tokens.CacheCreation5m() != 500 || splitMetrics.Tokens.CacheCreation1h() != 36074 {
		t.Fatalf("cache creation split: metrics=%+v err=%v", splitMetrics, err)
	}
}

func TestBuildJudgeInputIncludesScopesPromptAndNumberedCandidates(t *testing.T) {
	input := BuildJudgeInput(
		"이거 왜 안됨?",
		[]string{"claude-workflow-kit 리포지토리", "코드 작성"},
		[]JudgeCandidate{
			{Number: 1, Kind: "statement", Title: "Windows 잠금 경합", Entities: []string{"mem4j"}, Body: "O_EXCL 삭제 직후 EACCES"},
			{Number: 2, Kind: "event", Title: "PR 1 병합", OccurredAt: "2026-12-01T10:00:00Z", Entities: []string{"mem4j"}, Body: "턴 기록 추가"},
		},
	)
	for _, want := range []string{
		"claude-workflow-kit 리포지토리, 코드 작성",
		"이거 왜 안됨?",
		"[1] (statement) Windows 잠금 경합 | entities: mem4j",
		"O_EXCL 삭제 직후 EACCES",
		"[2] (event) PR 1 병합 | 2026-12-01T10:00:00Z | entities: mem4j",
		"턴 기록 추가",
	} {
		if !strings.Contains(input, want) {
			t.Fatalf("BuildJudgeInput missing %q:\n%s", want, input)
		}
	}
	augInput := BuildAugmentInput([]AugmentTurn{
		{User: "mem4j 상태 파일 잠금 확인해줘", Assistant: "hook_state_lock.go를 확인했습니다."},
	}, "이거 왜 안됨?")
	for _, want := range []string{
		"<recent_turns>",
		"mem4j 상태 파일 잠금 확인해줘",
		"hook_state_lock.go를 확인했습니다.",
		"<current_user_prompt>",
		"이거 왜 안됨?",
	} {
		if !strings.Contains(augInput, want) {
			t.Fatalf("BuildAugmentInput missing %q:\n%s", want, augInput)
		}
	}
}
