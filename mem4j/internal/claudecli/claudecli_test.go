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

func TestRewriteArgs(t *testing.T) {
	want := []string{
		"-p",
		"--resume", "sess-123",
		"--fork-session",
		"--model", "claude-opus-5-5",
		"--no-session-persistence",
		"--settings", DisableAllHooksSettings,
		"--tools", "",
		"--output-format", "json",
	}
	if got := RewriteArgs("sess-123", "claude-opus-5-5"); !slices.Equal(got, want) {
		t.Fatalf("RewriteArgs() =\n  %v\nwant:\n  %v", got, want)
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
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[1,3],"rewrite":true}}`,
			want: JudgeResult{Keep: []int{1, 3}, Rewrite: true},
		},
		{
			name: "structured output empty keep",
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[],"rewrite":false}}`,
			want: JudgeResult{Keep: []int{}, Rewrite: false},
		},
		{
			name: "out-of-range numbers pass parser for caller mapping",
			raw:  `{"type":"result","is_error":false,"structured_output":{"keep":[0,2,99],"rewrite":false}}`,
			want: JudgeResult{Keep: []int{0, 2, 99}, Rewrite: false},
		},
		{
			name: "fallback JSON in result",
			raw:  `{"type":"result","is_error":false,"result":"{\"keep\":[2],\"rewrite\":false}"}`,
			want: JudgeResult{Keep: []int{2}, Rewrite: false},
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseJudgeOutput([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseJudgeOutput failed: %v", err)
			}
			if !slices.Equal(got.Keep, tc.want.Keep) || got.Rewrite != tc.want.Rewrite {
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
		{"is_error true", `{"is_error":true,"result":"rate limited","structured_output":{"keep":[1],"rewrite":true}}`},
		{"missing rewrite field", `{"is_error":false,"structured_output":{"keep":[1]}}`},
		{"missing keep field", `{"is_error":false,"structured_output":{"rewrite":true}}`},
		{"null keep field", `{"is_error":false,"structured_output":{"keep":null,"rewrite":false}}`},
		{"empty object", `{"is_error":false,"structured_output":{}}`},
		{"wrong keep element type", `{"is_error":false,"structured_output":{"keep":["1"],"rewrite":true}}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ParseJudgeOutput([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got %+v", tc.name, got)
			}
		})
	}
}

func TestParseRewriteOutput(t *testing.T) {
	got, err := ParseRewriteOutput([]byte(`{"type":"result","is_error":false,"result":"  mem4j state lock retry on Windows  \n"}`))
	if err != nil || got != "mem4j state lock retry on Windows" {
		t.Fatalf("got (%q, %v), want trimmed query", got, err)
	}
	if _, err := ParseRewriteOutput([]byte(`{"is_error":true,"result":"failed"}`)); err == nil {
		t.Fatal("expected error when is_error is true")
	}
	if _, err := ParseRewriteOutput([]byte(`{bad`)); err == nil {
		t.Fatal("expected error on malformed JSON")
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
	if !strings.Contains(BuildRewriteInput("이거 왜 안됨?"), "이거 왜 안됨?") {
		t.Fatal("BuildRewriteInput did not include raw prompt")
	}
}
