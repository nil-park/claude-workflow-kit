package main

import (
	"fmt"
	"strings"
)

func modelFamilyAlias(modelID string) string {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(lower, "fable"):
		return "fable"
	case strings.Contains(lower, "opus"):
		return "opus"
	case strings.Contains(lower, "sonnet"):
		return "sonnet"
	case strings.Contains(lower, "haiku"):
		return "haiku"
	default:
		return ""
	}
}

func isHighTierAlias(alias string) bool {
	return alias == "opus" || alias == "fable"
}

func resolveMainModelAlias(transcriptPath, stateModel string) string {
	return modelFamilyAlias(resolveMainModel(transcriptPath, stateModel))
}

func updateTurnRange(existing string, first, last int) string {
	if existing == "" {
		if first == last {
			return fmt.Sprintf("%d", first)
		}
		return fmt.Sprintf("%d..%d", first, last)
	}
	start := existing
	if idx := strings.Index(existing, ".."); idx >= 0 {
		start = existing[:idx]
	}
	return fmt.Sprintf("%s..%d", start, last)
}
