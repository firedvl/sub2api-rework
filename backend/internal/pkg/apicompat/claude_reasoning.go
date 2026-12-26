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
// rules of the Claude model that the client named do not apply to it. MaxTokens
// is 0 if the client sets no limit, because only Claude needs one.
func ResponsesToIntermediateAnthropicRequest(req *ResponsesRequest) (*AnthropicRequest, error) {
	intermediate := *req
	intermediate.Model = ""
	out, err := responsesToAnthropicRequest(&intermediate)
	if err != nil {
		return nil, err
	}
	out.Model = req.Model
	if format := claudeFormat(req.Text); format != nil {
		if out.OutputConfig == nil {
			out.OutputConfig = &AnthropicOutputConfig{}
		}
		out.OutputConfig.Format = format
	}
	if req.MaxOutputTokens == nil || *req.MaxOutputTokens <= 0 {
		out.MaxTokens = 0
	}
	return out, nil
}

// dropOpenAISamplingDefaults leaves out temperature and top_p at 1. OpenAI
// clients may send that although it asks for nothing. Claude refuses the two
// together, and Claude 4.7 and later refuse a top_p of 1 on its own.
func dropOpenAISamplingDefaults(out *AnthropicRequest) {
	if _, isClaude := claude.ThinkingFor(out.Model); !isClaude {
		return
	}
	if out.Temperature != nil && *out.Temperature == 1 {
		out.Temperature = nil
	}
	if out.TopP != nil && *out.TopP == 1 {
		out.TopP = nil
	}
}

// applyReasoning turns an OpenAI reasoning request into output_config.effort and
// thinking, in the form the model accepts. clientLimit says that max_tokens came
// from the client and must not grow.
func applyReasoning(out *AnthropicRequest, reasoning *ResponsesReasoning, clientLimit bool) error {
	thinking, isClaude := claude.ThinkingFor(out.Model)
	effort := reasoning.Effort
	if !isClaude {
		if effort == "none" && out.Model != "" { // it is empty in ResponsesToIntermediateAnthropicRequest
			out.Thinking = &AnthropicThinking{Type: "disabled"}
		} else if effort != "" {
			effort = mapResponsesEffortToAnthropic(effort)
			out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
			if effort != "low" {
				out.Thinking = &AnthropicThinking{Type: "enabled", BudgetTokens: defaultThinkingBudget(effort)}
			}
		}
		return nil
	}

	switch effort {
	case "":
		if thinking.OnByDefault && reasoning.Summary != "" {
			out.Thinking = adaptiveThinking(reasoning)
		}
		return nil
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
	case effort == "low" && !thinking.OnByDefault:
	case !thinking.NeedsBudget:
		out.Thinking = adaptiveThinking(reasoning)
		if !clientLimit && effort != "low" {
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

// adaptiveThinking lets Claude decide how much to think. Claude 4.7 and later
// leave the thinking text out unless the request asks for a summary.
func adaptiveThinking(reasoning *ResponsesReasoning) *AnthropicThinking {
	thinking := &AnthropicThinking{Type: "adaptive"}
	if reasoning != nil && reasoning.Summary != "" {
		thinking.Display = "summarized"
	}
	return thinking
}

// forcesTool reports whether an Anthropic tool_choice makes the model call a tool.
func forcesTool(toolChoice json.RawMessage) bool {
	var choice struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(toolChoice, &choice) == nil && (choice.Type == "any" || choice.Type == "tool")
}
