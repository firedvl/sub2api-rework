//go:build unit

package handler

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Codex shortens a chat that no longer fits by itself, but only if the error has the code
// context_length_exceeded. Before version 0.169 it looked for it only in a stream. After
// status 413 it sends the same request five more times.
func TestCodexLearnsThatTheContextIsFull(t *testing.T) {
	const (
		openAIWords = "Your input exceeds the context window of this model. Please adjust your input and try again."
		openAI      = `{"code":"context_length_exceeded","message":"` + openAIWords + `","type":"invalid_request_error","param":"input"}`
		created     = "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n"
		broken      = "event: error\ndata: {\"type\":\"error\",\"error\":" + openAI + "}\n\n"
		failed      = "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"status\":\"failed\",\"error\":" + openAI + "}}\n\n"
		relayed     = "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"status\":\"failed\",\"error\":{\"code\":\"upstream_error\",\"message\":\"" + openAIWords + "\"}}}\n\n"
		chatWords   = "This model's maximum context length is 128000 tokens. However, your messages resulted in 150000 tokens."
		chat        = `{"error":{"message":"` + chatWords + `","type":"invalid_request_error","code":null}}`
		grokWords   = "This model's maximum prompt length is 131072 but the request contains 537812 tokens."
		kimiWords   = "Invalid request: Your request exceeded model token limit: 262144 (requested: 291351)"
		kimi        = `{"type":"error","error":{"type":"invalid_request_error","message":"` + kimiWords + `"}}`
		claudeWords = "prompt is too long: 213462 tokens > 200000 maximum"
		claude      = `{"type":"error","error":{"type":"invalid_request_error","message":"` + claudeWords + `"},"request_id":"req_1"}`
		googleWords = "The input token count (1196265) exceeds the maximum number of tokens allowed (1048576)."
		google      = `{"error":{"code":400,"message":"` + googleWords + `","status":"INVALID_ARGUMENT"}}`
		tooLarge    = `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`
		googleLarge = "Request payload size exceeds the limit: 20971520 bytes."
		gatewaySays = "Request payload is too large"
	)
	chatGPT := service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "token", "chatgpt_account_id": "account"},
	}
	passthrough := responsesAPIAccount()
	passthrough.Extra = map[string]any{"openai_passthrough": true}
	claudeKey := service.Account{Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"}}
	bedrock := service.Account{Platform: service.PlatformAnthropic, Type: service.AccountTypeBedrock, Credentials: map[string]any{"auth_mode": "apikey", "api_key": "key", "aws_region": "us-east-1"}}

	for _, tt := range []struct {
		name          string
		account       service.Account
		model         string
		status        int
		reply, reason string
	}{
		{"OpenAI refuses", responsesAPIAccount(), "gpt-5.4", 400, `{"error":` + openAI + `}`, openAIWords},
		{"OpenAI refuses in the stream", responsesAPIAccount(), "gpt-5.4", 200, created + broken + failed, openAIWords},
		{"another gateway refuses in the stream", responsesAPIAccount(), "gpt-5.4", 200, created + relayed, openAIWords},
		{"passthrough", passthrough, "gpt-5.4", 400, `{"error":` + openAI + `}`, openAIWords},
		{"passthrough, in the stream", passthrough, "gpt-5.4", 200, created + broken + failed, openAIWords},
		{"passthrough, another gateway in the stream", passthrough, "gpt-5.4", 200, created + relayed, openAIWords},
		{"ChatGPT", chatGPT, "gpt-5.4", 400, `{"error":` + openAI + `}`, openAIWords},
		{"ChatGPT, in the stream", chatGPT, "gpt-5.4", 200, created + failed, openAIWords},
		{"chat-only provider", chatOnlyAccount(), "gpt-5.4", 400, chat, chatWords},
		{"chat-only provider fails", chatOnlyAccount(), "gpt-5.4", 500, chat, chatWords},
		{"chat-only provider, in the stream", chatOnlyAccount(), "gpt-5.4", 200, "data: " + chat + "\n\n", chatWords},
		{"Grok", apiKeyAccount(service.PlatformGrok, map[string]any{}, nil), "grok-4.5", 400, `{"code":"Client specified an invalid argument","error":"` + grokWords + `"}`, grokWords},
		{"Kimi", nativeClaudeAccount(), "gpt-5.4", 400, kimi, kimiWords},
		{"Kimi, in the stream", nativeClaudeAccount(), "gpt-5.4", 200, "event: error\ndata: " + kimi + "\n\n", kimiWords},
		{"Claude", claudeKey, "claude-sonnet-4-6", 400, claude, claudeWords},
		{"Claude, in the stream", claudeKey, "claude-sonnet-4-6", 200, "event: error\ndata: " + claude + "\n\n", claudeWords},
		{"Bedrock", bedrock, "claude-sonnet-4-6", 400, `{"message":"Input is too long for requested model."}`, "Input is too long for requested model."},
		{"Gemini", geminiGroupAccounts()["Gemini"], "gemini-3.1-pro-high", 400, google, googleWords},
		{"Antigravity", geminiGroupAccounts()["Antigravity"], "gemini-3.1-pro-high", 400, google, googleWords},
		// Too many bytes, mostly from images. A shorter chat helps here as well.
		{"OpenAI, too large", responsesAPIAccount(), "gpt-5.4", 413, `{"error":{"message":"Too large"}}`, gatewaySays},
		{"passthrough, too large", passthrough, "gpt-5.4", 413, `{"error":{"message":"Too large"}}`, gatewaySays},
		{"chat-only provider, too large", chatOnlyAccount(), "gpt-5.4", 413, `{"error":{"message":"Too large"}}`, gatewaySays},
		{"Kimi, too large", nativeClaudeAccount(), "gpt-5.4", 413, tooLarge, gatewaySays},
		{"Claude, too large", claudeKey, "claude-sonnet-4-6", 413, tooLarge, "Request exceeds the maximum size"},
		{"Gemini, too large", geminiGroupAccounts()["Gemini"], "gemini-3.1-pro-high", 400, strings.Replace(google, googleWords, googleLarge, 1), googleLarge},
	} {
		request := func(stream bool) string {
			return fmt.Sprintf(`{"model":%q,"stream":%t,"input":"hi"}`, tt.model, stream)
		}
		routes := func(t *testing.T, waits bool, reply string) http.Handler {
			upstream := &refusingUpstream{cannedUpstream: cannedUpstream{status: tt.status, contentType: "text/event-stream"}, reply: reply}
			if strings.HasPrefix(reply, "{") {
				upstream.contentType = "application/json"
			}
			switch platform := tt.account.Platform; platform {
			case service.PlatformAnthropic, service.PlatformGemini, service.PlatformAntigravity:
				if platform == service.PlatformAntigravity {
					platform = service.PlatformGemini
				}
				if waits {
					return testGroup{platform: platform}.routes(t, upstream, tt.account, busyOnce())
				}
				return testGroup{platform: platform}.routes(t, upstream, tt.account)
			}
			if waits {
				return openAIRoutes(t, []service.Account{tt.account}, upstream, nil, busyFirst)
			}
			return openAIRoutes(t, []service.Account{tt.account}, upstream, nil)
		}
		for name, waits := range map[string]bool{tt.name: false, tt.name + ", after pings": true} {
			t.Run(name, func(t *testing.T) {
				rec := sendAsCodex(routes(t, waits, tt.reply), request(true))

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, "text/event-stream", rec.Result().Header.Get("Content-Type"))
				require.True(t, strings.HasSuffix(rec.Body.String(), "\n\n"))
				var failures []gjson.Result
				for _, line := range strings.Split(rec.Body.String(), "\n") {
					if data, ok := strings.CutPrefix(line, "data: "); ok && gjson.Get(data, "type").String() != "response.created" {
						failures = append(failures, gjson.Parse(data))
					}
				}
				require.Len(t, failures, 1, rec.Body.String())
				require.Equal(t, "response.failed", failures[0].Get("type").String())
				require.Equal(t, "context_length_exceeded", failures[0].Get("response.error.code").String())
				require.Equal(t, tt.reason, failures[0].Get("response.error.message").String())
			})
		}
		t.Run(tt.name+", without a stream", func(t *testing.T) {
			rec := sendAsCodex(routes(t, false, strings.TrimPrefix(tt.reply, "data: ")), request(false))

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "context_length_exceeded", gjson.Get(rec.Body.String(), "error.code").String(), rec.Body.String())
			require.Equal(t, tt.reason, gjson.Get(rec.Body.String(), "error.message").String())
		})
		if tt.status == http.StatusOK {
			continue
		}
		t.Run(tt.name+", another program", func(t *testing.T) {
			rec := send(routes(t, false, tt.reply), "/v1/responses", request(true))

			require.GreaterOrEqual(t, rec.Code, http.StatusBadRequest, "OpenAI's libraries raise an error only for this")
			require.Equal(t, tt.reason, gjson.Get(rec.Body.String(), "error.message").String(), rec.Body.String())
		})
	}
}
