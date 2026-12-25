//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Claude Code's WebSearch sends a request of its own that forces the search. Without
// the force, a model may answer from memory, which then looks like search results.
func TestClaudeCodeWebSearchIsForced(t *testing.T) {
	const (
		search  = `{"type":"web_search_20250305","name":"web_search","max_uses":8}`
		lookUp  = `{"name":"look_up","input_schema":{"type":"object","properties":{}}}`
		allowed = `{"type":"allowed_tools","mode":"required","tools":[{"type":"web_search"}]}`
	)
	signIn := map[string]any{"access_token": "t", "chatgpt_account_id": "a"}
	for name, test := range map[string]struct {
		account     Account
		tools, want string
	}{
		"ChatGPT sign-in":               {Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: signIn}, search, `"required"`},
		"ChatGPT sign-in, more tools":   {Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: signIn}, search + "," + lookUp, allowed},
		"OpenAI API key":                {Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_responses_mode": "force_responses"}}, search, `"required"`},
		"OpenAI API key, more tools":    {Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_responses_mode": "force_responses"}}, search + "," + lookUp, allowed},
		"Grok":                          {Account{Platform: PlatformGrok, Type: AccountTypeAPIKey}, search, `"required"`},
		"Grok takes no list of allowed": {Account{Platform: PlatformGrok, Type: AccountTypeAPIKey}, search + "," + lookUp, ``},
	} {
		t.Run(name, func(t *testing.T) {
			account := test.account
			account.ID, account.Concurrency = 1, 1
			if account.Credentials == nil {
				account.Credentials = map[string]any{"api_key": "k"}
			}
			body := []byte(`{"model":"gpt-5.4","max_tokens":1000,"stream":true,"tools":[` + test.tools + `],"tool_choice":{"type":"tool","name":"web_search"},"messages":[{"role":"user","content":"Search for Leo."}]}`)
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"stop here"}}`))}}
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", body)

			_, _ = (&OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}).ForwardAsAnthropic(context.Background(), c, &account, body, "", "")

			require.Equal(t, "web_search", gjson.GetBytes(upstream.lastBody, "tools.0.type").Str)
			require.Contains(t, gjson.GetBytes(upstream.lastBody, "include").Raw, "web_search_call.action.sources")
			choice := gjson.GetBytes(upstream.lastBody, "tool_choice").Raw
			if test.want == "" {
				require.Empty(t, choice)
				return
			}
			require.JSONEq(t, test.want, choice)
		})
	}
}
