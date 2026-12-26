//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// cannedUpstream answers every request with the same status, type and body.
type cannedUpstream struct {
	service.HTTPUpstream
	status      int
	contentType string
	body        io.Reader
}

func (u *cannedUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return &http.Response{
		StatusCode: u.status,
		Header:     http.Header{"Content-Type": []string{u.contentType}},
		Body:       io.NopCloser(u.body),
	}, nil
}

func (u *cannedUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func apiKeyAccount(platform string, credentials, extra map[string]any) service.Account {
	credentials["api_key"] = "sk-test"
	credentials["base_url"] = "https://upstream.example"
	return service.Account{
		ID: 1, Name: "upstream", Platform: platform, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: credentials, Extra: extra,
	}
}

func responsesAPIAccount() service.Account {
	return apiKeyAccount(service.PlatformOpenAI, map[string]any{}, nil)
}

func chatOnlyAccount() service.Account {
	return apiKeyAccount(service.PlatformOpenAI, map[string]any{}, map[string]any{
		openai_compat.ExtraKeyResponsesMode: string(openai_compat.ResponsesSupportModeForceChatCompletions),
	})
}

// serveOpenAI sends one request through the real handler with a single account.
func serveOpenAI(t *testing.T, path, body string, account service.Account, upstream *cannedUpstream) *httptest.ResponseRecorder {
	t.Helper()
	return serveOpenAIWithOps(t, path, body, account, upstream, nil)
}

func serveOpenAIWithOps(t *testing.T, path, body string, account service.Account, upstream *cannedUpstream, ops *service.OpsService, configure ...func(*OpenAIGatewayHandler)) *httptest.ResponseRecorder {
	t.Helper()
	return serveOpenAIAccounts(t, path, body, []service.Account{account}, upstream, ops, configure...)
}

func serveOpenAIAccounts(t *testing.T, path, body string, accounts []service.Account, upstream service.HTTPUpstream, ops *service.OpsService, configure ...func(*OpenAIGatewayHandler)) *httptest.ResponseRecorder {
	t.Helper()
	return send(openAIRoutes(t, accounts, upstream, ops, configure...), path, body)
}

func send(routes http.Handler, path, body string, headers ...string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	routes.ServeHTTP(rec, req)
	return rec
}

func sendAsCodex(routes http.Handler, body string) *httptest.ResponseRecorder {
	return send(routes, "/v1/responses", body, "User-Agent", "codex_exec/0.180.0 (Mac OS 27.2.1; arm64)", "Originator", "codex_exec")
}

func openAIRoutes(t *testing.T, accounts []service.Account, upstream service.HTTPUpstream, ops *service.OpsService, configure ...func(*OpenAIGatewayHandler)) http.Handler {
	t.Helper()
	if gin.Mode() != gin.TestMode { // parallel tests share it
		gin.SetMode(gin.TestMode)
	}

	handler := newOpenAIResponsesTestHandlerForAccounts(t, upstream, accounts)
	handler.cfg.Gateway.UpstreamResponseReadMaxBytes = 4096
	handler.maxAccountSwitches = len(accounts) - 1
	free := func(context.Context, int64, int, string) (bool, error) { return true, nil }
	handler.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(&concurrencyCacheMock{
		acquireUserSlotFn: free, acquireAccountSlotFn: free,
	}), SSEPingFormatComment, time.Second)
	for _, apply := range configure {
		apply(handler)
	}

	groupID := int64(3131)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops), func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
			ID: 99, GroupID: &groupID, User: &service.User{ID: 100},
			Group: &service.Group{ID: groupID, Platform: accounts[0].Platform, AllowMessagesDispatch: true},
		})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 1})
	})
	router.POST("/v1/responses", handler.Responses)
	router.POST("/v1/chat/completions", handler.ChatCompletions)
	router.POST("/v1/messages", handler.Messages)
	return router
}

func TestJSONErrorReplyIsNotFollowedByAnEvent(t *testing.T) {
	codexOnly := service.Account{
		ID: 1, Name: "codex", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "token"},
		Extra:       map[string]any{"codex_cli_only": true},
	}
	const responses = `{"model":"gpt-5.4","input":"hi"}`
	const chat = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hi"}]}`
	const streamedResponses = `{"model":"gpt-5.4","input":"hi","stream":true}`
	const streamedChat = `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	tests := []struct {
		name    string
		path    string
		body    string
		account service.Account
		status  int
		message string
	}{
		{"responses, account limited to Codex", "/v1/responses", responses, codexOnly, http.StatusForbidden, "This account only allows Codex official clients"},
		{"streamed responses, account limited to Codex", "/v1/responses", streamedResponses, codexOnly, http.StatusForbidden, "This account only allows Codex official clients"},
		{"chat, account limited to Codex", "/v1/chat/completions", chat, codexOnly, http.StatusForbidden, "This account only allows Codex official clients"},
		{"streamed chat, account limited to Codex", "/v1/chat/completions", streamedChat, codexOnly, http.StatusForbidden, "This account only allows Codex official clients"},
		{"responses, upstream answer too large", "/v1/responses", responses, responsesAPIAccount(), http.StatusBadGateway, "Upstream response too large"},
		{"chat, upstream answer too large", "/v1/chat/completions", chat, chatOnlyAccount(), http.StatusBadGateway, "Upstream response too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveOpenAI(t, tt.path, tt.body, tt.account, &cannedUpstream{
				status: http.StatusOK, contentType: "application/json", body: strings.NewReader(strings.Repeat("x", 5000)),
			})

			require.Equal(t, tt.status, rec.Code)
			require.True(t, gjson.Valid(rec.Body.String()), "not JSON: %s", rec.Body.String())
			require.Equal(t, tt.message, gjson.Get(rec.Body.String(), "error.message").String())
		})
	}
}
