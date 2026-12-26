//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/stretchr/testify/require"
)

func runAccountTest(t *testing.T, account *Account, reply string) (output string, err error) {
	t.Helper()
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(reply)),
	}}
	account.ID, account.Status = 1, StatusActive
	if account.Type == "" {
		account.Type = AccountTypeAPIKey
		account.Credentials = map[string]any{"api_key": "sk-test", "base_url": "https://provider.example.test"}
	}
	svc := &AccountTestService{
		accountRepo:               &mockAccountRepoForGemini{accountsByID: map[int64]*Account{1: account}},
		httpUpstream:              upstream,
		cfg:                       &config.Config{},
		antigravityGatewayService: &AntigravityGatewayService{httpUpstream: upstream, tokenProvider: &AntigravityTokenProvider{}},
	}
	c, recorder := newTestContext()
	err = svc.TestAccountConnection(c, 1, "", "", "")
	return recorder.Body.String(), err
}

func accountTestKinds() map[string]func() *Account {
	return map[string]func() *Account{
		"claude": func() *Account { return &Account{Platform: PlatformAnthropic} },
		"gemini": func() *Account { return &Account{Platform: PlatformGemini} },
		"antigravity": func() *Account {
			return &Account{Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: map[string]any{
				"access_token": "token", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339), "project_id": "project",
			}}
		},
		"responses": func() *Account {
			return &Account{Platform: PlatformOpenAI, Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: true}}
		},
		"chat": func() *Account {
			return &Account{Platform: PlatformOpenAI, Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: false}}
		},
	}
}

// A test that passes also clears the error and the limits of the account, and brings it back
// into service. Providers report many errors with status 200.
func TestAccountTest_ReportsAnErrorThatComesWithStatus200(t *testing.T) {
	const reason = "insufficient balance"
	replies := map[string]map[string]string{
		"": { // in every format
			"error as JSON":     `{"error":{"message":"` + reason + `"}}`,
			"error of MiniMax":  "\n" + `{"base_resp":{"status_code":1008,"status_msg":"` + reason + `"},"choices":null}`,
			"web page":          "<!DOCTYPE html><title>" + reason + "</title>",
			"nothing":           "",
			"only the end mark": "data: [DONE]\n\n",
		},
		"gemini": {
			"error in the stream": `data: {"error":{"code":429,"message":"` + reason + `"}}` + "\n\n",
			"cut off":             `data: {"candidates":[{"content":{"parts":[{"text":"hel"}]}}]}` + "\n\n",
		},
		"antigravity": {
			"error in the stream": `data: {"error":{"code":429,"message":"` + reason + `"}}` + "\n\n",
			"cut off":             `data: {"response":{"candidates":[{"content":{"parts":[{"text":"hel"}]}}]}}` + "\n\n",
		},
		"responses": {
			"error in the stream":    `data: {"type":"error","code":"insufficient_quota","message":"` + reason + `","param":null}` + "\n\n",
			"error without an event": `data: {"error":{"code":402,"message":"` + reason + `"}}` + "\n\n",
		},
		"chat": {
			"error in the stream":         `data: {"error":{"message":"` + reason + `"}}` + "\n\ndata: [DONE]\n\n",
			"error as text":               `data: {"error":"` + reason + `"}` + "\n\ndata: [DONE]\n\n",
			"error in the last chunk":     `data: {"choices":[{"delta":{"content":"hel"},"finish_reason":"error","error":{"message":"` + reason + `"}}]}` + "\n\ndata: [DONE]\n\n",
			"error in place of the text":  `data: {"choices":[{"delta":{"content":"` + reason + `"},"finish_reason":"error_finish"}]}` + "\n\ndata: [DONE]\n\n",
			"broken off by the provider":  `data: {"choices":[{"delta":{"content":"hel"},"finish_reason":"insufficient_system_resource"}]}` + "\n\ndata: [DONE]\n\n",
			"no answer before the end":    `data: {"choices":[],"usage":{"total_tokens":0}}` + "\n\ndata: [DONE]\n\n",
			"cut off after the first few": `data: {"choices":[{"delta":{"content":"hel"}}]}` + "\n\n",
		},
	}
	for kind, newAccount := range accountTestKinds() {
		for _, format := range []string{"", kind} {
			for name, reply := range replies[format] {
				t.Run(kind+"/"+name, func(t *testing.T) {
					output, err := runAccountTest(t, newAccount(), reply)

					require.Error(t, err)
					require.NotContains(t, output, `"success":true`)
					if strings.Contains(reply, reason) {
						require.Contains(t, output, reason, "the operator needs the provider's words")
					}
				})
			}
		}
	}
}

func TestAccountTest_StillPassesOnAnAnswer(t *testing.T) {
	replies := map[string][]string{
		"claude": {claudeProbeStart + claudeProbeText + claudeProbeTerminal + claudeProbeStop},
		"gemini": {
			`data: {"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"STOP"}]}` + "\n\n",
			`data: {"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}` + "\n\ndata: [DONE]\n\n",
		},
		"antigravity": {`data: {"response":{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}]}}` + "\n\n"},
		"responses":   {": keep-alive\n\ndata: {\"type\":\"response.completed\"}\n\n"},
		"chat": {
			"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}],\"error\":null}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n",
		},
	}
	for kind, newAccount := range accountTestKinds() {
		for _, reply := range replies[kind] {
			output, err := runAccountTest(t, newAccount(), reply)
			require.NoError(t, err, reply)
			require.Contains(t, output, `"success":true`)
		}
	}
}

func TestAccountTest_ShowsWhyGoogleDeclinedThePrompt(t *testing.T) {
	for _, kind := range []string{"gemini", "antigravity"} {
		output, err := runAccountTest(t, accountTestKinds()[kind](), `data: {"promptFeedback":{"blockReason":"SAFETY"}}`+"\n\n")
		require.NoError(t, err, "the account works")
		require.Contains(t, output, "Gemini blocked the prompt (SAFETY)")
	}
}
