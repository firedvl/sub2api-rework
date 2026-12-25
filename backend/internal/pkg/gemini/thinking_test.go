//go:build unit

package gemini

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// What Google's documentation says each model takes (December 2026). Anything else is a
// 400: https://ai.google.dev/gemini-api/docs/thinking
var googlesThinkingRules = []struct {
	models       []string
	levels       []string // thinkingLevel
	budget       [2]int   // thinkingBudget, for models without levels
	canStop      bool     // a budget of 0 turns thinking off
	offByDefault bool     // does not think without a budget
}{
	{models: []string{"gemini-4-neon", "gemini-4-hydrogen"}, levels: []string{"low", "medium", "high", "xhigh"}},
	{models: []string{"gemini-helium"}, levels: []string{"minimal", "low", "medium", "high", "xhigh"}},
	{models: []string{"gemini-4-carbon", "gemini-4-argon"}, levels: []string{"low", "medium", "high"}},
	{models: []string{"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools"}, levels: []string{"low", "medium", "high"}},
	{models: []string{"gemini-3-pro-preview"}, levels: []string{"low", "high"}},
	{models: []string{"gemini-3.6-flash", "gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview", "gemini-3-flash-preview", "models/gemini-3-flash-preview"}, levels: []string{"minimal", "low", "medium", "high"}},
	{models: []string{"gemini-2.5-pro", "gemini-2.5-pro-preview-06-05"}, budget: [2]int{128, 32768}},
	{models: []string{"gemini-2.5-flash", "gemini-2.5-flash-preview-09-2025"}, budget: [2]int{1, 24576}, canStop: true},
	{models: []string{"gemini-2.5-flash-lite"}, budget: [2]int{512, 24576}, canStop: true, offByDefault: true},
	// no setting known: older models, other kinds of models and foreign names
	{models: []string{"gemini-2.0-flash", "gemini-1.5-pro", "gemini-pro", "gemini-3-pro-image-preview", "gemini-2.5-flash-image", "gemini-2.5-flash-preview-tts", "gemini-2.5-computer-use-preview-10-2025",
		"gemini-3.1-flash-live-preview", "gemini-embedding-001", "gemini-robotics-er-1.5-preview", "gemini-", "gemini-3x-flash", "gemma-4-31b-it", "claude-opus-5-6", ""}},
}

func TestThinkingConfigIsWhatGoogleTakes(t *testing.T) {
	efforts := []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max", "turbo"}
	settings := []any{nil, "adaptive", map[string]any{}, map[string]any{"type": "adaptive"}, map[string]any{"type": "disabled"}}
	for _, budget := range []float64{-5, 0, 1, 1024, 5000, 8192, 10240, 31999, 1e9} {
		settings = append(settings, map[string]any{"type": "enabled", "budget_tokens": budget})
	}
	for _, rules := range googlesThinkingRules {
		for _, model := range rules.models {
			for _, effort := range efforts {
				for _, setting := range settings {
					name := fmt.Sprintf("%s effort %q %v", model, effort, setting)
					var output any
					if effort != "" {
						output = map[string]any{"effort": effort}
					}
					config := ThinkingConfig(model, setting, output)
					level, hasLevel := config["thinkingLevel"]
					budget, hasBudget := config["thinkingBudget"]
					if hasLevel {
						require.Contains(t, rules.levels, level, name)
					}
					if hasBudget {
						stopped := budget == 0 && rules.canStop
						inRange := rules.budget[1] > 0 && (budget == -1 || budget.(int) >= rules.budget[0] && budget.(int) <= rules.budget[1])
						require.True(t, stopped || inRange, "%s: budget %v", name, budget)
					}
					require.False(t, hasLevel && hasBudget, name)
					if config["includeThoughts"] != nil && rules.offByDefault {
						require.True(t, hasBudget && budget != 0, "%s: thoughts without thinking", name)
					}
					if rules.levels == nil && rules.budget[1] == 0 {
						require.Nil(t, config, name)
					}
					if _, isSetting := setting.(map[string]any); !isSetting && slices.Contains([]string{"", "turbo"}, effort) {
						require.Nil(t, config, "%s: the client asked for nothing", name)
					}
				}
			}
		}
	}
}

func TestThinkingConfigIsWhatTheClientWants(t *testing.T) {
	adaptive, off := `{"type":"adaptive"}`, `{"type":"disabled"}`
	budget := func(tokens int) string { return fmt.Sprintf(`{"type":"enabled","budget_tokens":%d}`, tokens) }
	for _, test := range []struct{ model, thinking, effort, want string }{
		{"gemini-4-neon", adaptive, "medium", `{"thinkingLevel":"medium","includeThoughts":true}`},
		{"gemini-4-neon", adaptive, "max", `{"thinkingLevel":"xhigh","includeThoughts":true}`},
		{"gemini-4-carbon", adaptive, "xhigh", `{"thinkingLevel":"high","includeThoughts":true}`},
		{"gemini-3-pro-preview", adaptive, "medium", `{"thinkingLevel":"high","includeThoughts":true}`},
		{"gemini-3.8-flash", adaptive, "minimal", `{"thinkingLevel":"low","includeThoughts":true}`},
		{"gemini-3.6-flash", adaptive, "minimal", `{"thinkingLevel":"minimal","includeThoughts":true}`},
		{"gemini-flash-latest", adaptive, "xhigh", `{"thinkingLevel":"high","includeThoughts":true}`},
		{"gemini-2.5-pro", adaptive, "max", `{"thinkingBudget":32768,"includeThoughts":true}`},
		{"gemini-2.5-flash", adaptive, "medium", `{"thinkingBudget":8192,"includeThoughts":true}`},

		// thinking without an effort: the model decides how much
		{"gemini-4-neon", adaptive, "", `{"includeThoughts":true}`},
		{"gemini-3.5-flash-lite", adaptive, "", `{"includeThoughts":true}`},
		{"gemini-2.5-pro", adaptive, "", `{"includeThoughts":true}`},
		{"gemini-2.5-flash-lite", adaptive, "", `null`}, // does not think by default, so has no thoughts to show
		{"gemini-3.1-pro-high", adaptive, "", `{"thinkingLevel":"high","includeThoughts":true}`},
		{"gemini-3.1-pro-high", adaptive, "low", `{"thinkingLevel":"low","includeThoughts":true}`},
		{"gemini-3.1-pro-low", adaptive, "xhigh", `{"thinkingLevel":"low","includeThoughts":true}`},
		{"gemini-3.8-flash-tiered", adaptive, "medium", `{"thinkingLevel":"medium","includeThoughts":true}`},

		{"gemini-pro-agent", adaptive, "", `{"includeThoughts":true}`},
		{"gemini-pro-agent", adaptive, "minimal", `{"thinkingBudget":1024,"includeThoughts":true}`},
		{"gemini-pro-agent", adaptive, "medium", `{"thinkingBudget":8192,"includeThoughts":true}`},
		{"gemini-pro-agent", adaptive, "high", `{"thinkingBudget":-1,"includeThoughts":true}`},
		{"gemini-pro-agent", off, "", `{"thinkingBudget":1001}`},

		{"gemini-4-neon", budget(1024), "", `{"thinkingLevel":"low","includeThoughts":true}`},
		{"gemini-4-neon", budget(8192), "", `{"thinkingLevel":"medium","includeThoughts":true}`},
		{"gemini-4-neon", budget(31999), "", `{"thinkingLevel":"high","includeThoughts":true}`},
		{"gemini-4-neon", budget(31999), "low", `{"thinkingLevel":"low","includeThoughts":true}`},
		{"gemini-2.5-pro", budget(31999), "", `{"thinkingBudget":31999,"includeThoughts":true}`},
		{"gemini-2.5-flash", budget(31999), "", `{"thinkingBudget":24576,"includeThoughts":true}`},
		{"gemini-2.5-flash-lite", budget(100), "", `{"thinkingBudget":512,"includeThoughts":true}`},

		{"gemini-4-neon", off, "high", `{"thinkingLevel":"low"}`},
		{"gemini-3.6-flash", off, "", `{"thinkingLevel":"minimal"}`},
		{"gemini-2.5-pro", off, "", `{"thinkingBudget":128}`},
		{"gemini-2.5-flash", off, "", `{"thinkingBudget":0}`},
		{"gemini-4-neon", budget(10240), "none", `{"thinkingLevel":"low"}`},

		{"gemini-4-neon", `null`, "medium", `{"thinkingLevel":"medium"}`},
		{"gemini-4-neon", `{"type":"adaptive","display":"omitted"}`, "medium", `{"thinkingLevel":"medium"}`},
		{"gemini-4-neon", `{"type":"adaptive","display":"summarized"}`, "medium", `{"thinkingLevel":"medium","includeThoughts":true}`},
		{"gemini-4-neon", `null`, "", `null`},
	} {
		var thinking any
		require.NoError(t, json.Unmarshal([]byte(test.thinking), &thinking))
		got, err := json.Marshal(ThinkingConfig(test.model, thinking, map[string]any{"effort": test.effort}))
		require.NoError(t, err)
		require.JSONEq(t, test.want, string(got), "%s, thinking %s, effort %q", test.model, test.thinking, test.effort)
	}
}
