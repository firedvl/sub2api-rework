//go:build unit

package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	editFields   = `"path":{"type":"string"},"old":{"type":"string"},"new":{"type":"string"}`
	editSchema   = `{"type":"object","properties":{` + editFields + `},"required":["path","old","new"],"additionalProperties":false}`
	verdictOrder = `"why":{"type":"string"},"answer":{"type":"string"}`
	orderSchema  = `{"type":"object","properties":{` + verdictOrder + `},"required":["why","answer"],"additionalProperties":false}`
)

// GPT reads and writes fields in the order of the schema: the old text before the new
// one, the reason before the answer.
func TestGPTGetsTheFieldsInTheClientsOrder(t *testing.T) {
	ctx := context.Background()
	const (
		claude = `{"model":"gpt-5.4","max_tokens":1000,"tools":[{"name":"edit","input_schema":` + editSchema + `}],"output_config":{"format":{"type":"json_schema","schema":` + orderSchema + `}},"messages":[{"role":"user","content":"Hi"}]}`
		chat   = `{"model":"gpt-5.4","tools":[{"type":"function","function":{"name":"edit","parameters":` + editSchema + `}}],"response_format":{"type":"json_schema","json_schema":{"name":"n","strict":true,"schema":` + orderSchema + `}},"messages":[{"role":"user","content":"Hi"}]}`
		codex  = `{"model":"gpt-5.4","instructions":"x","tools":[{"type":"function","name":"edit","strict":false,"parameters":` + editSchema + `}],"text":{"format":{"type":"json_schema","name":"n","strict":true,"schema":` + orderSchema + `}},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Hi"}]}]}`
	)
	for name, account := range map[string]*Account{
		"ChatGPT sign-in": {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "t", "chatgpt_account_id": "a"}},
		"OpenAI key":      {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}, Extra: map[string]any{"openai_responses_mode": "force_responses"}},
		"Grok":            {ID: 1, Platform: PlatformGrok, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}},
	} {
		for client, body := range map[string]string{"Claude Code": claude, "a Chat client": chat, "Codex": codex} {
			t.Run(client+" on "+name, func(t *testing.T) {
				upstream := &partsUpstream{}
				svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
				c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/responses", []byte(body))
				var err error
				switch body {
				case claude:
					_, err = svc.ForwardAsAnthropic(ctx, c, account, []byte(body), "", "")
				case chat:
					_, err = svc.ForwardAsChatCompletions(ctx, c, account, []byte(body), "", "")
				default:
					_, err = svc.Forward(ctx, c, account, []byte(body))
				}
				require.NoError(t, err)
				require.Contains(t, string(upstream.body), editFields)
				require.Contains(t, string(upstream.body), verdictOrder)
			})
		}
	}
}

func TestWebSocketRequestsKeepTheClientsFieldOrder(t *testing.T) {
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			completed := []string{`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`}
			upstream := newScriptedWSUpstream(t, completed, completed)
			// The gateway removes "uniqueItems", for which it decodes the whole request.
			request := `{"type":"response.create","model":"gpt-5.4","store":false,"tools":[{"type":"function","name":"edit","parameters":` + editSchema + `}],` +
				`"text":{"format":{"type":"json_schema","name":"n","schema":` + strings.Replace(orderSchema, `"required"`, `"uniqueItems":true,"required"`, 1) + `}},"input":[]}`

			session := openErrorTurnSession(t, mode, upstream, request)
			session.receive("response.completed")
			session.send(`{"type":"response.create","model":"gpt-5.4","store":false,"input":[]}`) // the tools are known
			session.receive("response.completed")

			upstream.mu.Lock()
			defer upstream.mu.Unlock()
			sent := upstream.requests[0].payload
			require.NotContains(t, sent, "uniqueItems")
			require.Contains(t, sent, editFields)
			require.Contains(t, sent, verdictOrder)
			if again := gjson.Get(upstream.requests[1].payload, "tools"); again.Exists() {
				require.Equal(t, gjson.Get(sent, "tools").Raw, again.Raw, "other bytes would void the prompt cache")
			}
		})
	}
}
