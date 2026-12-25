package claude

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestThinkingFor(t *testing.T) {
	budget := Thinking{NeedsBudget: true}
	optIn := Thinking{}
	optOut := Thinking{OnByDefault: true}
	always := Thinking{OnByDefault: true, AlwaysOn: true}

	for model, want := range map[string]Thinking{
		"claude-3-5-haiku-20241022":                   budget,
		"claude-sonnet-4-20250514":                    budget, // a date, not version 4.20
		"claude-opus-4-1-20250805":                    budget,
		"claude-opus-4-5-20251101":                    budget,
		"claude-haiku-4-5@20251001":                   budget,
		"us.anthropic.claude-haiku-4-5-20251001-v1:0": budget,
		"claude-sonnet-4-6":                           optIn,
		"anthropic/claude-opus-4.8":                   optIn,
		"claude-sonnet-5":                             optOut,
		"claude-opus-5":                               optOut,
		"claude-haiku-5-5":                            optOut,
		"claude-fable-5":                              always,
		"claude-mythos-preview":                       always,
		"claude-opus-5-5":                             always,
		"claude-sonnet-5-6":                           always,
		"claude-opus-6":                               always, // not released yet
	} {
		got, isClaude := ThinkingFor(model)
		require.True(t, isClaude, model)
		require.Equal(t, want, got, model)
	}
	for _, model := range []string{"", "gpt-5.4", "kimi-k3", "gemini-3.1-pro-high"} {
		_, isClaude := ThinkingFor(model)
		require.False(t, isClaude, model)
	}
}
