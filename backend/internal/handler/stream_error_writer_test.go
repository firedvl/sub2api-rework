//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// busyFirst makes a request wait long enough for a few pings.
func busyFirst(h *OpenAIGatewayHandler) {
	var attempts atomic.Int32
	cache := &concurrencyCacheMock{
		acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) {
			return attempts.Add(1) > 1, nil
		},
		acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
	}
	h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatComment, 30*time.Millisecond)
}

// A client that waited for a free slot must still learn why its request failed.
func TestErrorAfterWaitingIsReadable(t *testing.T) {
	const tooLong = `{"error":{"message":"prompt is too long","type":"invalid_request_error"}}`
	const chat = `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	const responses = `{"model":"gpt-5.4","input":"hi","stream":true}`
	codexOnly := service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "token"},
		Extra:       map[string]any{"codex_cli_only": true},
	}
	passthrough := responsesAPIAccount()
	passthrough.Extra = map[string]any{"openai_passthrough": true}
	tests := []struct {
		name, path, body string
		account          service.Account
		event, message   string
	}{
		{"chat", "/v1/chat/completions", chat, chatOnlyAccount(), "error", "prompt is too long"},
		{"chat from a responses upstream", "/v1/chat/completions", chat, responsesAPIAccount(), "error", "prompt is too long"},
		{"chat rejected by the gateway", "/v1/chat/completions", chat, codexOnly, "error", "This account only allows Codex official clients"},
		{"responses", "/v1/responses", responses, responsesAPIAccount(), "response.failed", "prompt is too long"},
		{"responses, passthrough", "/v1/responses", responses, passthrough, "response.failed", "prompt is too long"},
		{"responses from a chat upstream", "/v1/responses", responses, chatOnlyAccount(), "response.failed", "prompt is too long"},
		{"responses rejected by the gateway", "/v1/responses", responses, codexOnly, "response.failed", "This account only allows Codex official clients"},
		{"messages from a responses upstream", "/v1/messages", messagesRequest(true), responsesAPIAccount(), "error", "prompt is too long"},
		{"messages from a claude upstream", "/v1/messages", messagesRequest(true), nativeClaudeAccount(), "error", "prompt is too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveOpenAIWithOps(t, tt.path, tt.body, tt.account, &cannedUpstream{
				status: http.StatusBadRequest, contentType: "application/json", body: strings.NewReader(tooLong),
			}, nil, busyFirst)

			require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"), "the request should have waited")
			events := messagesEvents(t, strings.TrimLeft(rec.Body.String(), ":\n"))
			require.Len(t, events, 1, rec.Body.String())
			require.Equal(t, tt.event, events[0].name)
			reported := gjson.Get(events[0].data, "error")
			if tt.event == "response.failed" {
				reported = gjson.Get(events[0].data, "response.error")
			}
			require.Equal(t, tt.message, reported.Get("message").String())
		})
	}
}

func TestLateErrorBecomesAnEvent(t *testing.T) {
	const started = "data: {\"type\":\"ping\"}\n\n"
	start := func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString(started)
	}
	tests := []struct {
		name   string
		handle gin.HandlerFunc
		status int
		body   string
	}{
		{"before the stream", func(c *gin.Context) { c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "no"}}) },
			http.StatusBadRequest, `{"error":{"message":"no"}}`},
		{"after the stream began", func(c *gin.Context) {
			start(c)
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "no"}})
		}, http.StatusOK, started + "event: error\ndata: {\"error\":{\"message\":\"no\"}}\n\n"},
		{"the header changed after the stream began", func(c *gin.Context) {
			start(c)
			c.Header("Content-Type", "application/json; charset=utf-8")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "no"}})
		}, http.StatusOK, started + "event: error\ndata: {\"error\":{\"message\":\"no\"}}\n\n"},
		{"the stream began with an empty flush", func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			c.Writer.Flush()
			c.Header("Content-Type", "application/json; charset=utf-8")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "no"}})
		}, http.StatusOK, "event: error\ndata: {\"error\":{\"message\":\"no\"}}\n\n"},
		{"a JSON reply that was kept alive with spaces", func(c *gin.Context) {
			c.Header("Content-Type", "application/json; charset=utf-8")
			_, _ = c.Writer.WriteString(" ")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "no"}})
		}, http.StatusOK, ` {"error":{"message":"no"}}`},
		{"upstream body over several lines", func(c *gin.Context) {
			start(c)
			c.Data(http.StatusTooManyRequests, "application/json", []byte("{\n  \"error\": {\n    \"message\": \"slow down\"\n  }\n}\n"))
		}, http.StatusOK, started + "event: error\ndata: {\"error\":{\"message\":\"slow down\"}}\n\n"},
		{"upstream sent a web page", func(c *gin.Context) {
			start(c)
			c.Data(http.StatusBadGateway, "text/html", []byte("<html>\n</html>"))
		}, http.StatusOK, started + "event: error\ndata: {\"error\":{\"message\":\"Upstream request failed\",\"type\":\"upstream_error\"},\"type\":\"error\"}\n\n"},
		{"stream goes on", func(c *gin.Context) {
			start(c)
			c.Status(http.StatusOK)
			_, _ = c.Writer.WriteString("data: {}\n\n")
		}, http.StatusOK, started + "data: {}\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := gin.New()
			var outer, inner gin.ResponseWriter
			router.Use(func(c *gin.Context) {
				outer = c.Writer
				c.Next()
				inner = c.Writer
			}, OpsErrorLoggerMiddleware(nil))
			router.POST("/v1/messages", tt.handle)

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", nil))

			require.Equal(t, tt.status, rec.Code)
			require.Equal(t, tt.body, rec.Body.String())
			require.Same(t, outer, inner, "the writer must be restored")
		})
	}
}
