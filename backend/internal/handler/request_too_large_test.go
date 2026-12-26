//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// refusingUpstream gives the same answer to every request and counts them.
type refusingUpstream struct {
	cannedUpstream
	reply    string
	requests int
}

func (u *refusingUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	u.requests++
	u.body = strings.NewReader(u.reply)
	return u.cannedUpstream.Do(req, proxyURL, accountID, concurrency)
}

func (u *refusingUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// After a 413, Claude Code drops images or asks for a shorter chat. After a 502 it sends
// the same request ten more times.
func TestClaudeClientsLearnThatTheRequestIsTooLarge(t *testing.T) {
	const (
		claude = `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`
		openAI = `{"error":{"message":"Request body too large","type":"invalid_request_error","code":null}}`
		google = `{"error":{"code":400,"message":"Request payload size exceeds the limit: 20971520 bytes.","status":"INVALID_ARGUMENT"}}`
		proxy  = "<html><head><title>413 Request Entity Too Large</title></head><body>nginx</body></html>"
		noText = "Request exceeds the upstream size limit"
	)
	claudeAccount := func(kind string, credentials, extra map[string]any) service.Account {
		return service.Account{Platform: service.PlatformAnthropic, Type: kind, Credentials: credentials, Extra: extra}
	}
	key := map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"}
	chatGPT := service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "token", "chatgpt_account_id": "account"},
	}
	for _, tt := range []struct {
		name        string
		account     service.Account
		reply, want string // Google sends its reply with status 400, all others with 413
	}{
		{"Claude", claudeAccount(service.AccountTypeAPIKey, key, nil), claude, "Request exceeds the maximum size"},
		{"Claude, passthrough", claudeAccount(service.AccountTypeAPIKey, key, map[string]any{"anthropic_passthrough": true}), claude, "Request exceeds the maximum size"},
		{"Claude, signed in", claudeAccount(service.AccountTypeOAuth, map[string]any{"access_token": "token"}, nil), claude, "Request exceeds the maximum size"},
		{"proxy in front of Claude", claudeAccount(service.AccountTypeAPIKey, key, nil), proxy, noText},
		{"Bedrock", claudeAccount(service.AccountTypeBedrock, map[string]any{"auth_mode": "apikey", "api_key": "key", "aws_region": "us-east-1"}, nil), `{"message":"Request too large"}`, "Request too large"},
		{"OpenAI", responsesAPIAccount(), openAI, noText},
		{"ChatGPT", chatGPT, proxy, noText},
		{"chat-only provider", chatOnlyAccount(), openAI, noText},
		{"Kimi", nativeClaudeAccount(), claude, noText},
		{"Gemini", geminiGroupAccounts()["Gemini"], google, "Request payload size exceeds the limit: 20971520 bytes."},
		{"proxy in front of Gemini", geminiGroupAccounts()["Gemini"], proxy, noText},
		{"Antigravity", geminiGroupAccounts()["Antigravity"], google, "Request payload size exceeds the limit: 20971520 bytes."},
		{"proxy in front of Antigravity", geminiGroupAccounts()["Antigravity"], proxy, noText},
		{"Google's OpenAI format", chatOnlyAccount(), google, "Request payload size exceeds the limit: 20971520 bytes."},
	} {
		serve := func(t *testing.T, stream bool) (*httptest.ResponseRecorder, *refusingUpstream) {
			upstream := &refusingUpstream{cannedUpstream: cannedUpstream{status: http.StatusRequestEntityTooLarge, contentType: "application/json"}, reply: tt.reply}
			if tt.reply == google {
				upstream.status = http.StatusBadRequest
			}
			switch tt.account.Platform {
			case service.PlatformAnthropic:
				return serveClaudeHandler(t, "/v1/messages", strings.Replace(messagesRequest(stream), "gpt-5.4", "claude-sonnet-4-6", 1), upstream, tt.account), upstream
			case service.PlatformGemini, service.PlatformAntigravity:
				return testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages", strings.Replace(messagesRequest(stream), "gpt-5.4", "gemini-3.1-pro-high", 1), upstream, tt.account), upstream
			}
			return serveOpenAIAccounts(t, "/v1/messages", messagesRequest(stream), []service.Account{tt.account}, upstream, nil), upstream
		}
		for name, stream := range map[string]bool{tt.name + ", streaming": true, tt.name: false} {
			t.Run(name, func(t *testing.T) {
				rec, upstream := serve(t, stream)

				require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
				require.Equal(t, "error", gjson.Get(rec.Body.String(), "type").String())
				require.Equal(t, "request_too_large", gjson.Get(rec.Body.String(), "error.type").String())
				require.Equal(t, tt.want, gjson.Get(rec.Body.String(), "error.message").String())
				require.Equal(t, 1, upstream.requests)
			})
		}
	}
}
