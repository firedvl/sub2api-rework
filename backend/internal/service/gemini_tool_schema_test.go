//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// One tool with a definition that Google does not take fails the whole request, so
// every client and every kind of account must send definitions in the form that fits.
func TestGoogleGetsToolDefinitionsItTakes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		// the map and its propertyNames are from Claude Code's own AskUserQuestion
		schema = `{"$defs":{"Filter":{"type":"object","properties":{"op":{"type":"string","const":"eq"}}}},"type":"object","required":["filter"],"properties":{
			"filter":{"$ref":"#/$defs/Filter"},"limit":{"anyOf":[{"type":"integer"},{"type":"null"}],"description":"Rows"},
			"answers":{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"string"}}}}`
		forGemini = `{"type":"object","required":["filter"],"properties":{
			"filter":{"type":"object","properties":{"op":{"type":"string","enum":["eq"]}}},"limit":{"anyOf":[{"type":"integer"},{"type":"null"}],"description":"Rows"},
			"answers":{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"string"},"description":"[Constraint: {\"additionalProperties\":{\"type\":\"string\"},\"propertyNames\":{\"type\":\"string\"}}]"}}}`

		// Anthropic's SDK helpers add the type to every tool
		messages  = `{"model":"MODEL","max_tokens":100,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"custom","name":"ask","input_schema":` + schema + `}]}`
		chat      = `{"model":"MODEL","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"ask","parameters":` + schema + `}}]}`
		responses = `{"model":"MODEL","store":false,"input":"hi","tools":[{"type":"function","name":"ask","parameters":` + schema + `}]}`
		native    = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"functionDeclarations":[{"name":"ask","parametersJsonSchema":` + schema + `}]}]}`
		answer    = `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`
	)
	send := func(t *testing.T, contentType, answer, model, body string, forward func(HTTPUpstream, *gin.Context, []byte) error) gjson.Result {
		t.Helper()
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(answer))}}
		sent := []byte(strings.Replace(body, "MODEL", model, 1))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(sent))
		require.NoError(t, forward(upstream, c, sent))
		return gjson.ParseBytes(upstream.lastBody)
	}

	account := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}
	for name, test := range map[string]struct {
		body    string
		forward func(*GeminiMessagesCompatService, *gin.Context, []byte) (*ForwardResult, error)
	}{
		"Messages": {messages, func(s *GeminiMessagesCompatService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.Forward(context.Background(), c, account, body)
		}},
		"Chat": {chat, func(s *GeminiMessagesCompatService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.ForwardAsChatCompletions(context.Background(), c, account, body)
		}},
		"Responses": {responses, func(s *GeminiMessagesCompatService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.ForwardAsResponses(context.Background(), c, account, body)
		}},
	} {
		t.Run("Gemini/"+name, func(t *testing.T) {
			got := send(t, "application/json", answer, "gemini-3.5-flash", test.body, func(upstream HTTPUpstream, c *gin.Context, body []byte) error {
				_, err := test.forward(&GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}, c, body)
				return err
			})
			tool := got.Get("tools.0.functionDeclarations.0")
			require.Equal(t, "ask", tool.Get("name").String())
			require.JSONEq(t, forGemini, tool.Get("parametersJsonSchema").Raw)
			require.False(t, tool.Get("parameters").Exists())
		})
	}

	antigravity := newAntigravityCompatAccount(AccountTypeOAuth)
	for name, test := range map[string]struct {
		body    string
		forward func(*AntigravityGatewayService, *gin.Context, []byte) (*ForwardResult, error)
	}{
		"Messages": {messages, func(s *AntigravityGatewayService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.Forward(context.Background(), c, antigravity, body, false)
		}},
		"Chat": {chat, func(s *AntigravityGatewayService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.ForwardAsChatCompletions(context.Background(), c, antigravity, body, nil)
		}},
		"Responses": {responses, func(s *AntigravityGatewayService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.ForwardAsResponses(context.Background(), c, antigravity, body, nil)
		}},
		"Gemini CLI": {native, func(s *AntigravityGatewayService, c *gin.Context, body []byte) (*ForwardResult, error) {
			return s.ForwardGemini(context.Background(), c, antigravity, "gemini-3.1-pro-high", "generateContent", false, body, false)
		}},
	} {
		t.Run("Antigravity/"+name, func(t *testing.T) {
			got := send(t, "text/event-stream", `data: {"response":`+answer+"}\n\n", "gemini-3.1-pro-high", test.body, func(upstream HTTPUpstream, c *gin.Context, body []byte) error {
				_, err := test.forward(newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream), c, body)
				return err
			})
			tool := got.Get("request.tools.0.functionDeclarations.0")
			require.Equal(t, "ask", tool.Get("name").String())
			require.JSONEq(t, `{"type":"object","properties":{"op":{"type":"string","enum":["eq"]}}}`, tool.Get("parameters.properties.filter").Raw)
			require.False(t, tool.Get("parametersJsonSchema").Exists())
			require.NotContains(t, tool.Raw, "$ref")
		})
	}
}
