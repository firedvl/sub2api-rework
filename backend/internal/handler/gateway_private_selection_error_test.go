//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

var errDatabaseDown = errors.New("dial tcp 10.1.2.3:5432: connect: connection refused")

// databaseDownRepo fails to list the accounts of a group, and the scheduler has no snapshot of them either.
type databaseDownRepo struct{ service.AccountRepository }

func (databaseDownRepo) ListSchedulableByPlatform(context.Context, string) ([]service.Account, error) {
	return nil, errDatabaseDown
}

func (databaseDownRepo) ListSchedulableByPlatforms(context.Context, []string) ([]service.Account, error) {
	return nil, errDatabaseDown
}

func (databaseDownRepo) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]service.Account, error) {
	return nil, errDatabaseDown
}

func (databaseDownRepo) ListSchedulableByGroupIDAndPlatforms(context.Context, int64, []string) ([]service.Account, error) {
	return nil, errDatabaseDown
}

func (databaseDownRepo) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return nil, nil
}

func TestADatabaseThatIsDownDoesNotShowItsAddressToAPIClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.Scheduling.DbFallbackEnabled = true
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	const chat = `{"model":"some-model","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`
	for name, tc := range map[string]struct {
		platform, body string
		route          func(*GatewayHandler) gin.HandlerFunc
	}{
		"messages":           {service.PlatformAnthropic, chat, func(h *GatewayHandler) gin.HandlerFunc { return h.Messages }},
		"messages by Gemini": {service.PlatformGemini, chat, func(h *GatewayHandler) gin.HandlerFunc { return h.Messages }},
		"chat completions":   {service.PlatformAnthropic, chat, func(h *GatewayHandler) gin.HandlerFunc { return h.ChatCompletions }},
		"responses": {service.PlatformAnthropic, `{"model":"some-model","input":"hello"}`,
			func(h *GatewayHandler) gin.HandlerFunc { return h.Responses }},
		"Gemini generate": {service.PlatformGemini, `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
			func(h *GatewayHandler) gin.HandlerFunc { return h.GeminiV1BetaModels }},
		"Gemini models":    {service.PlatformGemini, "", func(h *GatewayHandler) gin.HandlerFunc { return h.GeminiV1BetaListModels }},
		"Gemini one model": {service.PlatformGemini, "", func(h *GatewayHandler) gin.HandlerFunc { return h.GeminiV1BetaGetModel }},
		"web search":       {service.PlatformGrok, `{"query":"hello"}`, func(h *GatewayHandler) gin.HandlerFunc { return h.WebSearch }},
	} {
		t.Run(name, func(t *testing.T) {
			group := &service.Group{ID: 70, Hydrated: true, Platform: tc.platform, Status: service.StatusActive, RateMultiplier: 1}
			gateway := service.NewGatewayService(databaseDownRepo{}, &fakeGroupRepo{group: group}, nil, nil, nil, nil, nil, nil, cfg,
				service.NewSchedulerSnapshotService(nil, nil, databaseDownRepo{}, nil, cfg), nil, service.NewBillingService(cfg, nil),
				nil, nil, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			h := &GatewayHandler{gatewayService: gateway, billingCacheService: billingCache, cfg: cfg,
				geminiCompatService: service.NewGeminiMessagesCompatService(databaseDownRepo{}, nil, nil, nil, nil, nil, nil, nil, cfg),
				concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0)}

			core, logs := observer.New(zap.WarnLevel)
			ctx := logger.IntoContext(context.WithValue(context.Background(), ctxkey.Group, group), zap.New(core))
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)).WithContext(ctx)
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "model", Value: "gemini-2.5-pro"}, {Key: "modelAction", Value: "/gemini-2.5-pro:generateContent"}}
			key := &service.APIKey{ID: 75, UserID: 76, GroupID: &group.ID, Group: group, Status: service.StatusActive,
				User: &service.User{ID: 76, Concurrency: 10, Balance: 100}}
			c.Set(string(middleware.ContextKeyAPIKey), key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 10})

			tc.route(h)(c)

			require.Equal(t, http.StatusServiceUnavailable, recorder.Code, recorder.Body.String())
			require.Contains(t, recorder.Body.String(), "Service temporarily unavailable")
			require.NotContains(t, recorder.Body.String(), "10.1.2.3")
			failed := logs.FilterMessage("account_selection.failed").All()
			require.Len(t, failed, 1)
			require.Contains(t, failed[0].ContextMap()["error"], errDatabaseDown.Error(), "the log keeps the cause")
		})
	}
}

func TestAPIClientsStillReadWhyNoAccountTookTheRequest(t *testing.T) {
	for _, reason := range []error{
		service.ErrNoAvailableAccounts,
		service.ErrClaudeCodeOnly,
		fmt.Errorf("%w supporting model: some-model (channel pricing restriction)", service.ErrNoAvailableAccounts),
		errors.New("no available Gemini accounts"),
	} {
		require.Equal(t, "No available accounts: "+reason.Error(), noAccountMessage(nil, "No available accounts: ", reason, "general"))
	}
}
