package apicompat

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// chatOnlySettings are parts of a Chat request that OpenAI's Responses API lacks, or that
// Codex sends without meaning them. They go along for providers in Claude's format.
type chatOnlySettings struct {
	stop        []string
	oneToolCall bool
}

func chatOnlySettingsOf(req *ChatCompletionsRequest) chatOnlySettings {
	settings := chatOnlySettings{oneToolCall: req.ParallelToolCalls != nil && !*req.ParallelToolCalls}
	add := func(stop gjson.Result) {
		if strings.TrimSpace(stop.Str) != "" { // Claude answers 400 to a blank one
			settings.stop = append(settings.stop, stop.Str)
		}
	}
	if stop := gjson.ParseBytes(req.Stop); stop.IsArray() {
		stop.ForEach(func(_, one gjson.Result) bool { add(one); return true })
	} else {
		add(stop)
	}
	return settings
}

// limitTools brings two choices of OpenAI into Claude's form: a search, and a list of
// the tools that are allowed. Claude has no such list, so the others are left out.
func (r *AnthropicRequest) limitTools(choice json.RawMessage) bool {
	wanted := gjson.ParseBytes(choice)
	if !wanted.IsObject() {
		return false
	}
	nameOf := func(tool gjson.Result) string {
		if strings.HasPrefix(tool.Get("type").Str, "web_search") {
			return "web_search"
		}
		return tool.Get("name").Str
	}
	switch kind := wanted.Get("type").Str; {
	case strings.HasPrefix(kind, "web_search"):
		r.ToolChoice = json.RawMessage(`{"type":"tool","name":"web_search"}`)
	case kind == "allowed_tools":
		var allowed []string
		wanted.Get("tools").ForEach(func(_, tool gjson.Result) bool {
			allowed = append(allowed, nameOf(tool))
			return true
		})
		r.Tools = slices.DeleteFunc(r.Tools, func(tool AnthropicTool) bool { return !slices.Contains(allowed, tool.Name) })
		r.ToolChoice = json.RawMessage(`{"type":"auto"}`)
		if wanted.Get("mode").Str == "required" {
			r.ToolChoice = json.RawMessage(`{"type":"any"}`)
		}
	default:
		return false
	}
	if len(r.Tools) == 0 {
		r.ToolChoice = nil
	}
	return true
}

// allowOneToolCall asks Claude for at most one tool call in an answer.
func (r *AnthropicRequest) allowOneToolCall() {
	if len(r.Tools) == 0 {
		return
	}
	if len(r.ToolChoice) == 0 {
		r.ToolChoice = json.RawMessage(`{"type":"auto"}`)
	}
	if gjson.GetBytes(r.ToolChoice, "type").Str != "none" {
		r.ToolChoice = setRaw(r.ToolChoice, "disable_parallel_tool_use", "true")
	}
}

// severalToolCalls tells whether a Claude client takes several tool calls in an answer.
func severalToolCalls(req *AnthropicRequest) *bool {
	several := !gjson.GetBytes(req.ToolChoice, "disable_parallel_tool_use").Bool()
	return &several
}
