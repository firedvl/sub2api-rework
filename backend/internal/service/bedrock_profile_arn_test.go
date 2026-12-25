//go:build unit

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

// An account can call an application inference profile, for example to see a team's
// costs apart. Its ARN does not name the model, so the features of the model have
// to come from the name the client asked for.
func TestBedrockProfileARNKeepsModelFeatures(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const profile = "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/a1b2c3d4e5f6"
	account := bedrockAccountIn("us-east-1", false, map[string]any{"claude-*": profile})
	account.Credentials["auth_mode"] = "apikey"
	account.Credentials["api_key"] = "secret"

	send := func(t *testing.T, body string) (*anthropicHTTPUpstreamRecorder, *httptest.ResponseRecorder, error) {
		upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"message","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)),
		}}
		s := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(body)), PlatformAnthropic)
		require.NoError(t, err)
		_, err = s.Forward(context.Background(), c, account, parsed)
		return upstream, rec, err
	}

	t.Run("effort, cache time and tool search", func(t *testing.T) {
		upstream, _, err := send(t, `{
			"model": "claude-opus-4-8", "max_tokens": 64,
			"system": [{"type": "text", "text": "rules", "cache_control": {"type": "ephemeral", "ttl": "1h"}}],
			"tools": [{"type": "tool_search_tool_regex_20251119", "name": "tool_search_tool_regex"}],
			"output_config": {"effort": "xhigh"},
			"messages": [{"role": "user", "content": "hi"}]
		}`)
		require.NoError(t, err)
		require.Equal(t, "/model/"+profile+"/invoke", upstream.lastReq.URL.Path)
		sent := gjson.ParseBytes(upstream.lastBody)
		require.Equal(t, "xhigh", sent.Get("output_config.effort").String())
		require.Equal(t, "1h", sent.Get("system.0.cache_control.ttl").String())
		require.Contains(t, sent.Get("anthropic_beta").Raw, "tool-search-tool-2025-10-19")
	})

	t.Run("a setting the model refuses", func(t *testing.T) {
		upstream, rec, err := send(t, `{"model":"claude-opus-5-5","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`)
		require.ErrorContains(t, err, "requires adaptive thinking")
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Nil(t, upstream.lastReq)
	})

	t.Run("an ARN that names the model", func(t *testing.T) {
		const named = "arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-sonnet-4-5-20250929-v1:0"
		require.Equal(t, named, bedrockModelForRules(named, "claude-opus-4-8"))
	})
}
