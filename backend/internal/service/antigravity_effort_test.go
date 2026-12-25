//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func TestClaudeEffortReachesGeminiOnAntigravity(t *testing.T) {
	const adaptive = `"thinking":{"type":"adaptive"},`
	effort := func(effort string) string {
		return adaptive + `"output_config":{"effort":"` + effort + `"},`
	}
	for name, test := range map[string]struct{ model, setting, sent, thinking string }{
		"low":                           {"gemini-3-flash", effort("low"), "gemini-3-flash", `{"includeThoughts":true,"thinkingLevel":"low"}`},
		"high":                          {"gemini-3-flash", effort("high"), "gemini-3-flash", `{"includeThoughts":true,"thinkingLevel":"high"}`},
		"more than the model has":       {"gemini-3-flash", effort("max"), "gemini-3-flash", `{"includeThoughts":true,"thinkingLevel":"high"}`},
		"a budget":                      {"gemini-3-flash", `"thinking":{"type":"enabled","budget_tokens":2048},`, "gemini-3-flash", `{"includeThoughts":true,"thinkingLevel":"medium"}`},
		"nothing but thinking":          {"gemini-3-flash", adaptive, "gemini-3-flash", `{"includeThoughts":true,"thinkingBudget":-1}`},
		"a model named low stays low":   {"gemini-3.1-pro-low", effort("high"), "gemini-3.1-pro-low", `{"includeThoughts":true,"thinkingLevel":"low"}`},
		"a model named high goes lower": {"gemini-3.6-flash-high", effort("medium"), "gemini-3.6-flash-high", `{"includeThoughts":true,"thinkingLevel":"medium"}`},
		"3.1 Pro, low":                  {"gemini-3.1-pro-high", effort("low"), "gemini-pro-agent", `{"includeThoughts":true,"thinkingBudget":1024}`},
		"3.1 Pro, high":                 {"gemini-3.1-pro-high", effort("high"), "gemini-pro-agent", `{"includeThoughts":true,"thinkingBudget":-1}`},
		"2.5 Flash, low":                {"gemini-2.5-flash", effort("low"), "gemini-2.5-flash", `{"includeThoughts":true,"thinkingBudget":1024}`},
		"a variant for the effort":      {"gemini-3.8-flash", effort("medium"), "gemini-3.8-flash-medium", `{"includeThoughts":true,"thinkingLevel":"medium"}`},
		"no thinking":                   {"gemini-3-flash", "", "gemini-3-flash", ""},
		"thinking off":                  {"gemini-3.8-flash", `"thinking":{"type":"disabled"},"output_config":{"effort":"high"},`, "gemini-3.8-flash-low", ""},
		"Claude has its own rule":       {"claude-opus-4-6-thinking", effort("low"), "claude-opus-4-6-thinking", `{"includeThoughts":true,"thinkingBudget":24576}`},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
				`data: {"response":{"candidates":[{"content":{"parts":[{"text":"Hi"}]},"finishReason":"STOP"}]}}` + "\n\n"))}}
			account := newAntigravityCompatAccount(AccountTypeOAuth)
			account.Credentials["model_mapping"] = map[string]any{
				"gemini-3-flash": "gemini-3-flash", "gemini-3.1-pro-low": "gemini-3.1-pro-low", "gemini-3.6-flash-high": "gemini-3.6-flash-high",
				"gemini-3.1-pro-high": "gemini-pro-agent", "gemini-2.5-flash": "gemini-2.5-flash", "claude-opus-4-6-thinking": "claude-opus-4-6-thinking",
				"gemini-3.8-flash-low": "gemini-3.8-flash-low", "gemini-3.8-flash-medium": "gemini-3.8-flash-medium", "gemini-3.8-flash-high": "gemini-3.8-flash-high",
			}
			body := []byte(`{"model":"` + test.model + `",` + test.setting + `"max_tokens":32000,"messages":[{"role":"user","content":"Hi"}]}`)
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", body)

			_, err := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream).Forward(context.Background(), c, account, body, false)

			require.NoError(t, err)
			sent := gjson.ParseBytes(upstream.lastBody)
			require.Equal(t, test.sent, sent.Get("model").Str)
			thinking := sent.Get("request.generationConfig.thinkingConfig").Raw
			if test.thinking == "" {
				require.Empty(t, thinking)
				return
			}
			require.JSONEq(t, test.thinking, thinking)
		})
	}
}
