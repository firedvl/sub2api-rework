//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// slowUpstream gives each account its own stream and pauses between the parts.
type slowUpstream struct {
	service.HTTPUpstream
	parts map[int64][]string
}

func (u *slowUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	reader, writer := io.Pipe()
	go func() {
		for i, part := range u.parts[accountID] {
			if i > 0 {
				time.Sleep(1400 * time.Millisecond)
			}
			if _, err := io.WriteString(writer, part); err != nil {
				return
			}
		}
		_ = writer.Close()
	}()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: reader}, nil
}

func (u *slowUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// Some answers take minutes to start: the model thinks, or the provider queues the
// request. The client must hear something in the meantime, and that must cost it neither
// another account nor a readable error.
func TestStreamsStayAliveBeforeTheFirstWord(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// The start of an answer to a long chat is held back until its first word, so that
	// another account can still take over.
	longChat := `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"` + strings.Repeat("x", 64<<10) + `"}]}`

	const (
		responsesStart = `data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}` + "\n\n"
		responsesFail  = `data: {"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"Internal error"}}}` + "\n\n"
		responsesNo    = `data: {"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"context_length_exceeded","message":"prompt is too long"}}}` + "\n\n"
		chatStart      = `data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n"
		chatWaits      = ": keep-alive\n\n"
		chatFail       = `data: {"error":{"message":"Internal error","code":500}}` + "\n\n"
		chatNo         = `data: {"error":{"message":"prompt is too long","code":400}}` + "\n\n"
	)
	responsesAnswer := func(text string) string {
		return `data: {"type":"response.output_text.delta","delta":"` + text + `"}` + "\n\n" +
			`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n\n"
	}
	chatAnswer := func(text string) string {
		return `data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"` + text + `"},"finish_reason":"stop"}]}` + "\n\n" +
			"data: [DONE]\n\n"
	}
	passthroughAccount := func() service.Account {
		account := responsesAPIAccount()
		account.Extra = map[string]any{"openai_passthrough": true}
		return account
	}

	routes := []struct {
		name, path, body string
		account          func() service.Account
		start, fail, no  string
		answer           func(string) string
		opening          string // appears once in every answer
		switches         bool   // another account may take over after a failure in the stream
	}{
		{"chat", "/v1/chat/completions", longChat, responsesAPIAccount, responsesStart, responsesFail, responsesNo, responsesAnswer, `"role":"assistant"`, true},
		{"chat, chat-only provider", "/v1/chat/completions", longChat, chatOnlyAccount, chatStart, "", chatNo, chatAnswer, `"role":"assistant"`, true},
		{"codex, passthrough", "/v1/responses", `{"model":"gpt-5.4","stream":true,"input":"hi"}`, passthroughAccount, responsesStart, responsesFail, responsesNo, responsesAnswer, "response.created", true},
		{"codex, chat-only provider", "/v1/responses", `{"model":"gpt-5.4","stream":true,"input":"hi"}`, chatOnlyAccount, chatWaits, chatFail, chatNo, chatAnswer, "event: response.created", false},
		{"claude", "/v1/messages", `{"model":"gpt-5.4","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, responsesAPIAccount, responsesStart, responsesFail, responsesNo, responsesAnswer, "event: message_start", true},
		{"claude, chat-only provider", "/v1/messages", `{"model":"gpt-5.4","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, chatOnlyAccount, chatWaits, chatFail, chatNo, chatAnswer, "event: message_start", false},
	}
	for _, route := range routes {
		tests := []struct {
			name     string
			accounts int
			last     string // what the last account sends after the pause
			want     string // empty: an error
		}{
			{"slow answer", 1, route.answer("answer 1"), "answer 1"},
			{"another account takes over", 2, route.answer("answer 2"), "answer 2"},
			{"a third account takes over", 3, route.answer("answer 3"), "answer 3"},
			{"no account left", 2, route.fail, ""},
			{"refused request", 1, route.no, ""},
		}
		for _, tt := range tests {
			if !route.switches {
				if tt.accounts > 1 && tt.want != "" {
					continue
				}
				tt.accounts = 1
			}
			t.Run(route.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				var accounts []service.Account
				upstream := &slowUpstream{parts: map[int64][]string{}}
				for id := 1; id <= tt.accounts; id++ {
					account := route.account()
					account.ID = int64(id)
					account.Priority = id
					accounts = append(accounts, account)
					end := route.fail
					if id == tt.accounts {
						end = tt.last
					}
					upstream.parts[account.ID] = []string{route.start, end}
				}
				rec := serveOpenAIAccounts(t, route.path, route.body, accounts, upstream, nil,
					func(h *OpenAIGatewayHandler) { h.cfg.Gateway.StreamKeepaliveInterval = 1 })

				stream := rec.Body.String()
				require.Regexp(t, "^(:|event: ping)", stream, "the client heard nothing before the first word")
				require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
				seen, reported := readAsSDK(t, route.path, stream)
				if tt.want == "" {
					require.NotEmpty(t, reported)
					if tt.last == route.no {
						require.Equal(t, "prompt is too long", reported)
					}
					return
				}
				require.Empty(t, reported)
				require.NotEmpty(t, seen)
				require.Contains(t, stream, tt.want)
				require.Equal(t, 1, strings.Count(stream, route.opening), "one answer only:\n%s", stream)
			})
		}
	}
}
