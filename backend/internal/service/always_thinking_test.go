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

// Codex leaves out the images of a chat if the list does not say that the model reads them.
func TestCodexSendsImagesToModelsThatReadThem(t *testing.T) {
	bedrock := func(id string) Account {
		return Account{Platform: PlatformAnthropic, Type: AccountTypeBedrock, Credentials: map[string]any{"model_mapping": map[string]any{"claude-opus-5-6": id}}}
	}
	for _, tt := range []struct {
		name, model string
		account     Account
		reads       bool
	}{
		{"Claude API key", "claude-opus-5-6", Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, true},
		{"Claude sign-in", "claude-haiku-4-5", Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}, true},
		{"Bedrock", "claude-opus-5-6", bedrock("us.anthropic.claude-opus-5-6-v1"), true},
		{"Bedrock profile", "claude-opus-5-6", bedrock("arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc"), true},
		{"Vertex", "claude-opus-5-6", Account{Platform: PlatformAnthropic, Type: AccountTypeServiceAccount}, true},
		{"MiniMax", "MiniMax-M4", Account{Platform: PlatformMiniMax, Type: AccountTypeAPIKey}, true},
		{"Kimi", "kimi-k3.1-pro", Account{Platform: PlatformKimi, Type: AccountTypeAPIKey}, true},
		{"GLM", "glm-5.4", Account{Platform: PlatformZhipu, Type: AccountTypeAPIKey}, true},
		{"GLM", "glm-5.3", Account{Platform: PlatformZhipu, Type: AccountTypeAPIKey}, false},
		{"another model behind Claude's format", "other-model", Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, false},
	} {
		t.Run(tt.name+" "+tt.model, func(t *testing.T) {
			body, err := buildCodexModelsManifestForAccounts(tt.account.Platform, []string{tt.model}, []Account{tt.account}, nil, nil, true)
			require.NoError(t, err)
			want := `["text"]`
			if tt.reads {
				want = `["text","image"]`
			}
			require.Equal(t, want, gjson.GetBytes(body, "models.0.input_modalities").Raw)
		})
	}
}
