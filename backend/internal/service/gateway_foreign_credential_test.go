//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// The Claude path calls Anthropic unless an API-key account has an address of its
// own. In a group with several providers, an account of another provider can end up
// there, and its credential must not go with it.
func TestClaudePathKeepsCredentialsWithTheirProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)

	account := func(platform, accountType string, credentials map[string]any) *Account {
		return &Account{ID: 25, Name: "pool", Platform: platform, Type: accountType, Concurrency: 1, Status: StatusActive, Schedulable: true, Credentials: credentials}
	}
	token := map[string]any{"access_token": "secret"}
	accounts := []struct {
		name    string
		account *Account
		host    string // empty: must not be used
	}{
		{"ChatGPT sign-in", account(PlatformOpenAI, AccountTypeOAuth, token), ""},
		{"ChatGPT setup token", account(PlatformOpenAI, AccountTypeSetupToken, token), ""},
		{"Grok sign-in", account(PlatformGrok, AccountTypeOAuth, token), ""},
		{"OpenAI key without an address", account(PlatformOpenAI, AccountTypeAPIKey, map[string]any{"api_key": "secret"}), ""},
		{"DeepSeek key without an address", account(PlatformDeepseek, AccountTypeAPIKey, map[string]any{"api_key": "secret"}), ""},

		{"relay key with its own address", account(PlatformDeepseek, AccountTypeAPIKey, map[string]any{"api_key": "secret", "base_url": "https://relay.example.com"}), "relay.example.com"},
		{"Anthropic key", account(PlatformAnthropic, AccountTypeAPIKey, map[string]any{"api_key": "secret"}), "api.anthropic.com"},
		{"Claude sign-in", account(PlatformAnthropic, AccountTypeOAuth, token), "api.anthropic.com"},
		{"Claude setup token", account(PlatformAnthropic, AccountTypeSetupToken, token), "api.anthropic.com"},
	}
	formats := map[string]func(s *GatewayService, c *gin.Context, account *Account) error{
		"/v1/messages": func(s *GatewayService, c *gin.Context, account *Account) error {
			parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"gpt-6-astra","max_tokens":64,"messages":[{"role":"user","content":"private"}]}`)), PlatformAnthropic)
			require.NoError(t, err)
			_, err = s.Forward(context.Background(), c, account, parsed)
			return err
		},
		"/v1/responses": func(s *GatewayService, c *gin.Context, account *Account) error {
			_, err := s.ForwardAsResponses(context.Background(), c, account, []byte(`{"model":"gpt-6-astra","input":"private"}`), nil)
			return err
		},
		"/v1/chat/completions": func(s *GatewayService, c *gin.Context, account *Account) error {
			_, err := s.ForwardAsChatCompletions(context.Background(), c, account, []byte(`{"model":"gpt-6-astra","messages":[{"role":"user","content":"private"}]}`), nil)
			return err
		},
		"/v1/messages/count_tokens": func(s *GatewayService, c *gin.Context, account *Account) error {
			parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"gpt-6-astra","messages":[{"role":"user","content":"private"}]}`)), PlatformAnthropic)
			require.NoError(t, err)
			return s.ForwardCountTokens(context.Background(), c, account, parsed)
		},
	}

	for _, tt := range accounts {
		for path, forward := range formats {
			t.Run(tt.name+path, func(t *testing.T) {
				upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`)),
				}}
				s := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, path, nil)

				err := forward(s, c, tt.account)

				if tt.host != "" {
					require.NotNil(t, upstream.lastReq)
					require.Equal(t, tt.host, upstream.lastReq.URL.Host)
					return
				}
				if upstream.lastReq != nil {
					t.Fatalf("the credential went to %s", upstream.lastReq.URL.Host)
				}
				if path == "/v1/messages/count_tokens" {
					require.NoError(t, err)
					require.Equal(t, http.StatusNotFound, rec.Code)
					return
				}
				// Another account may take over, and nothing is held against this one.
				var failover *UpstreamFailoverError
				require.True(t, errors.As(err, &failover), "%v", err)
				require.True(t, failover.ShouldRetryNextAccount())
				require.False(t, failover.RetryableOnSameAccount)
				require.Zero(t, rec.Body.Len())
				events := upstreamErrorEventsFromContext(t, c)
				require.Len(t, events, 1)
				require.Equal(t, int64(25), events[0].AccountID)
				require.Contains(t, events[0].Message, "gpt-6-astra")
			})
		}
	}
}
