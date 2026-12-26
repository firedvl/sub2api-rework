//go:build unit

package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type unreachableUpstream struct{ service.HTTPUpstream }

func (unreachableUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return nil, errors.New(`Get "http://10.9.8.7:9000/v1beta/models": proxyconnect tcp: dial tcp 10.1.2.3:3128: connect: connection refused`)
}

func TestGeminiModelListsKeepPrivateAddressesFromClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(46)
	repo := &geminiAllowlistAccountRepoStub{gatewayModelsAccountRepoStub: gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{groupID: {
		{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}},
	}}}}
	h := newGatewayModelsHandlerForTest(repo)
	h.geminiCompatService = service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, nil, unreachableUpstream{}, nil, &config.Config{})

	for name, call := range map[string]gin.HandlerFunc{"list": h.GeminiV1BetaListModels, "one model": h.GeminiV1BetaGetModel} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1beta/models", nil)
			c.Params = gin.Params{{Key: "model", Value: "gemini-2.5-pro"}}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformGemini}})

			call(c)

			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Contains(t, rec.Body.String(), "Upstream request failed")
			require.NotContains(t, rec.Body.String(), "10.")
			require.Contains(t, c.GetString(service.OpsUpstreamErrorMessageKey), "10.1.2.3:3128", "Ops must keep the cause")
		})
	}
}
