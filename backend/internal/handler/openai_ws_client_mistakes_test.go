//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// endOfWebSocketSession runs one session through the real proxy and returns its error.
// The provider refuses every connection with status 401.
func endOfWebSocketSession(t *testing.T, mode, firstMessage string, hooks *service.OpenAIWSIngressHooks) error {
	t.Helper()
	gin.SetMode(gin.TestMode)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(provider.Close)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	account := &service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": provider.URL},
		Extra:       map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": mode},
	}

	ended := make(chan error, 1)
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			ended <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = r
		ended <- gateway.ProxyResponsesWebSocketFromClient(r.Context(), c, conn, account, "sk-test", []byte(firstMessage), hooks)
	}))
	t.Cleanup(entry.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(entry.URL, "http"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.CloseNow() })
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
		t.Fatal("the session did not end")
		return nil
	}
}

// A failure counts against the account: after a few of them, most sessions of other users
// move to another account and lose their cached prompts. A program with a bug must not
// cause that.
func TestMistakesOfAWebSocketClientDoNotCountAgainstTheAccount(t *testing.T) {
	const request = `{"type":"response.create","model":"gpt-5.4","input":"hi"}`
	refuse := func(status coderws.StatusCode, reason string) *service.OpenAIWSIngressHooks {
		return &service.OpenAIWSIngressHooks{BeforeTurn: func(int) error {
			return service.NewOpenAIWSClientCloseError(status, reason, nil)
		}}
	}
	for _, tt := range []struct {
		name, message string
		hooks         *service.OpenAIWSIngressHooks
	}{
		{"not JSON", `{"type":`, nil},
		{"unknown type", `{"type":"session.close","model":"gpt-5.4"}`, nil},
		{"append", `{"type":"response.append","model":"gpt-5.4"}`, nil},
		{"no model", `{"type":"response.create","input":"hi"}`, nil},
		{"message ID instead of a response ID", `{"type":"response.create","model":"gpt-5.4","previous_response_id":"msg_1","input":"hi"}`, nil},
		{"user over the limit", request, refuse(coderws.StatusTryAgainLater, "too many concurrent requests, please retry later")},
		{"no credit", request, refuse(coderws.StatusPolicyViolation, "billing check failed")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := endOfWebSocketSession(t, service.OpenAIWSIngressModeCtxPool, tt.message, tt.hooks)

			var closed *service.OpenAIWSClientCloseError
			require.True(t, errors.As(err, &closed), "%v", err)
			require.False(t, shouldReportOpenAIWSProxyAccountFailure(err), "%v", err)
		})
	}
	for _, mode := range []string{service.OpenAIWSIngressModeCtxPool, service.OpenAIWSIngressModePassthrough} {
		t.Run("the provider refuses the key, "+mode, func(t *testing.T) {
			err := endOfWebSocketSession(t, mode, request, nil)

			require.Error(t, err)
			require.True(t, shouldReportOpenAIWSProxyAccountFailure(err), "%v", err)
		})
	}
	for _, reason := range []string{
		"upstream continuation connection is unavailable; please restart the conversation",
		"upstream websocket is busy, please retry later",
		"upstream websocket connect timeout",
		"upstream websocket read timeout; please reconnect",
		"upstream rate limit exceeded; please reconnect",
	} {
		require.True(t, shouldReportOpenAIWSProxyAccountFailure(service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, reason, nil)), reason)
	}
}
