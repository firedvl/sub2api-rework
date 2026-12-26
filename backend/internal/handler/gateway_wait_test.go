//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type waitTestAccounts struct{ *claudeOAuthPoolRepo }

func (waitTestAccounts) SetOverloaded(context.Context, int64, time.Time) error { return nil }

func (waitTestAccounts) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	return nil
}

// serveClaudeAfterWait sends a streaming request to a Claude account. No slot is
// free at first, so the client gets pings before anything else.
func serveClaudeAfterWait(t *testing.T, path, body string, upstream *cannedUpstream, slotAfterWait error) string {
	t.Helper()
	var attempts atomic.Int32
	rec := serveClaude(t, path, body, upstream, false, func(context.Context, int64, int, string) (bool, error) {
		if attempts.Add(1) == 1 {
			return false, nil
		}
		return slotAfterWait == nil, slotAfterWait
	})
	require.Equal(t, http.StatusOK, rec.Code, "the pings settle the status")
	return rec.Body.String()
}

func serveClaude(t *testing.T, path, body string, upstream *cannedUpstream, passthrough bool, userSlot ...func(context.Context, int64, int, string) (bool, error)) *httptest.ResponseRecorder {
	t.Helper()
	return serveClaudeHandler(t, path, body, upstream, service.Account{
		Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"},
		Extra:       map[string]any{"anthropic_passthrough": passthrough},
	}, userSlot...)
}

// serveClaudeHandler sends a request to a group with this one account, on the routes
// that Claude, Bedrock, Vertex, Gemini and Antigravity accounts use.
func serveClaudeHandler(t *testing.T, path, body string, upstream service.HTTPUpstream, account service.Account, userSlot ...func(context.Context, int64, int, string) (bool, error)) *httptest.ResponseRecorder {
	t.Helper()
	return testGroup{platform: account.Platform}.serve(t, path, body, upstream, account, userSlot...)
}

// testGroup has one account, which may be of another provider than the group.
type testGroup struct {
	platform string
	usage    service.UsageLogRepository
	channels *service.ChannelService
	ops      *service.OpsService
}

func (g testGroup) serve(t *testing.T, path, body string, upstream service.HTTPUpstream, account service.Account, userSlot ...func(context.Context, int64, int, string) (bool, error)) *httptest.ResponseRecorder {
	t.Helper()
	return send(g.routes(t, upstream, account, userSlot...), path, body)
}

func (g testGroup) routes(t *testing.T, upstream service.HTTPUpstream, account service.Account, userSlot ...func(context.Context, int64, int, string) (bool, error)) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)

	groupID := int64(70)
	group := &service.Group{ID: groupID, Hydrated: true, Platform: g.platform, Status: service.StatusActive, RateMultiplier: 1}
	account.ID, account.Name, account.Status, account.Schedulable, account.Concurrency = 81, "account", service.StatusActive, true, 1
	account.AccountGroups = []service.AccountGroup{{AccountID: 81, GroupID: groupID}}
	accounts := []*service.Account{&account}
	repo := waitTestAccounts{&claudeOAuthPoolRepo{&anthropicAPIHandlerAccountRepo{accounts: accounts}}}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gateway := service.NewGatewayService(repo, &fakeGroupRepo{group: group}, g.usage, nil, nil, nil, nil, nil, cfg,
		service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: accounts}, nil, nil, nil, nil), nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), nil, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, service.NewSettingService(&oauthCaptchaSettingRepo{}, cfg), nil, g.channels, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	free := func(context.Context, int64, int, string) (bool, error) { return true, nil }
	slots := service.NewConcurrencyService(&concurrencyCacheMock{
		acquireUserSlotFn: append(userSlot, free)[0], acquireAccountSlotFn: free,
	})
	h := NewGatewayHandler(gateway, nil, nil, nil, nil, slots, billingCache, nil, nil, newUsageRecordTestPool(t), nil, nil, nil, cfg, nil)
	limits := service.NewRateLimitService(repo, nil, cfg, nil, nil)
	h.geminiCompatService = service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, limits, upstream, nil, cfg)
	h.antigravityGatewayService = service.NewAntigravityGatewayService(repo, nil, nil, service.NewAntigravityTokenProvider(repo, nil, nil), limits, upstream, service.NewSettingService(&oauthCaptchaSettingRepo{}, cfg), nil)
	h.maxAccountSwitches = 0
	h.concurrencyHelper.pingInterval = 30 * time.Millisecond

	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(g.ops), func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 75, UserID: 76, GroupID: &groupID, Group: group, Status: service.StatusActive, User: &service.User{ID: 76, Concurrency: 10, Balance: 100}})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 76, Concurrency: 10})
	})
	router.POST("/v1/responses", h.Responses)
	router.POST("/v1/chat/completions", h.ChatCompletions)
	router.POST("/v1/messages", h.Messages)
	router.POST("/v1/messages/count_tokens", h.CountTokens)
	router.POST("/v1beta/models/*modelAction", h.GeminiV1BetaModels)
	return router
}

// readAsSDK reads a stream the way the official SDK for its format does and returns
// the types of the events a program sees and the error it gets. Anthropic's SDKs skip
// events without a name and treat only the name "error" as an error. OpenAI's SDKs
// ignore names and hand every data line to the program.
func readAsSDK(t *testing.T, path, stream string) (seen []string, reported string) {
	t.Helper()
	for _, frame := range strings.Split(stream, "\n\n") {
		var name, data string
		for _, line := range strings.Split(frame, "\n") {
			if value, ok := strings.CutPrefix(line, "event: "); ok {
				name = value
			} else if value, ok := strings.CutPrefix(line, "data: "); ok {
				data = value
			}
		}
		event := gjson.Parse(data)
		switch {
		case data == "" || data == "[DONE]":
		case path == "/v1/messages":
			if name == "error" {
				return seen, event.Get("error.message").String()
			}
			if name != "" && name != "ping" {
				seen = append(seen, event.Get("type").String())
			}
		case event.Get("error.message").Exists():
			return seen, event.Get("error.message").String()
		case path == "/v1/responses":
			seen = append(seen, event.Get("type").String())
			if event.Get("type").String() == "response.failed" {
				return seen, event.Get("response.error.message").String()
			}
		default:
			require.True(t, event.Get("choices").IsArray(), "a program that reads choices[0] fails on %s", data)
			seen = append(seen, "chunk")
		}
	}
	return seen, ""
}

const claudeAnswer = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}` + "\n\n" +
	"event: content_block_start\n" +
	`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
	"event: content_block_delta\n" +
	`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}` + "\n\n" +
	"event: content_block_stop\n" +
	`data: {"type":"content_block_stop","index":0}` + "\n\n" +
	"event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}` + "\n\n" +
	"event: message_stop\n" +
	`data: {"type":"message_stop"}` + "\n\n"

// A client that had to wait for a free slot gets pings first. They must not look like
// a part of the answer, and an error after them must reach the program.
func TestClaudeAccountsServeClientsThatWaited(t *testing.T) {
	requests := map[string]string{
		"/v1/messages":         `{"model":"claude-sonnet-4-6","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		"/v1/chat/completions": `{"model":"claude-sonnet-4-6","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		"/v1/responses":        `{"model":"claude-sonnet-4-6","stream":true,"input":"hi"}`,
	}
	const overloaded = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	const refused = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long"}}`
	tests := []struct {
		name          string
		upstream      cannedUpstream
		slotAfterWait error
		wantError     string
	}{
		{"answer", cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: strings.NewReader("")}, nil, ""},
		{"no slot", cannedUpstream{}, errors.New("redis is down"), "Service temporarily unavailable, please retry later"},
		{"provider overloaded", cannedUpstream{status: 529, contentType: "application/json"}, nil, "any"},
		{"provider refuses the request", cannedUpstream{status: http.StatusBadRequest, contentType: "application/json"}, nil, "prompt is too long"},
	}
	for path, body := range requests {
		for _, tt := range tests {
			t.Run(path+" "+tt.name, func(t *testing.T) {
				upstream := tt.upstream
				switch upstream.status {
				case http.StatusOK:
					upstream.body = strings.NewReader(claudeAnswer)
				case http.StatusBadRequest:
					upstream.body = strings.NewReader(refused)
				default:
					upstream.body = strings.NewReader(overloaded)
				}
				stream := serveClaudeAfterWait(t, path, body, &upstream, tt.slotAfterWait)
				seen, reported := readAsSDK(t, path, stream)
				for _, event := range seen {
					require.NotEqual(t, "ping", event, "OpenAI's format has no ping event")
				}
				switch tt.wantError {
				case "":
					require.Empty(t, reported)
					require.NotEmpty(t, seen)
				case "any":
					require.NotEmpty(t, reported, "the program sees no error, only a stream that ends")
				default:
					require.Equal(t, tt.wantError, reported)
				}
			})
		}
	}
}

// A stream that fails midway must end with one error that names the reason. Claude Code
// retries an overloaded provider by itself, but gives up when it reads "access forbidden".
func TestBrokenClaudeStreamEndsWithOneError(t *testing.T) {
	const request = `{"model":"claude-sonnet-4-6","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	const generic, disconnected = "Upstream request failed", "upstream stream disconnected: upstream connection error"
	started, _, _ := strings.Cut(claudeAnswer, "event: content_block_stop")
	reported := func(kind, message string) io.Reader {
		return strings.NewReader(started + fmt.Sprintf("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":%q,\"message\":%q}}\n\n", kind, message))
	}
	tests := []struct {
		name                  string
		passthrough           bool
		body                  io.Reader
		wantType, wantMessage string
	}{
		{"ends early", false, strings.NewReader(started), "upstream_error", generic},
		{"connection breaks", false, brokenStream(started), "stream_read_error", disconnected},
		{"connection breaks inside an event", false, brokenStream(started + "event: content_block_delta\ndata: {\"type\":\"content_bl"), "stream_read_error", disconnected},
		{"overloaded", false, reported("overloaded_error", "Overloaded"), "overloaded_error", "Upstream service overloaded, please retry later"},
		{"rate limited", false, reported("rate_limit_error", "org-1 used 50,000 tokens"), "rate_limit_error", "Upstream rate limit exceeded, please retry later"},
		{"internal error", false, reported("api_error", "Internal server error"), "upstream_error", "Upstream service temporarily unavailable"},
		{"content filter", false, reported("invalid_request_error", "Output blocked by content filtering policy"), "invalid_request_error", "Output blocked by content filtering policy"},
		{"access denied", false, reported("permission_error", "org-1 may not"), "upstream_error", "Upstream access forbidden, please contact administrator"},
		{"passthrough, ends early", true, strings.NewReader(started), "upstream_error", generic},
		{"passthrough, connection breaks", true, brokenStream(started), "upstream_error", generic},
		{"passthrough, overloaded", true, reported("overloaded_error", "Overloaded"), "overloaded_error", "Overloaded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveClaude(t, "/v1/messages", request, &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: tt.body}, tt.passthrough)

			answer, failure, _ := strings.Cut(rec.Body.String(), "event: error")
			require.Equal(t, started, answer, "the answer so far is passed on")
			events := messagesEvents(t, "event: error"+failure)
			require.Len(t, events, 1, rec.Body.String())
			require.Equal(t, tt.wantType, gjson.Get(events[0].data, "error.type").String())
			require.Equal(t, tt.wantMessage, gjson.Get(events[0].data, "error.message").String())
		})
	}
}
