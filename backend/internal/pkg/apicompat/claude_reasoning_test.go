package apicompat

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// claudeRules is what the Messages API accepts for one model, copied from
// https://platform.claude.com/docs/en/build-with-claude/thinking/reference/configuration
// and https://platform.claude.com/docs/en/build-with-claude/effort.
type claudeRules struct {
	model       string
	thinking    []string // accepted thinking.type values
	efforts     []string // accepted output_config.effort values
	forcedTools bool     // accepts tool_choice "any" and "tool"
	thinks      bool     // thinks if the request does not say
	hides       bool     // leaves the thinking text out unless asked
}

var (
	allEfforts = []string{"low", "medium", "high", "xhigh", "max"}

	claudeModels = []claudeRules{
		{"claude-fable-5-2", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-mythos-5-2", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-opus-5-6", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-sonnet-5-6", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-opus-5-5", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-sonnet-5-5", []string{"adaptive", "between_tools"}, allEfforts, false, true, true},
		{"claude-haiku-5-5", []string{"adaptive", "disabled"}, allEfforts, true, true, true},
		{"claude-fable-5-1", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-mythos-5-1", []string{"adaptive"}, allEfforts, false, true, true},
		{"claude-fable-5", []string{"adaptive"}, allEfforts, true, true, true},
		{"claude-opus-5", []string{"adaptive", "disabled"}, allEfforts, true, true, true},
		{"claude-sonnet-5", []string{"adaptive", "disabled"}, allEfforts, true, true, true},
		{"claude-opus-4-8", []string{"adaptive", "disabled"}, allEfforts, true, false, true},
		{"claude-opus-4-7", []string{"adaptive", "disabled"}, allEfforts, true, false, true},
		{"claude-opus-4-6", []string{"adaptive", "enabled", "disabled"}, []string{"low", "medium", "high", "max"}, true, false, false},
		{"claude-sonnet-4-6", []string{"adaptive", "enabled", "disabled"}, []string{"low", "medium", "high", "max"}, true, false, false},
		{"claude-opus-4-5-20251101", []string{"enabled", "disabled"}, []string{"low", "medium", "high"}, true, false, false},
		{"claude-sonnet-4-5-20250929", []string{"enabled", "disabled"}, nil, true, false, false},
		{"claude-haiku-4-5-20251001", []string{"enabled", "disabled"}, nil, true, false, false},
	}
)

// problem returns why the Messages API would answer the request with a 400.
func (m claudeRules) problem(req *AnthropicRequest) string {
	var choice struct {
		Type string `json:"type"`
	}
	if len(req.ToolChoice) > 0 {
		_ = json.Unmarshal(req.ToolChoice, &choice)
	}
	forced := choice.Type == "any" || choice.Type == "tool"
	if forced && !m.forcedTools {
		return "forced tool_choice is not supported"
	}
	if req.Temperature != nil && req.TopP != nil {
		return "temperature and top_p do not work together"
	}
	if req.TopP != nil && *req.TopP != 0.99 && m.hides {
		return "only a top_p of 0.99 is supported" // Claude 4.7 and later
	}
	effort := ""
	if req.OutputConfig != nil {
		effort = req.OutputConfig.Effort
	}
	if effort != "" && !slices.Contains(m.efforts, effort) {
		return fmt.Sprintf("effort %q is not supported", effort)
	}
	if req.Thinking == nil {
		return ""
	}
	thinking := *req.Thinking
	if !slices.Contains(m.thinking, thinking.Type) {
		return fmt.Sprintf("thinking.type %q is not supported", thinking.Type)
	}
	switch thinking.Type {
	case "enabled":
		if thinking.BudgetTokens < 1024 {
			return "budget_tokens is below 1024"
		}
		if thinking.BudgetTokens >= req.MaxTokens {
			return "budget_tokens is not below max_tokens"
		}
		if forced {
			return "a thinking budget does not work with a forced tool"
		}
	case "disabled", "between_tools":
		if thinking.Display != "" {
			return "display does not work with thinking off"
		}
		if effort == "xhigh" || effort == "max" {
			return "thinking cannot be off at this effort"
		}
	}
	return ""
}

// showsThinking reports whether the client gets to read what the model thinks.
// It is also true if the model does not think at all.
func (m claudeRules) showsThinking(req *AnthropicRequest) bool {
	if req.Thinking == nil {
		return !m.thinks || !m.hides
	}
	return !m.hides || req.Thinking.Type != "adaptive" || req.Thinking.Display == "summarized"
}

// A client that speaks an OpenAI protocol picks an effort without knowing which
// Claude model answers. Whatever it picks must arrive as a request the model
// accepts, or be refused with a reason. A client that asks for a summary of the
// reasoning must be able to read one.
func TestReasoningFitsEveryClaudeModel(t *testing.T) {
	limits := map[string]*int{"no limit": nil}
	for _, limit := range []int{500, 1500, 4096, 100_000} {
		limits[fmt.Sprint(limit)] = &limit
	}
	total, rejected, hidden := 0, map[string]int{}, map[string]int{}
	for _, model := range claudeModels {
		for _, effort := range []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
			for limitName, limit := range limits {
				for _, forced := range []bool{false, true} {
					for _, summary := range []string{"", "auto"} {
						req := &ResponsesRequest{Model: model.model, Input: json.RawMessage(`"hello"`), MaxOutputTokens: limit}
						if effort != "" || summary != "" {
							req.Reasoning = &ResponsesReasoning{Effort: effort, Summary: summary}
						}
						if forced {
							req.ToolChoice = json.RawMessage(`"required"`)
							req.Tools = []ResponsesTool{{Type: "function", Name: "lookup"}}
						}
						total++
						out, err := ResponsesToAnthropicRequest(req)
						if err != nil {
							continue // refused with a reason
						}
						name := fmt.Sprintf("%s, effort %q, summary %q, limit %s, forced tool %v", model.model, effort, summary, limitName, forced)
						if problem := model.problem(out); problem != "" && !(forced && !model.forcedTools) {
							rejected[model.model]++
							t.Errorf("%s: %s", name, problem)
						}
						if summary != "" && !model.showsThinking(out) {
							hidden[model.model]++
							t.Errorf("%s: the thinking text is left out", name)
						}
						if limit != nil && out.MaxTokens > *limit {
							t.Errorf("%s: max_tokens %d is above the client's limit", name, out.MaxTokens)
						}
					}
				}
			}
		}
	}
	t.Logf("of %d requests, rejected: %v, summary asked for but hidden: %v", total, rejected, hidden)
	require.Empty(t, rejected)
	require.Empty(t, hidden)
}

// Other providers know neither adaptive thinking nor Claude's levels.
func TestReasoningEffortForOtherProviders(t *testing.T) {
	kimi := func(req *ResponsesRequest) (*AnthropicRequest, error) {
		req.Model = "kimi-k3"
		return ResponsesToAnthropicRequest(req)
	}
	for name, convert := range map[string]func(*ResponsesRequest) (*AnthropicRequest, error){
		"other model":      kimi,
		"Claude on Google": ResponsesToIntermediateAnthropicRequest,
	} {
		for _, tt := range []struct {
			effort, sent string
			budget       int
		}{
			{"none", "none", 10240},
			{"minimal", "minimal", 10240},
			{"low", "low", 0},
			{"medium", "medium", 4096},
			{"high", "high", 10240},
			{"xhigh", "max", 32768},
			{"max", "max", 32768},
		} {
			out, err := convert(&ResponsesRequest{
				Model: "claude-opus-4-8", Input: json.RawMessage(`"hello"`), Reasoning: &ResponsesReasoning{Effort: tt.effort, Summary: "auto"},
			})
			require.NoError(t, err)
			if name == "other model" && tt.effort == "none" {
				require.Nil(t, out.OutputConfig)
				require.Equal(t, &AnthropicThinking{Type: "disabled"}, out.Thinking)
				continue
			}
			require.Equal(t, &AnthropicOutputConfig{Effort: tt.sent}, out.OutputConfig, "%s, %s", name, tt.effort)
			require.Equal(t, map[string]int{"other model": 8192, "Claude on Google": 0}[name], out.MaxTokens)
			if tt.budget == 0 {
				require.Nil(t, out.Thinking)
				continue
			}
			require.Equal(t, &AnthropicThinking{Type: "enabled", BudgetTokens: tt.budget}, out.Thinking, "%s, %s", name, tt.effort)
		}
	}
}

// OpenAI's default for temperature and top_p is 1, and some clients always send
// both. That asks for nothing, so no Claude model may refuse it.
func TestOpenAISamplingDefaultsFitEveryClaudeModel(t *testing.T) {
	one, half, most := 1.0, 0.5, 0.9
	for _, model := range claudeModels {
		for _, sampling := range [][2]*float64{{&one, &one}, {&one, nil}, {nil, &one}} {
			out, err := ResponsesToAnthropicRequest(&ResponsesRequest{
				Model: model.model, Input: json.RawMessage(`"hello"`), Temperature: sampling[0], TopP: sampling[1],
			})
			require.NoError(t, err, model.model)
			require.Empty(t, model.problem(out), model.model)
		}
	}

	// A value that the client did choose stays.
	out, err := ResponsesToAnthropicRequest(&ResponsesRequest{Model: "claude-opus-4-6", Input: json.RawMessage(`"hello"`), Temperature: &half, TopP: &one})
	require.NoError(t, err)
	require.Equal(t, &half, out.Temperature)
	require.Nil(t, out.TopP)
	out, err = ResponsesToAnthropicRequest(&ResponsesRequest{Model: "claude-opus-4-6", Input: json.RawMessage(`"hello"`), Temperature: &one, TopP: &most})
	require.NoError(t, err)
	require.Nil(t, out.Temperature)
	require.Equal(t, &most, out.TopP)

	// Other providers have other defaults, so 1 is a choice there.
	for _, convert := range []func(*ResponsesRequest) (*AnthropicRequest, error){
		func(req *ResponsesRequest) (*AnthropicRequest, error) {
			req.Model = "kimi-k3"
			return ResponsesToAnthropicRequest(req)
		},
		ResponsesToIntermediateAnthropicRequest,
	} {
		out, err = convert(&ResponsesRequest{Model: "claude-opus-4-8", Input: json.RawMessage(`"hello"`), Temperature: &one, TopP: &one})
		require.NoError(t, err)
		require.Equal(t, &one, out.Temperature)
		require.Equal(t, &one, out.TopP)
	}
}
