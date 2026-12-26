//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// recordingUpstream refuses every request and keeps the last one.
type recordingUpstream struct {
	refusingUpstream
	body string
}

func (u *recordingUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.body = string(sent)
	return u.refusingUpstream.Do(req, proxyURL, accountID, concurrency)
}

func (u *recordingUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// MiniMax-M4, Kimi K3 and GLM-5.4 always think, and their providers answer 400 to a request
// for no thinking. Claude Code asks for that in its small tasks, such as reading a web page.
func TestModelsThatAlwaysThinkGetAnEffortTheyKnow(t *testing.T) {
	account := func(platform string, credentials, extra map[string]any) service.Account {
		credentials["api_base_urls"] = map[string]any{"anthropic": "https://upstream.example", "responses": "https://upstream.example"}
		return apiKeyAccount(platform, credentials, extra)
	}
	accounts := []struct {
		name string
		service.Account
	}{
		{"Claude format", account(service.PlatformMiniMax, map[string]any{"api_protocol": "anthropic"}, nil)},
		{"Chat format", account(service.PlatformMiniMax, map[string]any{"api_protocol": "chat_completions"}, nil)},
		{"Responses format", account(service.PlatformMiniMax, map[string]any{"api_protocol": "responses"}, nil)},
		{"the client's format", account(service.PlatformMiniMax, map[string]any{"api_protocol": "adaptive"}, nil)},
		{"OpenAI account, Chat format", chatOnlyAccount()},
		{"OpenAI account, Responses format", responsesAPIAccount()},
		{"OpenAI account, passthrough", account(service.PlatformOpenAI, map[string]any{}, map[string]any{"openai_passthrough": true})},
		{"Claude account", account(service.PlatformAnthropic, map[string]any{}, nil)},
		{"Claude account, passthrough", account(service.PlatformAnthropic, map[string]any{}, map[string]any{"anthropic_passthrough": true})},
	}
	clients := []struct{ name, path, body, off, effort string }{
		{"Claude Code", "/v1/messages",
			`{"model":"MODEL","max_tokens":64,SETTING,"messages":[{"role":"user","content":"hi"}]}`,
			`"thinking":{"type":"disabled"}`, `"thinking":{"type":"adaptive"},"output_config":{"effort":"EFFORT"}`},
		{"Chat client", "/v1/chat/completions",
			`{"model":"MODEL",SETTING,"messages":[{"role":"user","content":"hi"}]}`,
			`"reasoning_effort":"none"`, `"reasoning_effort":"EFFORT"`},
		{"Codex", "/v1/responses",
			`{"model":"MODEL",SETTING,"input":"hi"}`,
			`"reasoning":{"effort":"none","summary":"auto"}`, `"reasoning":{"effort":"EFFORT","summary":"auto"}`},
	}
	five := map[string]string{"off": "low", "low": "low", "medium": "medium", "high": "high", "max": "max"}
	three := map[string]string{"off": "low", "low": "low", "medium": "high", "high": "high", "xhigh": "max", "max": "max"}
	none := map[string]string{"off": ""}
	for _, model := range []struct {
		name    string
		efforts map[string]string // what the provider gets for what the client asks
	}{
		{"MiniMax-M4", five}, {"MiniMax-M3.1-Flash", five}, {"kimi-k3.2-flash", five},
		{"kimi-k3.1-pro", three}, {"k3.1-pro-highspeed", three}, {"glm-5.4", three}, {"z-ai/glm-5.3", three},
		{"kimi-k2.7-code", none},
	} {
		for _, client := range clients {
			for _, account := range accounts {
				for asked, want := range model.efforts {
					if client.name == "Codex" && asked == "off" && account.name != "OpenAI account, passthrough" {
						want = "" // Codex has to name "none" for a model whose efforts it does not know
					}
					t.Run(strings.Join([]string{model.name, client.name, account.name, asked}, "/"), func(t *testing.T) {
						setting := client.off
						if asked != "off" {
							setting = strings.Replace(client.effort, "EFFORT", asked, 1)
						}
						sent := sentToProvider(t, client.path, strings.NewReplacer("MODEL", model.name, "SETTING", setting).Replace(client.body), account.Account)

						require.NotEqual(t, "disabled", sent.Get("thinking.type").String(), sent.Raw)
						require.Equal(t, want, sent.Get("output_config.effort").String()+sent.Get("reasoning_effort").String()+sent.Get("reasoning.effort").String(), sent.Raw)
					})
				}
			}
		}
	}
}

// Other models of these providers can answer without thinking.
func TestModelsThatCanStopThinkingDoSo(t *testing.T) {
	native := nativeClaudeAccount()
	claude := service.Account{Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"}}
	const chat = `{"model":"kimi-k2.6","reasoning_effort":"none","messages":[{"role":"user","content":"hi"}]}`
	const messages = `{"model":"MiniMax-M3","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`
	for _, account := range []service.Account{native, claude} {
		for _, request := range []struct{ path, body string }{{"/v1/chat/completions", chat}, {"/v1/messages", messages}} {
			sent := sentToProvider(t, request.path, request.body, account)
			require.Equal(t, "disabled", sent.Get("thinking.type").String(), sent.Raw)
			require.False(t, sent.Get("output_config").Exists(), sent.Raw)
		}
	}
	// Codex names "none" for them because it does not know their efforts.
	sent := sentToProvider(t, "/v1/responses", `{"model":"kimi-k2.6","reasoning":{"effort":"none"},"input":"hi"}`, claude)
	require.Equal(t, "enabled", sent.Get("thinking.type").String(), sent.Raw)
	require.False(t, sent.Get("output_config").Exists(), sent.Raw)
}

// sentToProvider returns the request that the provider gets for the client's request.
func sentToProvider(t *testing.T, path, body string, account service.Account) gjson.Result {
	t.Helper()
	upstream := &recordingUpstream{refusingUpstream: refusingUpstream{
		cannedUpstream: cannedUpstream{status: http.StatusBadRequest, contentType: "application/json"},
		reply:          `{"error":{"message":"refused","type":"invalid_request_error"}}`,
	}}
	if account.Platform == service.PlatformAnthropic {
		serveClaudeHandler(t, path, body, upstream, account)
	} else {
		serveOpenAIAccounts(t, path, body, []service.Account{account}, upstream, nil)
	}
	require.NotEmpty(t, upstream.body)
	return gjson.Parse(upstream.body)
}
