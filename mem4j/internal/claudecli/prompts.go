package claudecli

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed prompts/judge.md
var judgeRolePrompt string

//go:embed prompts/augment.md
var augmentRolePrompt string

//go:embed prompts/gather.md
var gatherRolePrompt string

type JudgeCandidate struct {
	Number     int
	Kind       string
	Title      string
	Entities   []string
	OccurredAt string
	Body       string
}

func BuildJudgeInput(prompt string, activeScopes []string, candidates []JudgeCandidate) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(judgeRolePrompt))
	b.WriteString("\n\n<active_scopes>\n")
	if len(activeScopes) > 0 {
		b.WriteString(strings.Join(activeScopes, ", "))
	} else {
		b.WriteString("(none)")
	}
	b.WriteString("\n</active_scopes>\n\n<user_prompt>\n")
	b.WriteString(prompt)
	b.WriteString("\n</user_prompt>\n\n<candidates>\n")
	if len(candidates) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, c := range candidates {
			fmt.Fprintf(&b, "[%d] (%s) %s", c.Number, c.Kind, c.Title)
			if c.OccurredAt != "" {
				fmt.Fprintf(&b, " | %s", c.OccurredAt)
			}
			if len(c.Entities) > 0 {
				fmt.Fprintf(&b, " | entities: %s", strings.Join(c.Entities, ", "))
			}
			b.WriteByte('\n')
			if body := strings.TrimSpace(c.Body); body != "" {
				b.WriteString(body)
				b.WriteByte('\n')
			}
		}
	}
	b.WriteString("</candidates>\n")
	return b.String()
}

type AugmentTurn struct {
	User      string
	Assistant string
}

func BuildAugmentInput(turns []AugmentTurn, prompt string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(augmentRolePrompt))
	b.WriteString("\n\n<recent_turns>\n")
	if len(turns) == 0 {
		b.WriteString("(none)\n")
	} else {
		for i, t := range turns {
			fmt.Fprintf(&b, "<turn index=\"%d\">\n<user>\n%s\n</user>\n", i+1, t.User)
			if strings.TrimSpace(t.Assistant) != "" {
				fmt.Fprintf(&b, "<assistant>\n%s\n</assistant>\n", t.Assistant)
			}
			b.WriteString("</turn>\n")
		}
	}
	b.WriteString("</recent_turns>\n\n<current_user_prompt>\n")
	b.WriteString(prompt)
	b.WriteString("\n</current_user_prompt>\n")
	return b.String()
}

func BuildGatherInput(turns []GatherTurnInput) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(gatherRolePrompt))
	b.WriteString("\n\n<turns_to_process>\n")
	if len(turns) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, t := range turns {
			fmt.Fprintf(&b, "## Turn %d\n", t.Turn)
			fmt.Fprintf(&b, "Prompt: %s\n", t.Prompt)
			if len(t.InjectedKeys) > 0 {
				fmt.Fprintf(&b, "InjectedKeys: %s\n", strings.Join(t.InjectedKeys, ", "))
			} else {
				b.WriteString("InjectedKeys: (none)\n")
			}
		}
	}
	b.WriteString("</turns_to_process>\n")
	return b.String()
}
