package main

import "strings"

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
