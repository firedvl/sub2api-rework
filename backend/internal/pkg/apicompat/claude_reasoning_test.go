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
}

var (
	allEfforts = []string{"low", "medium", "high", "xhigh", "max"}

	claudeModels = []claudeRules{
		{"claude-fable-5-2", []string{"adaptive"}, allEfforts, false},
		{"claude-mythos-5-2", []string{"adaptive"}, allEfforts, false},
		{"claude-opus-5-6", []string{"adaptive"}, allEfforts, false},
		{"claude-sonnet-5-6", []string{"adaptive"}, allEfforts, false},
		{"claude-opus-5-5", []string{"adaptive"}, allEfforts, false},
		{"claude-sonnet-5-5", []string{"adaptive", "between_tools"}, allEfforts, false},
		{"claude-haiku-5-5", []string{"adaptive", "disabled"}, allEfforts, true},
		{"claude-fable-5-1", []string{"adaptive"}, allEfforts, false},
		{"claude-mythos-5-1", []string{"adaptive"}, allEfforts, false},
		{"claude-fable-5", []string{"adaptive"}, allEfforts, true},
		{"claude-opus-5", []string{"adaptive", "disabled"}, allEfforts, true},
		{"claude-sonnet-5", []string{"adaptive", "disabled"}, allEfforts, true},
		{"claude-opus-4-8", []string{"adaptive", "disabled"}, allEfforts, true},
		{"claude-opus-4-7", []string{"adaptive", "disabled"}, allEfforts, true},
		{"claude-opus-4-6", []string{"adaptive", "enabled", "disabled"}, []string{"low", "medium", "high", "max"}, true},
		{"claude-sonnet-4-6", []string{"adaptive", "enabled", "disabled"}, []string{"low", "medium", "high", "max"}, true},
		{"claude-opus-4-5-20251101", []string{"enabled", "disabled"}, []string{"low", "medium", "high"}, true},
		{"claude-sonnet-4-5-20250929", []string{"enabled", "disabled"}, nil, true},
		{"claude-haiku-4-5-20251001", []string{"enabled", "disabled"}, nil, true},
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
		if effort == "xhigh" || effort == "max" {
			return "thinking cannot be off at this effort"
		}
	}
	return ""
}

// A client that speaks an OpenAI protocol picks an effort without knowing which
// Claude model answers. Whatever it picks must arrive as a request the model
// accepts, or be refused with a reason.
func TestReasoningEffortFitsEveryClaudeModel(t *testing.T) {
	limits := map[string]*int{"no limit": nil}
	for _, limit := range []int{500, 1500, 4096, 100_000} {
		limits[fmt.Sprint(limit)] = &limit
	}
	total, rejected := 0, map[string]int{}
	for _, model := range claudeModels {
		for _, effort := range []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
			for limitName, limit := range limits {
				for _, forced := range []bool{false, true} {
					req := &ResponsesRequest{Model: model.model, Input: json.RawMessage(`"hello"`), MaxOutputTokens: limit}
					if effort != "" {
						req.Reasoning = &ResponsesReasoning{Effort: effort}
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
					if problem := model.problem(out); problem != "" && !(forced && !model.forcedTools) {
						rejected[model.model]++
						t.Errorf("%s, effort %q, limit %s, forced tool %v: %s", model.model, effort, limitName, forced, problem)
					}
					if limit != nil && out.MaxTokens > *limit {
						t.Errorf("%s, effort %q: max_tokens %d is above the client's limit %s", model.model, effort, out.MaxTokens, limitName)
					}
				}
			}
		}
	}
	sum := 0
	for _, n := range rejected {
		sum += n
	}
	t.Logf("%d of %d requests would be rejected: %v", sum, total, rejected)
	require.Empty(t, rejected)
}

// Other providers know neither adaptive thinking nor Claude's levels. Codex sends
// them "none" when the gateway does not know their levels, not to turn thinking
// off, and some of them refuse to turn it off.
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
				Model: "claude-opus-4-8", Input: json.RawMessage(`"hello"`), Reasoning: &ResponsesReasoning{Effort: tt.effort},
			})
			require.NoError(t, err)
			require.Equal(t, &AnthropicOutputConfig{Effort: tt.sent}, out.OutputConfig, "%s, %s", name, tt.effort)
			require.Equal(t, 8192, out.MaxTokens)
			if tt.budget == 0 {
				require.Nil(t, out.Thinking)
				continue
			}
			require.Equal(t, &AnthropicThinking{Type: "enabled", BudgetTokens: tt.budget}, out.Thinking, "%s, %s", name, tt.effort)
		}
	}
}
