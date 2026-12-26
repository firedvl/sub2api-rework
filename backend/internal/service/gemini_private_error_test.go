//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiRequestErrorsKeepPrivateAddressesFromClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = true
	cfg.Security.URLAllowlist.UpstreamHosts = []string{"generativelanguage.googleapis.com"}
	account := &Account{
		ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "key", "base_url": "https://relay.internal.example"},
	}

	for name, forward := range map[string]func(*GeminiMessagesCompatService, *gin.Context) error{
		"Gemini client": func(s *GeminiMessagesCompatService, c *gin.Context) error {
			_, err := s.ForwardNative(context.Background(), c, account, "gemini-2.5-pro", "generateContent", false,
				[]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
			return err
		},
		"Claude client": func(s *GeminiMessagesCompatService, c *gin.Context) error {
			_, err := s.Forward(context.Background(), c, account,
				[]byte(`{"model":"gemini-2.5-pro","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`))
			return err
		},
		"Codex client": func(s *GeminiMessagesCompatService, c *gin.Context) error {
			_, err := s.ForwardAsResponses(context.Background(), c, account,
				[]byte(`{"model":"gemini-2.5-pro","input":"hi"}`))
			return err
		},
		"Chat client": func(s *GeminiMessagesCompatService, c *gin.Context) error {
			_, err := s.ForwardAsChatCompletions(context.Background(), c, account,
				[]byte(`{"model":"gemini-2.5-pro","messages":[{"role":"user","content":"hi"}]}`))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

			err := forward(NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, nil, nil, cfg), c)

			require.Error(t, err)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Contains(t, rec.Body.String(), "Upstream request failed")
			require.NotContains(t, rec.Body.String(), "relay.internal")
			require.Contains(t, c.GetString(OpsUpstreamErrorMessageKey), "relay.internal.example", "Ops must keep the cause")
		})
	}
}

func TestGeminiRequestErrorsStillNameTheClientsOwnMistake(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	cfg := &config.Config{}
	account := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "token", "project_id": "project"}}
	svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, NewGeminiTokenProvider(nil, nil, nil), nil, nil, nil, cfg)

	_, err := svc.ForwardNative(context.Background(), c, account, "gemini-2.5-pro", "generateContent", false, []byte(`{"contents":[`))

	require.Error(t, err)
	require.Contains(t, rec.Body.String(), "failed to parse gemini request")
}
