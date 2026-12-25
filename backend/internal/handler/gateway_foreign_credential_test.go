//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Accounts of two providers in one group list the same model, and no composite
// route says which provider serves it. The request then ends up on the Claude path,
// which must not send either credential to Anthropic.
func TestModelOfTwoProvidersKeepsCredentialsHome(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for path, body := range map[string]string{
		"/v1/responses":        `{"model":"gpt-6-astra","input":"private"}`,
		"/v1/chat/completions": `{"model":"gpt-6-astra","messages":[{"role":"user","content":"private"}]}`,
		"/v1/messages":         `{"model":"gpt-6-astra","max_tokens":64,"messages":[{"role":"user","content":"private"}]}`,
	} {
		t.Run(path, func(t *testing.T) {
			groupID := int64(70)
			group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformComposite, Status: service.StatusActive, RateMultiplier: 1}
			models := map[string]any{"gpt-6-astra": "gpt-6-astra"}
			accounts := []*service.Account{
				{ID: 81, Name: "chatgpt", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
					Credentials: map[string]any{"access_token": "secret", "model_mapping": models}},
				{ID: 82, Name: "deepseek", Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey,
					Credentials: map[string]any{"api_key": "secret", "model_mapping": models}},
			}
			for i, account := range accounts {
				account.Priority, account.Concurrency = i, 1
				account.Schedulable, account.Status = true, service.StatusActive
				account.AccountGroups = []service.AccountGroup{{AccountID: account.ID, GroupID: groupID}}
			}

			repo := &claudeOAuthPoolRepo{&anthropicAPIHandlerAccountRepo{accounts: accounts}}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			upstream := &claudeOAuthPoolUpstream{}
			gateway := service.NewGatewayService(repo, &fakeGroupRepo{group: group}, nil, nil, nil, nil, nil, nil, cfg,
				service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: accounts}, nil, nil, nil, nil), nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), nil, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billingCache.Stop)
			h := &GatewayHandler{gatewayService: gateway, billingCacheService: billingCache, cfg: cfg, maxAccountSwitches: 3, concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0), usageRecordWorkerPool: newUsageRecordTestPool(t)}

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, group))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 75, UserID: 76, GroupID: &groupID, Group: group, Status: service.StatusActive, User: &service.User{ID: 76, Concurrency: 10, Balance: 100}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 76, Concurrency: 10})

			switch path {
			case "/v1/responses":
				h.Responses(c)
			case "/v1/chat/completions":
				h.ChatCompletions(c)
			default:
				h.Messages(c)
			}

			require.Empty(t, upstream.ids, "credentials sent: %v", upstream.tokens)
			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			require.Contains(t, recorder.Body.String(), "invalid_request_error")
			require.Contains(t, recorder.Body.String(), "add a composite route")
			for _, account := range accounts {
				require.Equal(t, service.StatusActive, account.Status)
				require.True(t, account.Schedulable)
				require.Nil(t, account.TempUnschedulableUntil)
				require.Nil(t, account.RateLimitResetAt)
			}
		})
	}
}
