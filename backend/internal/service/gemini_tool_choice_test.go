//go:build unit

package service

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Libraries for structured answers force a tool call and read nothing but its input. A
// model that does not learn of it may answer with text, and the program fails.
func TestGoogleLearnsWhichToolToUse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		messages = `{"model":"MODEL","max_tokens":100,"messages":[{"role":"user","content":"hi"}],"tools":[TOOLS],"tool_choice":CHOICE}`
		chat     = `{"model":"MODEL","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"save","parameters":{"type":"object"}}}],"tool_choice":CHOICE}`
		save     = `{"name":"save","input_schema":{"type":"object"}}`
		search   = `{"type":"web_search_20250305","name":"web_search"}`

		forced = `{"mode":"ANY"}`
		named  = `{"mode":"ANY","allowedFunctionNames":["save"]}`
		none   = `{"mode":"NONE"}`
		usual  = `{"mode":"VALIDATED"}` // what Antigravity's own client sends
	)
	gemini := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}
	antigravity := newAntigravityCompatAccount(AccountTypeOAuth)
	antigravity.Credentials["model_mapping"] = map[string]any{"gemini-3.1-pro-high": "gemini-pro-agent", "claude-sonnet-4-6": "claude-sonnet-4-6"}

	for _, test := range []struct{ name, model, format, tools, choice, want string }{
		{"Gemini, Claude client", "gemini-3.5-flash", messages, save, `{"type":"any"}`, forced},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, save, `{"type":"tool","name":"save"}`, named},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, save + "," + search, `{"type":"none"}`, none},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, save, `{"type":"auto"}`, ``},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, save, `"any"`, ``},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, search, `{"type":"tool","name":"web_search"}`, ``},
		{"Gemini, Claude client", "gemini-3.5-flash", messages, search, `{"type":"none"}`, ``},
		{"Gemini, Chat client", "gemini-3.5-flash", chat, ``, `"required"`, forced},
		{"Gemini, Chat client", "gemini-3.5-flash", chat, ``, `{"type":"function","function":{"name":"save"}}`, named},
		{"Gemini, Chat client", "gemini-3.5-flash", chat, ``, `"none"`, none},
		{"Gemini, Chat client", "gemini-3.5-flash", chat, ``, `"auto"`, ``},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, save, `{"type":"any"}`, forced},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, save, `{"type":"tool","name":"save"}`, named},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, save, `{"type":"none"}`, none},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, save, `{"type":"auto"}`, usual},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, save, `"any"`, usual},
		{"Antigravity, Claude client", "gemini-3.1-pro-high", messages, search, `{"type":"tool","name":"web_search"}`, usual},
		{"Antigravity, Chat client", "gemini-3.1-pro-high", chat, ``, `"required"`, forced},
		// Claude refuses a forced tool while it thinks, and since 5.5 always
		{"Antigravity, Claude model", "claude-sonnet-4-6", messages, save, `{"type":"any"}`, usual},
		{"Antigravity, Claude model", "claude-sonnet-4-6", messages, save, `{"type":"none"}`, none},
	} {
		t.Run(test.name+"/"+test.choice, func(t *testing.T) {
			body := []byte(strings.NewReplacer("MODEL", test.model, "TOOLS", test.tools, "CHOICE", test.choice).Replace(test.format))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			upstream := &partsUpstream{}

			var err error
			toGemini := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}
			toAntigravity := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)
			isChat := test.format == chat
			switch {
			case strings.HasPrefix(test.name, "Gemini") && isChat:
				_, err = toGemini.ForwardAsChatCompletions(context.Background(), c, gemini, body)
			case strings.HasPrefix(test.name, "Gemini"):
				_, err = toGemini.Forward(context.Background(), c, gemini, body)
			case isChat:
				_, err = toAntigravity.ForwardAsChatCompletions(context.Background(), c, antigravity, body, nil)
			default:
				_, err = toAntigravity.Forward(context.Background(), c, antigravity, body, false)
			}
			require.NoError(t, err)

			request := gjson.ParseBytes(upstream.body)
			if inner := request.Get("request"); inner.Exists() {
				request = inner
			}
			if got := request.Get("toolConfig.functionCallingConfig").Raw; test.want == "" {
				require.Empty(t, got)
			} else {
				require.JSONEq(t, test.want, got)
			}
			if test.want == none {
				require.NotContains(t, request.Get("tools").Raw, "oogle", "the search must stay off too")
			}
		})
	}
}
