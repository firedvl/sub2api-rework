//go:build unit

package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// resetUpstream fails in a way that makes the gateway try the next account.
type resetUpstream struct{ service.HTTPUpstream }

func (resetUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return nil, &net.OpError{Op: "read", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 3128}, Err: errors.New("connection reset by peer")}
}

func TestOpenAIModelListsKeepPrivateAddressesFromClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pinned := service.GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}}
	codex := func(h *OpenAIGatewayHandler) gin.HandlerFunc { return h.CodexModels }
	ordinary := func(h *OpenAIGatewayHandler) gin.HandlerFunc {
		return (&GatewayHandler{openAIGatewayService: h.gatewayService, maxAccountSwitches: 3}).Models
	}

	for name, tc := range map[string]struct {
		upstream service.HTTPUpstream
		accounts service.GroupCodexModelsManifestConfig
		route    func(*OpenAIGatewayHandler) gin.HandlerFunc
	}{
		"Codex models":                      {unreachableUpstream{}, service.GroupCodexModelsManifestConfig{}, codex},
		"Codex models, no account left":     {resetUpstream{}, service.GroupCodexModelsManifestConfig{}, codex},
		"Codex models of a pinned account":  {unreachableUpstream{}, pinned, codex},
		"OpenAI models of a pinned account": {unreachableUpstream{}, pinned, ordinary},
	} {
		t.Run(name, func(t *testing.T) {
			repo := codexModelsFailoverAccountRepo{accounts: []service.Account{newPinnedCodexAccount(1, service.StatusActive, true, false)}}
			gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, &config.Config{RunMode: config.RunModeSimple},
				nil, nil, nil, nil, nil, tc.upstream, nil, nil, nil, nil, nil, nil, nil, nil)
			group := &service.Group{ID: 81, Platform: service.PlatformOpenAI, CodexModelsManifestConfig: tc.accounts}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/models?client_version=0.144.0", nil).WithContext(context.Background())
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &group.ID, Group: group})

			tc.route(&OpenAIGatewayHandler{gatewayService: gateway, maxAccountSwitches: 3})(c)

			require.Equal(t, http.StatusBadGateway, recorder.Code, recorder.Body.String())
			require.NotContains(t, recorder.Body.String(), "10.")
			require.Contains(t, recorder.Body.String(), "Upstream request failed")
			require.Contains(t, c.GetString(service.OpsUpstreamErrorMessageKey), "10.1.2.3:3128", "Ops must keep the cause")
		})
	}
}
