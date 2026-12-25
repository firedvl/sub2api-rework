package apicompat

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
)

const (
	// adaptiveMaxTokens is the limit when the client sets none and Claude decides
	// itself how much to think, which counts toward max_tokens. Anthropic suggests
	// to start there:
	// https://platform.claude.com/docs/en/build-with-claude/effort#recommended-effort-levels
	adaptiveMaxTokens = 64000
	// minThinkingBudget is the smallest budget_tokens Claude accepts.
	minThinkingBudget = 1024
	// minAnswerTokens stay free for the answer when the client's limit is tight.
	minAnswerTokens = 1024
)

// ResponsesToIntermediateAnthropicRequest converts a request that another
// provider answers, with the Messages format only as a step in between. The
// rules of the Claude model that the client named do not apply to it.
func ResponsesToIntermediateAnthropicRequest(req *ResponsesRequest) (*AnthropicRequest, error) {
	intermediate := *req
	intermediate.Model = ""
	out, err := ResponsesToAnthropicRequest(&intermediate)
	if err != nil {
		return nil, err
	}
	out.Model = req.Model
	return out, nil
}

// applyReasoningEffort turns an OpenAI reasoning effort into output_config.effort
// and thinking, in the form the model accepts. clientLimit says that max_tokens
// came from the client and must not grow.
func applyReasoningEffort(out *AnthropicRequest, effort string, clientLimit bool) error {
	thinking, isClaude := claude.ThinkingFor(out.Model)
	if !isClaude {
		effort = mapResponsesEffortToAnthropic(effort)
		out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
		if effort != "low" {
			out.Thinking = &AnthropicThinking{Type: "enabled", BudgetTokens: defaultThinkingBudget(effort)}
		}
		return nil
	}

	switch effort {
	case "none":
		if thinking.AlwaysOn {
			return fmt.Errorf("%s does not support reasoning effort %q; use low, medium, high, xhigh or max", out.Model, effort)
		}
		out.Thinking = &AnthropicThinking{Type: "disabled"}
		return nil
	case "minimal":
		effort = "low"
	}
	budget := defaultThinkingBudget(mapResponsesEffortToAnthropic(effort))
	levels := claude.EffortLevelsForModel(out.Model)
	if len(levels) > 0 && (effort == "xhigh" || effort == "max") && !slices.Contains(levels, effort) {
		effort = levels[len(levels)-1]
	}
	if len(levels) > 0 || !thinking.NeedsBudget {
		out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
	}
	switch {
	case effort == "low":
	case !thinking.NeedsBudget:
		out.Thinking = &AnthropicThinking{Type: "adaptive"}
		if !clientLimit {
			out.MaxTokens = adaptiveMaxTokens
		}
	case !forcesTool(out.ToolChoice): // a budget and a forced tool exclude each other
		if !clientLimit {
			out.MaxTokens += budget
		}
		budget = min(budget, out.MaxTokens-minAnswerTokens)
		if budget >= minThinkingBudget {
			out.Thinking = &AnthropicThinking{Type: "enabled", BudgetTokens: budget}
		}
	}
	return nil
}

// forcesTool reports whether an Anthropic tool_choice makes the model call a tool.
func forcesTool(toolChoice json.RawMessage) bool {
	var choice struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(toolChoice, &choice) == nil && (choice.Type == "any" || choice.Type == "tool")
}
