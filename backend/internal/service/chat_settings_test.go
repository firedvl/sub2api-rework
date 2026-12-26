//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Without its stop text a Chat program gets, and pays for, everything the model adds.
func TestStopTextsOfChatClientsReachTheProvider(t *testing.T) {
	ctx := context.Background()
	body := func(model string) []byte {
		return []byte(`{"model":"` + model + `","stop":["END"],"parallel_tool_calls":false,"tools":[{"type":"function","function":{"name":"a","parameters":{"type":"object","properties":{}}}}],"messages":[{"role":"user","content":"Hi"}]}`)
	}
	claude := func(account *Account) func([]byte, HTTPUpstream) {
		return func(body []byte, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			svc := newMinimalGatewayService()
			svc.httpUpstream = upstream
			_, _ = svc.ForwardAsChatCompletions(ctx, c, account, body, nil)
		}
	}
	for name, test := range map[string]struct {
		model, stop, choice string
		send                func([]byte, HTTPUpstream)
	}{
		"Claude":  {"claude-sonnet-4-6", "stop_sequences.0", "tool_choice", claude(&Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}})},
		"Bedrock": {"claude-sonnet-4-6", "stop_sequences.0", "tool_choice", claude(bedrockTestAccount("key", nil))},
		"Gemini": {"gemini-3.1-pro-preview", "generationConfig.stopSequences.0", "", func(body []byte, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			_, _ = (&GeminiMessagesCompatService{cfg: &config.Config{}, httpUpstream: upstream}).ForwardAsChatCompletions(ctx, c, geminiSignalTestAccount(), body)
		}},
		"Antigravity": {"gemini-3.1-pro-high", "request.generationConfig.stopSequences.0", "", func(body []byte, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			_, _ = newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream).ForwardAsChatCompletions(ctx, c, newAntigravityCompatAccount(AccountTypeOAuth), body, nil)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &partsUpstream{}

			test.send(body(test.model), upstream)

			require.Equal(t, "END", gjson.GetBytes(upstream.body, test.stop).Str, string(upstream.body))
			if test.choice != "" {
				require.JSONEq(t, `{"type":"auto","disable_parallel_tool_use":true}`, gjson.GetBytes(upstream.body, test.choice).Raw)
			}
		})
	}
}
