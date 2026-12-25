//go:build unit

package service

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Google counts the thinking toward the limit too, so a limit that the client did not set
// leaves a long answer cut off, or empty.
func TestGoogleGetsTheAnswerLimitOfTheClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		messages  = `{"model":"MODEL",LIMIT"messages":[{"role":"user","content":"hi"}]}`
		responses = `{"model":"MODEL",LIMIT"input":"hi"}`
	)
	gemini := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1,
		Credentials: map[string]any{"api_key": "k"}}
	antigravity := newAntigravityCompatAccount(AccountTypeOAuth)
	antigravity.Credentials["model_mapping"] = map[string]any{"gemini-3.8-flash": "gemini-3.8-flash", "claude-opus-4-8": "claude-opus-4-8"}

	for _, test := range []struct {
		route, model, limit string
		want                int64
	}{
		{"Chat on Gemini", "gemini-3.8-flash", ``, 0},
		{"Chat on Gemini", "gemini-3.8-flash", `"reasoning_effort":"high",`, 0},
		{"Chat on Gemini", "gemini-3.8-flash", `"max_tokens":500,`, 500},
		{"Chat on Gemini", "gemini-3.8-flash", `"max_completion_tokens":128000,`, 65536},
		{"Messages on Gemini", "gemini-3.8-flash", `"max_tokens":500,`, 500},
		{"Messages on Gemini", "gemini-3.8-flash", `"max_tokens":128000,`, 65536},
		{"Chat on Antigravity", "gemini-3.8-flash", ``, 0},
		{"Chat on Antigravity", "claude-opus-4-8", ``, 64000},
		{"Chat on Antigravity", "claude-opus-4-8", `"max_tokens":500,`, 500},
		{"Responses on Antigravity", "gemini-3.8-flash", ``, 0},
		{"Responses on Antigravity", "gemini-3.8-flash", `"reasoning":{"effort":"high"},`, 0},
		{"Responses on Antigravity", "claude-opus-4-8", ``, 64000},
		{"Responses on Antigravity", "claude-opus-4-8", `"reasoning":{"effort":"xhigh"},`, 64000},
		{"Responses on Antigravity", "claude-opus-4-8", `"max_output_tokens":500,`, 500},
	} {
		t.Run(test.route+"/"+test.model+"/"+test.limit, func(t *testing.T) {
			format := messages
			if strings.HasPrefix(test.route, "Responses") {
				format = responses
			}
			body := []byte(strings.NewReplacer("MODEL", test.model, "LIMIT", test.limit).Replace(format))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			upstream := &partsUpstream{}
			toGemini := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}
			toAntigravity := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)

			var err error
			switch test.route {
			case "Chat on Gemini":
				_, err = toGemini.ForwardAsChatCompletions(context.Background(), c, gemini, body)
			case "Messages on Gemini":
				_, err = toGemini.Forward(context.Background(), c, gemini, body)
			case "Chat on Antigravity":
				_, err = toAntigravity.ForwardAsChatCompletions(context.Background(), c, antigravity, body, nil)
			case "Responses on Antigravity":
				_, err = toAntigravity.ForwardAsResponses(context.Background(), c, antigravity, body, nil)
			}
			require.NoError(t, err)

			request := gjson.ParseBytes(upstream.body)
			if inner := request.Get("request"); inner.Exists() {
				request = inner
			}
			limit := request.Get("generationConfig.maxOutputTokens")
			require.Equal(t, test.want > 0, limit.Exists(), limit.Raw)
			require.Equal(t, test.want, limit.Int())
		})
	}
}
