//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Google answers with status 200 and says at the end what became of the answer. A client
// that is not told takes an answer that was blocked or broke off for a finished one, and
// a coding agent stops in the middle of its work.
func TestClientsLearnHowGeminisAnswerEnded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		text    = `{"candidates":[{"content":{"role":"model","parts":[{"text":"I will save it."}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":7}}`
		thought = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hm.","thought":true}]}}],"usageMetadata":{"promptTokenCount":10,"thoughtsTokenCount":7}}`
		call    = `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"save","args":{"n":42}}}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":7}}`
	)
	stop := func(reason string) string {
		return `{"candidates":[{"finishReason":"` + reason + `"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":7}}`
	}
	endings := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"finished", []string{text, stop("STOP")}, "finished"},
		{"finished with a tool call", []string{text, call, stop("STOP")}, "tool call"},
		{"tool call, then nothing", []string{text, call}, "tool call"},
		{"limit reached", []string{text, stop("MAX_TOKENS")}, "cut off"},
		{"limit of one request reached", []string{text, stop("CONTINUATION")}, "cut off"},
		{"other reason after text", []string{text, stop("OTHER")}, "finished"},
		{"blocked prompt", []string{`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"usageMetadata":{"promptTokenCount":10}}`}, "declined"},
		{"filtered after text", []string{text, stop("SAFETY")}, "declined"},
		{"filtered after a tool call", []string{text, call, stop("PROHIBITED_CONTENT")}, "declined"},
		{"broken tool call", []string{stop("MALFORMED_FUNCTION_CALL")}, "failed"},
		{"broken tool call after a thought", []string{thought, stop("MALFORMED_FUNCTION_CALL")}, "failed"},
		{"broken tool call after text", []string{text, stop("MALFORMED_FUNCTION_CALL")}, "lost tool call"},
		{"unknown tool called", []string{stop("UNEXPECTED_TOOL_CALL")}, "failed"},
		{"other reason without an answer", []string{stop("OTHER")}, "failed"},
		{"error after text", []string{text, `{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}`}, "failed"},
		{"error at once", []string{`{"error":{"code":429,"message":"Quota exceeded.","status":"RESOURCE_EXHAUSTED"}}`}, "failed"},
		{"broke off after text", []string{text}, "failed"},
		{"empty reply", []string{`{}`}, "failed"},
	}

	const (
		claude    = `{"model":"MODEL","max_tokens":100,"stream":STREAM,"messages":[{"role":"user","content":"hi"}]}`
		chat      = `{"model":"MODEL","stream":STREAM,"messages":[{"role":"user","content":"hi"}]}`
		responses = `{"model":"MODEL","stream":STREAM,"input":"hi"}`
	)
	apiKey := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}
	codeAssist := &Account{ID: 2, Platform: PlatformGemini, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "t", "project_id": "p"}}
	antigravityAccount := newAntigravityCompatAccount(AccountTypeOAuth)
	routes := []struct {
		name, body string
		account    *Account
	}{
		{"Claude client", claude, apiKey},
		{"Claude client, Code Assist", claude, codeAssist},
		{"Claude client, Antigravity", claude, antigravityAccount},
		{"Chat client", chat, apiKey},
		{"Chat client, Code Assist", chat, codeAssist},
		{"Chat client, Antigravity", chat, antigravityAccount},
		{"Responses client, Antigravity", responses, antigravityAccount},
	}

	for _, route := range routes {
		for _, stream := range []string{"true", "false"} {
			for _, ending := range endings {
				t.Run(route.name+"/stream="+stream+"/"+ending.name, func(t *testing.T) {
					wrapped := route.account != apiKey
					var sse strings.Builder
					for _, chunk := range ending.chunks {
						if wrapped {
							chunk = `{"response":` + chunk + `}`
						}
						sse.WriteString("data: " + chunk + "\r\n\r\n")
					}
					header, answer := "text/event-stream", sse.String()
					if !wrapped && stream == "false" {
						whole, _, err := collectGeminiSSE(strings.NewReader(answer), false)
						require.NoError(t, err)
						joined, err := json.Marshal(whole)
						require.NoError(t, err)
						header, answer = "application/json", string(joined)
					}
					upstream := &httpUpstreamRecorder{resp: &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {header}},
						Body:       io.NopCloser(strings.NewReader(answer)),
					}}
					model := "gemini-3.1-pro-high"
					body := []byte(strings.NewReplacer("MODEL", model, "STREAM", stream).Replace(route.body))
					c, recorder := newAntigravityCompatContext(http.MethodPost, "/", body)

					var result *ForwardResult
					var err error
					google := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}, tokenProvider: &GeminiTokenProvider{tokenCache: &fakeGeminiTokenCache{token: "t"}}}
					antigravity := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)
					switch {
					case route.account == antigravityAccount && route.body == claude:
						result, err = antigravity.Forward(context.Background(), c, route.account, body, false)
					case route.account == antigravityAccount && route.body == chat:
						result, err = antigravity.ForwardAsChatCompletions(context.Background(), c, route.account, body, nil)
					case route.account == antigravityAccount:
						result, err = antigravity.ForwardAsResponses(context.Background(), c, route.account, body, nil)
					case route.body == chat:
						result, err = google.ForwardAsChatCompletions(context.Background(), c, route.account, body)
					default:
						result, err = google.Forward(context.Background(), c, route.account, body)
					}

					want := ending.want
					if ending.name == "broke off after text" && header == "application/json" {
						want = "finished" // It came in one piece, so nothing is missing.
					}
					if want == "lost tool call" && (route.body != claude || stream == "false") {
						want = "failed" // Only Claude Code asks for the call, and only a stream has already shown the text.
					}
					got := howAnswerEnded(recorder.Body.String())
					var next *UpstreamFailoverError
					if errors.As(err, &next) {
						require.Empty(t, recorder.Body.String(), "another account cannot answer any more")
						if ending.name != "empty reply" {
							require.False(t, next.RetryableOnSameAccount, "the account is fine")
						}
						got = "failed"
					}
					require.Equal(t, want, got, recorder.Body.String())
					if recorder.Body.Len() > 0 {
						require.NoError(t, err)
						require.Equal(t, usageOf(ending.chunks), result.Usage.InputTokens+result.Usage.OutputTokens, "Google charges for it")
					}
				})
			}
		}
	}
}

// A broken connection used to reach Claude clients of Antigravity as {"error":"stream_read_error"},
// followed by a second error of the gateway.
func TestAntigravityReportsABrokenConnectionInClaudesFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const text = `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"I will"}]}}]}}` + "\n\n"
	for _, failure := range []struct {
		name, errorType, message string
		body                     io.Reader
	}{
		{"connection breaks", "api_error", "upstream stream disconnected: unexpected EOF", &errTailReader{data: []byte(text), err: io.ErrUnexpectedEOF}},
		{"line too long", "api_error", "upstream SSE line exceeded 1024 bytes", strings.NewReader(text + "data: " + strings.Repeat("x", 70_000))},
		{"silence", "timeout_error", "upstream stream idle for 1s", io.MultiReader(strings.NewReader(text), silence{})},
	} {
		t.Run(failure.name, func(t *testing.T) {
			t.Parallel()
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(failure.body)}}
			service := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: 1024, StreamDataIntervalTimeout: 1}, upstream)
			body := []byte(`{"model":"gemini-3.1-pro-high","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
			c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/messages", body)

			_, err := service.Forward(context.Background(), c, newAntigravityCompatAccount(AccountTypeOAuth), body, false)

			require.Error(t, err)
			require.True(t, IsResponseCommitted(c), "the handler would append another error")
			require.Equal(t, 1, strings.Count(recorder.Body.String(), "event: error\n"))
			events := sseDataOf(recorder.Body.String())
			require.JSONEq(t, `{"type":"error","error":{"type":"`+failure.errorType+`","message":"`+failure.message+`"}}`, events[len(events)-1])
		})
	}
}

// silence is a connection on which nothing arrives any more.
type silence struct{}

func (silence) Read([]byte) (int, error) {
	time.Sleep(3 * time.Second)
	return 0, io.EOF
}

func usageOf(chunks []string) (tokens int) {
	for _, chunk := range chunks {
		usage := gjson.Get(chunk, "usageMetadata")
		tokens = max(tokens, int(usage.Get("promptTokenCount").Int()+usage.Get("candidatesTokenCount").Int()+usage.Get("thoughtsTokenCount").Int()))
	}
	return tokens
}

// howAnswerEnded reads the end of an answer like a client of its format.
func howAnswerEnded(answer string) string {
	events := []gjson.Result{gjson.Parse(answer)}
	if !gjson.Valid(answer) {
		events = nil
		for _, payload := range sseDataOf(answer) {
			events = append(events, gjson.Parse(payload))
		}
	}
	ended, calls := "no end", false
	for _, event := range events {
		response := event
		if inner := event.Get("response"); inner.Exists() {
			response = inner
		}
		for _, path := range []string{`content.#(type=="tool_use")`, `content_block.type`, `output.#(type=="function_call")`, "choices.0.message.tool_calls", "choices.0.delta.tool_calls"} {
			if found := response.Get(path); found.Exists() && (found.IsObject() || found.IsArray() || found.Str == "tool_use") {
				calls = true
			}
		}
		switch reason := response.Get("stop_reason").Str + response.Get("delta.stop_reason").Str + response.Get("choices.0.finish_reason").Str; reason {
		case "":
		case "end_turn", "stop":
			ended = "finished"
		case "tool_use", "tool_calls":
			ended = "tool call"
			if !calls {
				ended = "lost tool call"
			}
		case "max_tokens", "length":
			ended = "cut off"
		case "refusal", "content_filter":
			ended = "declined"
		default:
			ended = reason
		}
		switch response.Get("status").Str + response.Get("incomplete_details.reason").Str {
		case "completed":
			if response.Get("output").Exists() {
				ended = "finished"
				if calls {
					ended = "tool call"
				}
			}
		case "incompletemax_output_tokens":
			ended = "cut off"
		case "incompletecontent_filter", "failedcontent_filter":
			ended = "declined"
		case "failed":
			ended = "failed"
		}
		if event.Get("error").Exists() {
			ended = "failed"
		}
	}
	return ended
}
