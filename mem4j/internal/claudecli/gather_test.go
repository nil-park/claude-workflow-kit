package claudecli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestGatherArgs(t *testing.T) {
	wantGather := []string{
		"-p",
		"--resume", "sess-9",
		"--fork-session",
		"--model", "opus",
		"--no-session-persistence",
		"--settings", DisableAllHooksSettings,
		"--tools", "Bash",
		"--allowedTools", "Bash(mem4j *)",
		"--permission-mode", "dontAsk",
		"--output-format", "json",
	}
	gotGather := GatherArgs("sess-9", "opus")
	if !slices.Equal(gotGather, wantGather) {
		t.Fatalf("GatherArgs() =\n  %v\nwant:\n  %v", gotGather, wantGather)
	}
	if slices.Contains(gotGather, "--json-schema") {
		t.Fatalf("GatherArgs must not include --json-schema: %v", gotGather)
	}
}

func TestParseGatherOutput(t *testing.T) {
	plainJSON := `{"changes":["Created statement: Windows console flag"],"instructionProposals":[{"scopes":["박광석","코드 작성"],"title":"Go 규칙","body":"200줄 이하","reason":"새 규칙"}],"usage":[{"turn":2,"usedKeys":["reminder:r1"]}]}`
	validCases := []struct {
		name   string
		result string
	}{
		{"plain JSON text", plainJSON},
		{"fenced JSON block", "```json\n" + plainJSON + "\n```"},
		{"prose around JSON", "Done checking {notes}.\n" + plainJSON + "\nAll finished."},
		{"prose with earlier JSON takes last", `First draft {"ignored":true}. Final:` + "\n" + plainJSON},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			envBytes, err := json.Marshal(map[string]any{
				"is_error": false,
				"result":   tc.result,
				"usage": map[string]int{
					"input_tokens":                100,
					"cache_creation_input_tokens": 200,
					"cache_read_input_tokens":     5000,
					"output_tokens":               300,
				},
				"total_cost_usd": 0.45,
			})
			if err != nil {
				t.Fatal(err)
			}
			got, metrics, err := ParseGatherOutput(envBytes)
			if err != nil {
				t.Fatalf("ParseGatherOutput failed: %v", err)
			}
			if len(got.Changes) != 1 || len(got.InstructionProposals) != 1 || len(got.Usage) != 1 {
				t.Fatalf("unexpected report: %+v", got)
			}
			if got.InstructionProposals[0].Title != "Go 규칙" || got.Usage[0].Turn != 2 {
				t.Fatalf("unexpected fields: %+v", got)
			}
			if metrics.Tokens != (TokenUsage{InputTokens: 100, CacheCreationInputTokens: 200, CacheReadInputTokens: 5000, OutputTokens: 300}) {
				t.Fatalf("unexpected gather metrics: %+v", metrics)
			}
		})
	}

	_, errMetrics, err := ParseGatherOutput([]byte(`{"is_error":true,"result":"failed","usage":{"input_tokens":12,"output_tokens":3}}`))
	if err == nil || errMetrics.Tokens.InputTokens != 12 || errMetrics.Tokens.OutputTokens != 3 {
		t.Fatalf("error envelope metrics = %+v err = %v", errMetrics, err)
	}

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"no JSON in result", `{"is_error":false,"result":"nothing to report"}`},
		{"missing usage", `{"is_error":false,"result":"{\"changes\":[],\"instructionProposals\":[]}"}`},
		{"missing proposal reason", `{"is_error":false,"result":"{\"changes\":[],\"instructionProposals\":[{\"scopes\":[\"a\"],\"title\":\"t\",\"body\":\"b\"}],\"usage\":[]}"}`},
		{"missing usage turn", `{"is_error":false,"result":"{\"changes\":[],\"instructionProposals\":[],\"usage\":[{\"usedKeys\":[]}]}"}`},
		{"null changes", `{"is_error":false,"result":"{\"changes\":null,\"instructionProposals\":[],\"usage\":[]}"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rep, _, err := ParseGatherOutput([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got %+v", tc.name, rep)
			}
		})
	}
}

func TestBuildGatherInput(t *testing.T) {
	gatherIn := BuildGatherInput([]GatherTurnInput{
		{Turn: 3, Prompt: "PR 3 시작하자", InjectedKeys: []string{"reminder:r1", "statement:s2"}},
	})
	for _, want := range []string{"## Turn 3", "Prompt: PR 3 시작하자", "InjectedKeys: reminder:r1, statement:s2"} {
		if !strings.Contains(gatherIn, want) {
			t.Fatalf("BuildGatherInput missing %q:\n%s", want, gatherIn)
		}
	}
}
