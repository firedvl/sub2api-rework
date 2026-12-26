package service

import (
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// alwaysThinkingModels has the models of other providers that cannot answer without
// thinking, by the start of their name, and the efforts that they know. Their providers
// answer 400 to a request for no thinking, and some also to an effort that is missing here:
//
//	https://platform.minimax.io/docs/api-reference/text-anthropic-api
//	https://platform.kimi.ai/docs/api/models-overview
//	https://www.kimi.com/code/docs/en/kimi-code/models
//	https://docs.z.ai/guides/capabilities/thinking
//
// k3 and k3-256k are not here: Kimi answers their requests without thinking.
var alwaysThinkingModels = []struct {
	prefix  string
	efforts []string
}{
	{"minimax-m4", []string{"low", "medium", "high", "xhigh", "max"}},
	{"minimax-m3.1", []string{"low", "medium", "high", "xhigh", "max"}},
	{"kimi-k3.2-flash", []string{"low", "medium", "high", "xhigh", "max"}},
	{"kimi-k3", []string{"low", "high", "max"}},
	{"k3.", []string{"low", "high", "max"}},
	{"kimi-k2.7-code", nil},
	{"glm-5.3", []string{"low", "high", "max"}},
	{"glm-5.4", []string{"low", "high", "max"}},
}

// effortsOfAlwaysThinkingModel returns the efforts that the model knows. ok is false for a
// model that can answer without thinking.
func effortsOfAlwaysThinkingModel(model string) (efforts []string, ok bool) {
	model = strings.ToLower(model[strings.LastIndex(model, "/")+1:])
	for _, known := range alwaysThinkingModels {
		if strings.HasPrefix(model, known.prefix) {
			return known.efforts, true
		}
	}
	return nil, false
}

// fitAlwaysThinkingModel replaces an effort that the model of the request does not know with
// the next higher one. No thinking, which Claude Code asks for in its small tasks, becomes
// the lowest effort. effortPath is where the format of the body has the effort.
func fitAlwaysThinkingModel(body []byte, effortPath string) []byte {
	known, ok := effortsOfAlwaysThinkingModel(gjson.GetBytes(body, "model").String())
	if !ok {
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
	case wanted < 0 || slices.Contains(known, effort):
	case known != nil:
		for !slices.Contains(known, order[wanted]) {
			wanted++
		}
		body, _ = sjson.SetBytes(body, effortPath, order[wanted])
	case effort == "none" || effort == "minimal":
		body, _ = sjson.DeleteBytes(body, effortPath)
	}
	return body
}
