//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestForwardCountTokens_VertexTokenNeverLeavesForAnthropic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", nil)
	body := []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`)

	upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"input_tokens":1}`)),
	}}
	svc := &GatewayService{
		cfg:                 &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}},
		httpUpstream:        upstream,
		rateLimitService:    &RateLimitService{},
		claudeTokenProvider: &ClaudeTokenProvider{tokenCache: &fakeGeminiTokenCache{token: "google-access-token"}},
	}
	account := &Account{
		ID: 304, Platform: PlatformAnthropic, Type: AccountTypeServiceAccount, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"service_account_json": `{"client_email":"gateway@example.iam.gserviceaccount.com","private_key":"unused","project_id":"example"}`,
		},
	}

	err := svc.ForwardCountTokens(context.Background(), c, account, &ParsedRequest{Body: NewRequestBodyRef(body), Model: "claude-sonnet-4-6"})

	require.NoError(t, err)
	require.Nil(t, upstream.lastReq, "the Google token must not be sent to the Anthropic API")
	require.Equal(t, http.StatusNotFound, rec.Code, "clients estimate locally after a 404")
}
