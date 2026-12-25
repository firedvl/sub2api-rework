//go:build unit

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type messagesServer func(t *testing.T, body string, upstream *cannedUpstream) *httptest.ResponseRecorder

// Claude Code shortens a chat that no longer fits by itself, but only if it reads
// Claude's own words. Every provider has other words for it.
func TestClaudeClientsLearnThatThePromptIsTooLong(t *testing.T) {
	const (
		openAI  = `{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model. Please adjust your input and try again.","type":"invalid_request_error","param":"input"}`
		opened  = "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n"
		failed  = "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"status\":\"failed\",\"error\":" + openAI + "}}\n\n"
		chat    = `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 150000 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`
		inside  = `{"error":{"message":"This endpoint's maximum context length is 200000 tokens. However, you requested about 250000 tokens.","code":400}}`
		kimi    = `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid request: Your request exceeded model token limit: 262144 (requested: 291351)"}}`
		google  = `{"error":{"code":400,"message":"The input token count (1196265) exceeds the maximum number of tokens allowed (1048576).","status":"INVALID_ARGUMENT"}}`
		claude  = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 213462 tokens > 200000 maximum"},"request_id":"req_1"}`
		bedrock = `{"message":"Input is too long for requested model."}`

		openAIWords = "prompt is too long: Your input exceeds the context window of this model. Please adjust your input and try again."
	)
	chatGPT := service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "token", "chatgpt_account_id": "account"},
	}
	onOpenAI := func(account service.Account) messagesServer {
		return func(t *testing.T, body string, upstream *cannedUpstream) *httptest.ResponseRecorder {
			return serveOpenAIWithOps(t, "/v1/messages", body, account, upstream, nil)
		}
	}
	onClaude := func(platform, kind, model string, credentials, extra map[string]any) messagesServer {
		return func(t *testing.T, body string, upstream *cannedUpstream) *httptest.ResponseRecorder {
			account := service.Account{Platform: platform, Type: kind, Credentials: credentials, Extra: extra}
			return serveClaudeHandler(t, "/v1/messages", strings.Replace(body, "gpt-5.4", model, 1), upstream, account)
		}
	}
	apiKey := map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"}
	passthrough := map[string]any{"anthropic_passthrough": true}
	antigravity := func(t *testing.T, _ string, upstream *cannedUpstream) *httptest.ResponseRecorder {
		reply, err := io.ReadAll(upstream.body)
		require.NoError(t, err)
		gateway := service.NewAntigravityGatewayService(nil, nil, nil, nil, nil, nil, nil, nil)
		router := gin.New()
		router.Use(OpsErrorLoggerMiddleware(nil))
		router.POST("/v1/messages", func(c *gin.Context) {
			_ = gateway.WriteMappedClaudeError(c, &service.Account{Platform: service.PlatformAntigravity}, upstream.status, "", reply)
		})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", nil))
		return rec
	}
	for _, tt := range []struct {
		name        string
		serve       messagesServer
		status      int
		reply, want string
	}{
		{"OpenAI refuses", onOpenAI(responsesAPIAccount()), 400, `{"error":` + openAI + `}`, openAIWords},
		{"OpenAI refuses in the stream", onOpenAI(responsesAPIAccount()), 200, opened + "event: error\ndata: {\"type\":\"error\",\"error\":" + openAI + "}\n\n" + failed, openAIWords},
		{"ChatGPT refuses", onOpenAI(chatGPT), 400, `{"error":` + openAI + `}`, openAIWords},
		{"ChatGPT refuses in the stream", onOpenAI(chatGPT), 200, opened + failed, openAIWords},
		{"chat-only provider refuses", onOpenAI(chatOnlyAccount()), 400, chat, "prompt is too long: 150000 tokens > 128000 maximum"},
		{"chat-only server fails", onOpenAI(chatOnlyAccount()), 500, chat, "prompt is too long: 150000 tokens > 128000 maximum"},
		{"Kimi refuses", onOpenAI(nativeClaudeAccount()), 400, kimi, "prompt is too long: 291351 tokens > 262144 maximum"},
		{"Kimi as a Claude account", onClaude(service.PlatformAnthropic, service.AccountTypeAPIKey, "claude-sonnet-4-6", apiKey, nil), 400, kimi, "prompt is too long: 291351 tokens > 262144 maximum"},
		{"Kimi as a Claude account, passthrough", onClaude(service.PlatformAnthropic, service.AccountTypeAPIKey, "claude-sonnet-4-6", apiKey, passthrough), 400, kimi, "prompt is too long: 291351 tokens > 262144 maximum"},
		{"Claude", onClaude(service.PlatformAnthropic, service.AccountTypeAPIKey, "claude-sonnet-4-6", apiKey, nil), 400, claude, "prompt is too long: 213462 tokens > 200000 maximum"},
		{"Bedrock", onClaude(service.PlatformAnthropic, service.AccountTypeBedrock, "claude-sonnet-4-6", map[string]any{"auth_mode": "apikey", "api_key": "key", "aws_region": "us-east-1"}, nil), 400, bedrock, "Input is too long for requested model."},
		{"Gemini", onClaude(service.PlatformGemini, service.AccountTypeAPIKey, "gemini-3-pro", apiKey, nil), 400, google, "prompt is too long: 1196265 tokens > 1048576 maximum"},
		{"Antigravity", antigravity, 400, google, "prompt is too long: 1196265 tokens > 1048576 maximum"},
	} {
		for _, stream := range []bool{true, false} {
			name := tt.name + map[bool]string{true: ", streaming", false: ""}[stream]
			t.Run(name, func(t *testing.T) {
				kind := "application/json"
				if tt.status == http.StatusOK {
					kind = "text/event-stream"
				}
				rec := tt.serve(t, messagesRequest(stream), &cannedUpstream{status: tt.status, contentType: kind, body: strings.NewReader(tt.reply)})

				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				require.Equal(t, "error", gjson.Get(rec.Body.String(), "type").String())
				require.Equal(t, "invalid_request_error", gjson.Get(rec.Body.String(), "error.type").String())
				require.Equal(t, tt.want, gjson.Get(rec.Body.String(), "error.message").String())
			})
		}
	}
	t.Run("a provider that reports it with status 200", func(t *testing.T) {
		streamed := serveOpenAI(t, "/v1/messages", messagesRequest(true), chatOnlyAccount(), &cannedUpstream{
			status: http.StatusOK, contentType: "text/event-stream", body: strings.NewReader("data: " + inside + "\n\n"),
		})
		whole := serveOpenAI(t, "/v1/messages", messagesRequest(false), chatOnlyAccount(), &cannedUpstream{
			status: http.StatusOK, contentType: "application/json", body: strings.NewReader(inside),
		})
		for _, rec := range []*httptest.ResponseRecorder{streamed, whole} {
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "prompt is too long: 250000 tokens > 200000 maximum", gjson.Get(rec.Body.String(), "error.message").String())
		}
	})
	t.Run("a client that got pings first", func(t *testing.T) {
		rec := serveOpenAIWithOps(t, "/v1/messages", messagesRequest(true), chatOnlyAccount(), &cannedUpstream{
			status: http.StatusBadRequest, contentType: "application/json", body: strings.NewReader(chat),
		}, nil, busyFirst)

		require.Equal(t, http.StatusOK, rec.Code, "the pings settle the status")
		require.True(t, strings.HasSuffix(rec.Body.String(), "\n\n"), "%q", rec.Body.String())
		events := messagesEvents(t, strings.TrimLeft(rec.Body.String(), ":\n"))
		require.Len(t, events, 1, rec.Body.String())
		require.Equal(t, "error", events[0].name)
		require.Equal(t, "invalid_request_error", gjson.Get(events[0].data, "error.type").String())
		require.Equal(t, "prompt is too long: 150000 tokens > 128000 maximum", gjson.Get(events[0].data, "error.message").String())
	})
	t.Run("other clients keep the provider's words", func(t *testing.T) {
		for path, body := range map[string]string{
			"/v1/chat/completions": `{"model":"gpt-5.4","messages":[{"role":"user","content":"hi"}]}`,
			"/v1/responses":        `{"model":"gpt-5.4","input":"hi"}`,
		} {
			rec := serveOpenAI(t, path, body, chatOnlyAccount(), &cannedUpstream{
				status: http.StatusBadRequest, contentType: "application/json", body: strings.NewReader(chat),
			})
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Contains(t, rec.Body.String(), "maximum context length is 128000 tokens", path)
		}
	})
}
