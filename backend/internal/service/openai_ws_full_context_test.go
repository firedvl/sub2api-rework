package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Codex shortens a chat only after the code context_length_exceeded, over WebSockets too.
func TestCodexLearnsOverWebSocketsThatTheContextIsFull(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const words = "This model's maximum context length is 200000 tokens. However, you requested about 250000 tokens."

	for _, tt := range []struct {
		name          string
		status        int
		reply         string
		event, failed string
	}{
		{"refused", http.StatusBadRequest, `{"error":{"message":"` + words + `","code":400}}`, "error", "error"},
		{"refused with a server error", http.StatusInternalServerError, `{"error":{"message":"` + words + `","type":"server_error"}}`, "error", "error"},
		{"too many bytes", http.StatusRequestEntityTooLarge, `{"error":{"message":"` + words + `"}}`, "error", "error"},
		{"refused in the stream", http.StatusOK, `data: {"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"upstream_error","message":"` + words + `"}}}` + "\n\n", "response.failed", "response.error"},
		{"an error event only", http.StatusOK, `data: {"type":"error","error":{"message":"` + words + `"}}` + "\n\n", "response.failed", "response.error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: tt.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tt.reply))}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			account := &Account{ID: 112, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			payload := []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)
			var sent []string

			_, _ = svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, account, "sk-test", payload, len(payload), "gpt-5", "", "", "", "", 1, func(message []byte) error {
				sent = append(sent, string(message))
				return nil
			})

			require.Len(t, sent, 1)
			require.Equal(t, tt.event, gjson.Get(sent[0], "type").String())
			require.Equal(t, "context_length_exceeded", gjson.Get(sent[0], tt.failed+".code").String(), sent[0])
			require.Equal(t, words, gjson.Get(sent[0], tt.failed+".message").String())
			if tt.event == "error" {
				require.Equal(t, int64(http.StatusBadRequest), gjson.Get(sent[0], "status").Int(), "Codex repeats a request after a server error")
			}
		})
	}
}
