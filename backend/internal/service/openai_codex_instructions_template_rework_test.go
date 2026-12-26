package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// The instructions stand first in the prompt. Claude Code adds reminders as system
// messages while the chat goes on. They must not change what was sent before, or
// nothing of the chat comes from the cache.
func TestForcedInstructionsStayTheSameWhileAChatGrows(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const reminder = `{"role":"system","content":"Remember the todo list."}`
	turns := []string{
		`{"role":"user","content":"What does Leo eat?"}`,
		`{"role":"assistant","content":"Fish."},` + reminder + `,{"role":"user","content":"How much?"}`,
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{ForcedCodexInstructionsTemplate: "Rules of the house.\n\n{{ .ExistingInstructions }}"}}}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "t", "chatgpt_account_id": "a"}}
	for i := range turns {
		upstream := &httpUpstreamRecorder{resp: openAICompatSSECompletedResponse("resp_1", "gpt-5.4")}
		svc.httpUpstream = upstream
		body := []byte(`{"model":"gpt-5.4","max_tokens":100,"system":"Be brief.","messages":[` + strings.Join(turns[:i+1], ",") + `]}`)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

		_, err := svc.ForwardAsAnthropic(context.Background(), c, account, body, "", "")

		require.NoError(t, err)
		require.Equal(t, "Rules of the house.\n\nBe brief.", gjson.GetBytes(upstream.lastBody, "instructions").Str)
		require.Equal(t, i == 1, strings.Contains(string(upstream.lastBody), "Remember the todo list."))
	}
}
