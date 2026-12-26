//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Codex offers these efforts in /model and sends the default one if the user chooses none.
func TestCodexCanChooseTheEffortOfModelsThatAlwaysThink(t *testing.T) {
	body, err := BuildCodexModelsManifest([]string{"MiniMax-M4", "kimi-k3.1-pro", "k3.2-flash", "glm-5.4", "kimi-k2.7-code", "MiniMax-M3"})
	require.NoError(t, err)
	listed := map[string]string{}
	for _, model := range gjson.GetBytes(body, "models").Array() {
		efforts := model.Get("supported_reasoning_levels.#.effort").Raw + " " + model.Get("default_reasoning_level").String()
		if model.Get("supports_parallel_tool_calls").Bool() {
			efforts += ", several tools at once"
		}
		listed[model.Get("slug").String()] = efforts
	}
	require.Equal(t, map[string]string{
		"MiniMax-M4":     `["low","medium","high","xhigh","max"] max, several tools at once`,
		"kimi-k3.1-pro":  `["low","high","max"] max, several tools at once`,
		"k3.2-flash":     `["low","high","max"] high, several tools at once`,
		"glm-5.4":        `["low","high","max"] max, several tools at once`,
		"kimi-k2.7-code": `["none"] none`,
		"MiniMax-M3":     `["none"] none`,
	}, listed)
}
