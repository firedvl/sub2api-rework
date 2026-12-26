package service

import (
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// alwaysThinkingModel is a model of another provider that cannot answer without thinking.
type alwaysThinkingModel struct {
	prefix   string   // the start of its name
	efforts  []string // nil if it takes none
	standard string   // the effort that its provider uses if a request names none
	images   bool     // whether it reads them
}

// Their providers answer 400 to a request for no thinking, and some also to an effort that
// is missing here:
//
//	https://platform.minimax.io/docs/api-reference/text-anthropic-api
//	https://platform.kimi.ai/docs/api/models-overview
//	https://www.kimi.com/code/docs/en/kimi-code/models
//	https://docs.z.ai/guides/capabilities/thinking
//
// k3 and k3-256k are not here: Kimi answers their requests without thinking.
var alwaysThinkingModels = []alwaysThinkingModel{
	{"minimax-m4", []string{"low", "medium", "high", "xhigh", "max"}, "max", true},
	{"minimax-m3.1", []string{"low", "medium", "high", "xhigh", "max"}, "max", true},
	{"kimi-k3.2-flash", []string{"low", "medium", "high", "xhigh", "max"}, "max", true},
	{"kimi-k3", []string{"low", "high", "max"}, "max", true},
	{"k3.", []string{"low", "high", "max"}, "high", true},
	{"kimi-k2.7-code", nil, "", false},
	{"glm-5.3-flash", []string{"low", "high", "max"}, "max", true},
	{"glm-5.3", []string{"low", "high", "max"}, "max", false},
	{"glm-5.4", []string{"low", "high", "max"}, "max", true},
}

// findAlwaysThinkingModel returns nil for a model that can answer without thinking.
func findAlwaysThinkingModel(name string) *alwaysThinkingModel {
	name = strings.ToLower(name[strings.LastIndex(name, "/")+1:])
	for i := range alwaysThinkingModels {
		if strings.HasPrefix(name, alwaysThinkingModels[i].prefix) {
			return &alwaysThinkingModels[i]
		}
	}
	return nil
}

// fitAlwaysThinkingModel replaces an effort that the model of the request does not know with
// the next higher one. No thinking, which Claude Code asks for in its small tasks, becomes
// the lowest effort. effortPath is where the format of the body has the effort.
func fitAlwaysThinkingModel(body []byte, effortPath string) []byte {
	model := findAlwaysThinkingModel(gjson.GetBytes(body, "model").String())
	if model == nil {
		return body
	}
	effort := gjson.GetBytes(body, effortPath).String()
	if gjson.GetBytes(body, "thinking.type").String() == "disabled" {
		body, _ = sjson.DeleteBytes(body, "thinking")
		effort = "none"
	}
	order := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	wanted := slices.Index(order, effort)
	switch {
	case wanted < 0 || slices.Contains(model.efforts, effort):
	case model.efforts != nil:
		for !slices.Contains(model.efforts, order[wanted]) {
			wanted++
		}
		body, _ = sjson.SetBytes(body, effortPath, order[wanted])
	case effort == "none" || effort == "minimal":
		body, _ = sjson.DeleteBytes(body, effortPath)
	}
	return body
}
