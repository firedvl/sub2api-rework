//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func channelThatMaps(platform, model, to string) *service.ChannelService {
	return service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
		channels: []service.Channel{{ID: 74, Status: service.StatusActive, GroupIDs: []int64{70},
			ModelMapping: map[string]map[string]string{platform: {model: to}}}},
		groupPlatforms: map[int64]string{70: platform},
	}, nil, nil, nil, nil)
}

// A channel can give a model another name for a whole group. Claude clients of a
// Gemini group got the model they asked for instead, unlike all other clients.
func TestClaudeClientsOfAGeminiGroupGetTheModelOfTheChannel(t *testing.T) {
	const operatorsChoice = "gemini-3-flash"
	for name, account := range geminiGroupAccounts() {
		t.Run(name, func(t *testing.T) {
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 1)}
			channels := channelThatMaps(service.PlatformGemini, "gemini-3.1-pro-high", operatorsChoice)
			upstream := &googleOrRelay{}

			rec := testGroup{platform: service.PlatformGemini, usage: usage, channels: channels}.serve(t, "/v1/messages",
				`{"model":"gemini-3.1-pro-high","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`, upstream, account)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, upstream.url+gjson.Get(upstream.body, "model").Str, operatorsChoice)
			require.Equal(t, "gemini-3.1-pro-high", (<-usage.created).RequestedModel)
		})
	}
}

// Tokens of the model that answers must be counted. Models count differently, and
// the provider may not know the client's name at all.
func TestTokensAreCountedForTheModelOfTheChannel(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		upstream := &googleOrRelay{}

		rec := testGroup{platform: service.PlatformAnthropic, channels: channelThatMaps(service.PlatformAnthropic, "team-default", "claude-opus-5-5")}.serve(t,
			"/v1/messages/count_tokens", `{"model":"team-default","messages":[{"role":"user","content":"hi"}]}`, upstream, service.Account{
				Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"},
				Extra:       map[string]any{"anthropic_passthrough": passthrough},
			})

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, "claude-opus-5-5", gjson.Get(upstream.body, "model").Str)
	}
}
