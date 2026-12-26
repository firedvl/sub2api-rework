package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
)

// Set once for the whole test binary, because sessions of earlier tests may
// still read it while they shut down.
func init() { openAIWSErrorFollowUpWait = 200 * time.Millisecond }

// scriptedWSUpstream is a real server. It answers each request with the next
// entry of the script. A WebSocket then stays open and silent, which is what
// OpenAI does after it rejected a request. Plain HTTP requests get an SSE stream.
type scriptedWSUpstream struct {
	url string

	mu       sync.Mutex
	script   [][]string
	requests []scriptedWSRequest
}

type scriptedWSRequest struct {
	conn    int
	payload string
}

func newScriptedWSUpstream(t *testing.T, script ...[]string) *scriptedWSUpstream {
	t.Helper()
	upstream := &scriptedWSUpstream{script: script}
	conns := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			payload, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range upstream.answer(0, payload) {
				_, _ = io.WriteString(w, "data: "+event+"\n\n")
			}
			return
		}
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		connNumber := int(conns.Add(1))
		for {
			_, payload, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			for _, event := range upstream.answer(connNumber, payload) {
				if err := conn.Write(r.Context(), coderws.MessageText, []byte(event)); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(server.Close)
	upstream.url = server.URL
	return upstream
}

func (u *scriptedWSUpstream) answer(conn int, payload []byte) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.requests = append(u.requests, scriptedWSRequest{conn: conn, payload: string(payload)})
	if len(u.script) == 0 {
		return nil
	}
	events := u.script[0]
	u.script = u.script[1:]
	return events
}

func (u *scriptedWSUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return http.DefaultTransport.RoundTrip(req)
}

func (u *scriptedWSUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return http.DefaultTransport.RoundTrip(req)
}

func (u *scriptedWSUpstream) received() []scriptedWSRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]scriptedWSRequest(nil), u.requests...)
}

type finishedWSTurn struct {
	number int
	result *OpenAIForwardResult
	err    error
}

type errorTurnSession struct {
	t        *testing.T
	upstream *scriptedWSUpstream
	client   *coderws.Conn
	finished chan finishedWSTurn
	ended    <-chan error
}

// openErrorTurnSession connects a client through the gateway to upstream and
// sends the first request.
func openErrorTurnSession(t *testing.T, mode string, upstream *scriptedWSUpstream, firstRequest string) *errorTurnSession {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(context.Canceled) })

	cfg := errorTurnConfig()
	account := passthroughLifecycleAccount()
	account.Credentials["base_url"] = upstream.url
	account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
	svc := &OpenAIGatewayService{
		cfg:              cfg,
		httpUpstream:     upstream,
		cache:            &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector:    NewCodexToolCorrector(),
	}

	session := &errorTurnSession{t: t, upstream: upstream, finished: make(chan finishedWSTurn, 8)}
	hooks := func(*gin.Context) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
			session.finished <- finishedWSTurn{number: turn, result: result, err: err}
		}}
	}
	server, ended := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, hooks)
	t.Cleanup(server.Close)
	session.ended = ended
	session.client = dialPassthroughLifecycleClientWithPayload(t, server, firstRequest)
	t.Cleanup(func() { _ = session.client.CloseNow() })
	return session
}

func errorTurnConfig() *config.Config {
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 60
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 60
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 900
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 4
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 4
	cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
	cfg.Gateway.OpenAIWS.IngressPreviousResponseRecoveryEnabled = true
	return cfg
}

func (s *errorTurnSession) send(request string) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	require.NoError(s.t, s.client.Write(ctx, coderws.MessageText, []byte(request)))
}

func (s *errorTurnSession) receive(eventType string) gjson.Result {
	s.t.Helper()
	frame, err := readPassthroughLifecycleFrame(s.t, s.client, 5*time.Second)
	require.NoError(s.t, err, "no answer from the gateway")
	event := gjson.ParseBytes(frame)
	require.Equal(s.t, eventType, event.Get("type").String(), event.Raw)
	return event
}

func (s *errorTurnSession) turnFinished(number int) *OpenAIForwardResult {
	s.t.Helper()
	select {
	case turn := <-s.finished:
		require.NoError(s.t, turn.err)
		require.Equal(s.t, number, turn.number)
		require.NotNil(s.t, turn.result)
		return turn.result
	case <-time.After(5 * time.Second):
		s.t.Fatalf("turn %d never finished, so its concurrency slots stay taken", number)
		return nil
	}
}

const (
	wsErrorEvent = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`
	wsRequest    = `{"type":"response.create","model":"gpt-5.1","input":[{"type":"input_text","text":"hi"}]}`
)

func wsCompleted(id string) string {
	return `{"type":"response.completed","response":{"id":"` + id + `","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`
}

// OpenAI answers a rejected request with one error event and keeps the socket
// open. No response.failed follows, so the error itself has to end the turn.
func TestOpenAIWSErrorEventEndsTheTurn(t *testing.T) {
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough} {
		t.Run(mode, func(t *testing.T) {
			t.Run("slots are released", func(t *testing.T) {
				session := openErrorTurnSession(t, mode, newScriptedWSUpstream(t, []string{wsErrorEvent}), wsRequest)
				session.receive("error")
				require.False(t, session.turnFinished(1).SucceededForScheduling())
			})

			t.Run("the next request is answered", func(t *testing.T) {
				upstream := newScriptedWSUpstream(t, []string{wsErrorEvent}, []string{wsCompleted("resp_2")})
				session := openErrorTurnSession(t, mode, upstream, wsRequest)
				session.receive("error")
				session.send(wsRequest)
				require.Equal(t, "resp_2", session.receive("response.completed").Get("response.id").String())
				require.False(t, session.turnFinished(1).SucceededForScheduling())
				require.True(t, session.turnFinished(2).SucceededForScheduling())
			})

			t.Run("a client that leaves does not keep the slots", func(t *testing.T) {
				session := openErrorTurnSession(t, mode, newScriptedWSUpstream(t, []string{wsErrorEvent}), wsRequest)
				session.receive("error")
				require.NoError(t, session.client.CloseNow())
				session.turnFinished(1)
				select {
				case <-session.ended:
				case <-time.After(5 * time.Second):
					t.Fatal("the session outlived its client")
				}
			})

			t.Run("a response.failed right after the error still counts", func(t *testing.T) {
				upstream := newScriptedWSUpstream(t,
					[]string{
						wsErrorEvent,
						`{"type":"response.failed","response":{"id":"resp_1","error":{"code":"context_length_exceeded","message":"too long"},"usage":{"input_tokens":7,"output_tokens":2}}}`,
					},
					[]string{wsCompleted("resp_2")},
				)
				session := openErrorTurnSession(t, mode, upstream, wsRequest)
				session.receive("error")
				session.receive("response.failed")
				first := session.turnFinished(1)
				require.Equal(t, 7, first.Usage.InputTokens)
				require.Equal(t, 2, first.Usage.OutputTokens)

				session.send(wsRequest)
				require.Equal(t, "resp_2", session.receive("response.completed").Get("response.id").String())
				session.turnFinished(2)
				requests := upstream.received()
				require.Len(t, requests, 2)
				require.Equal(t, requests[0].conn, requests[1].conn, "a cleanly ended turn keeps its connection")
			})
		})
	}
}

// An error between two requests belongs to neither of them.
func TestOpenAIWSPassthroughErrorBetweenTurnsIsNotATurn(t *testing.T) {
	upstream := newScriptedWSUpstream(t,
		[]string{wsCompleted("resp_1")},
		[]string{`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"Unknown event type."}}`},
		[]string{`{"type":"response.created","response":{"id":"resp_2"}}`, wsCompleted("resp_2")},
	)
	session := openErrorTurnSession(t, OpenAIWSIngressModePassthrough, upstream, wsRequest)
	session.receive("response.completed")
	require.Equal(t, "resp_1", session.turnFinished(1).RequestID)

	session.send(`{"type":"unknown.event"}`)
	session.receive("error")

	session.send(wsRequest)
	session.receive("response.created")
	session.receive("response.completed")
	require.Equal(t, "resp_2", session.turnFinished(2).RequestID)
}

func TestOpenAIWSRejectedFieldFailureIdentity(t *testing.T) {
	rejected := gjson.Parse(`{"response_id":"old","error":{"code":"unsupported_parameter","param":"max_output_tokens","message":"unsupported"}}`)
	for _, tc := range []struct {
		name    string
		failure string
		paired  bool
	}{
		{"identified", `{"id":"old"}`, true},
		{"different response", `{"id":"new","error":{"code":"unsupported_parameter","param":"max_output_tokens","message":"unsupported"}}`, false},
		{"same field", `{"error":{"code":"unsupported_parameter","param":"max_output_tokens"}}`, true},
		{"different field", `{"error":{"code":"unsupported_parameter","param":"truncation","message":"unsupported"}}`, false},
		{"code alone", `{"error":{"code":"unsupported_parameter"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.paired, matchesOpenAIWSRejectedField(rejected, gjson.Parse(tc.failure)))
		})
	}
}

// The gateway repeats a request without the field that the provider rejected.
// The response.failed of the first try must not end the second one, or every
// later answer would go to the wrong request.
func TestOpenAIWSRetryIgnoresTheFailureOfTheFirstTry(t *testing.T) {
	const (
		rejected = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"Unsupported parameter: 'max_output_tokens'","param":"max_output_tokens"}}`
		leftover = `{"type":"response.failed","response":{"id":"resp_rejected","error":{"code":"unsupported_parameter","message":"Unsupported parameter: 'max_output_tokens'"}}}`
		request  = `{"type":"response.create","model":"gpt-5.1","max_output_tokens":100,"input":[{"type":"input_text","text":"hi"}]}`
	)
	for _, tt := range []struct {
		name  string
		first []string
	}{
		{"error event alone", []string{rejected}},
		{"error event and response.failed", []string{rejected, leftover}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := newScriptedWSUpstream(t, tt.first, []string{wsCompleted("resp_1")}, []string{wsCompleted("resp_2")})
			session := openErrorTurnSession(t, OpenAIWSIngressModeCtxPool, upstream, request)
			require.Equal(t, "resp_1", session.receive("response.completed").Get("response.id").String())
			require.True(t, session.turnFinished(1).SucceededForScheduling())

			session.send(wsRequest)
			require.Equal(t, "resp_2", session.receive("response.completed").Get("response.id").String())
			require.True(t, session.turnFinished(2).SucceededForScheduling())

			requests := upstream.received()
			require.Len(t, requests, 3)
			require.False(t, gjson.Get(requests[1].payload, "max_output_tokens").Exists())
			require.Equal(t, requests[0].conn, requests[1].conn, "a rejected field does not cost a new connection")
		})
	}

	t.Run("the retry fails without a preceding error or created event", func(t *testing.T) {
		upstream := newScriptedWSUpstream(t,
			[]string{rejected},
			[]string{`{"type":"response.failed","response":{"id":"resp_1","error":{"code":"server_error","message":"broken"},"usage":{"input_tokens":7,"output_tokens":2}}}`},
			[]string{wsCompleted("resp_2")},
		)
		session := openErrorTurnSession(t, OpenAIWSIngressModeCtxPool, upstream, request)
		require.Equal(t, "resp_1", session.receive("response.failed").Get("response.id").String())
		first := session.turnFinished(1)
		require.False(t, first.SucceededForScheduling())
		require.Equal(t, 7, first.Usage.InputTokens)
		require.Equal(t, 2, first.Usage.OutputTokens)
		session.send(wsRequest)
		require.Equal(t, "resp_2", session.receive("response.completed").Get("response.id").String())
		require.True(t, session.turnFinished(2).SucceededForScheduling())
	})

	t.Run("a second failure still counts", func(t *testing.T) {
		upstream := newScriptedWSUpstream(t,
			[]string{rejected, leftover},
			[]string{`{"type":"response.created","response":{"id":"resp_1"}}`, `{"type":"response.failed","response":{"id":"resp_1","error":{"code":"server_error","message":"broken"}}}`},
		)
		session := openErrorTurnSession(t, OpenAIWSIngressModeCtxPool, upstream, request)
		session.receive("response.created")
		require.Equal(t, "resp_1", session.receive("response.failed").Get("response.id").String())
		require.False(t, session.turnFinished(1).SucceededForScheduling())
	})
}
