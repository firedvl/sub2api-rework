package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// claudeBridge is one way a Claude stream becomes an answer in an OpenAI format.
type claudeBridge struct {
	name   string
	chat   bool
	stream bool
	// native bridges run behind the OpenAI handler, which records the usage of a
	// failed request itself and needs the error for account health.
	native bool
	run    func(*gin.Context, *http.Response) (inputTokens, outputTokens int, err error)
}

func claudeBridges() []claudeBridge {
	const model = "claude-sonnet-5-6"
	gateway := func(result *ForwardResult, err error) (int, int, error) {
		if result == nil {
			return 0, 0, err
		}
		return result.Usage.InputTokens, result.Usage.OutputTokens, err
	}
	native := func(result *OpenAIForwardResult, err error) (int, int, error) {
		if result == nil {
			return 0, 0, err
		}
		return result.Usage.InputTokens, result.Usage.OutputTokens, err
	}
	noTools := apicompat.ResponsesClientToolMapping{}
	return []claudeBridge{
		{name: "responses stream", stream: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return gateway((&GatewayService{}).handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), noTools))
		}},
		{name: "responses buffered", run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return gateway((&GatewayService{}).handleResponsesBufferedStreamingResponse(resp, c, model, model, nil, time.Now(), noTools))
		}},
		{name: "chat stream", chat: true, stream: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return gateway((&GatewayService{}).handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now()))
		}},
		{name: "chat buffered", chat: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return gateway((&GatewayService{}).handleCCBufferedFromAnthropic(resp, c, model, model, nil, time.Now()))
		}},
		{name: "native responses stream", stream: true, native: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return native((&OpenAIGatewayService{}).handleResponsesStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), noTools))
		}},
		{name: "native responses buffered", native: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return native((&OpenAIGatewayService{}).handleResponsesBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), noTools))
		}},
		{name: "native chat stream", chat: true, stream: true, native: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return native((&OpenAIGatewayService{}).handleCCStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now()))
		}},
		{name: "native chat buffered", chat: true, native: true, run: func(c *gin.Context, resp *http.Response) (int, int, error) {
			return native((&OpenAIGatewayService{}).handleCCBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now()))
		}},
	}
}

func TestBrokenClaudeStreamIsNotReportedAsAFinishedAnswer(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const started = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-5-6","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n" +
		"event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Half an ans"}}` + "\n\n"
	const overloaded = "event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded, see https://upstream.test/?key=secret"}}` + "\n\n"
	const cutOff = "Upstream response stream ended before completion"

	tests := []struct {
		name        string
		body        func() io.Reader
		wantMessage string
		wantInput   int
	}{
		{name: "error event", body: func() io.Reader { return strings.NewReader(started + overloaded) }, wantMessage: "Overloaded, see https://upstream.test/?key=***", wantInput: 10},
		{name: "error event first", body: func() io.Reader { return strings.NewReader(overloaded) }, wantMessage: "Overloaded, see https://upstream.test/?key=***"},
		{name: "early end", body: func() io.Reader { return strings.NewReader(started) }, wantMessage: cutOff, wantInput: 10},
		{name: "read error", body: func() io.Reader {
			return io.MultiReader(strings.NewReader(started), iotest.ErrReader(io.ErrUnexpectedEOF))
		}, wantMessage: cutOff, wantInput: 10},
		{name: "announced tool call is missing", body: func() io.Reader {
			return strings.NewReader(started + "event: message_delta\n" +
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}` + "\n\n" +
				"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n")
		}, wantMessage: "The model announced a tool call but sent none", wantInput: 10},
	}

	for _, bridge := range claudeBridges() {
		for _, tt := range tests {
			t.Run(bridge.name+"/"+tt.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(tt.body())}

				input, _, err := bridge.run(c, resp)
				body := rec.Body.String()

				require.Contains(t, body, tt.wantMessage)
				require.NotContains(t, body, `"status":"completed"`)
				require.NotContains(t, body, `"finish_reason":"stop"`)
				require.Equal(t, tt.wantInput, input, "tokens the upstream reported stay on record")
				if bridge.native {
					require.ErrorContains(t, err, "upstream response failed:")
				} else if tt.wantInput > 0 {
					require.NoError(t, err, "the handler records usage only without an error")
				}

				if !bridge.stream {
					require.Equal(t, http.StatusBadGateway, rec.Code)
					require.NotContains(t, body, "Half an ans")
					return
				}
				require.Equal(t, http.StatusOK, rec.Code)
				if bridge.chat {
					require.Contains(t, body, `data: {"error":{`)
					streamErrors := GetOpsStreamErrors(c)
					require.Len(t, streamErrors, 1, "operators must see the failed request")
					require.Equal(t, tt.wantMessage, streamErrors[0].Message)
					return
				}
				require.Contains(t, body, "event: response.failed\n")
			})
		}
	}
}

// A client that hangs up also ends the upstream stream. That is not a failure of
// the upstream, so operators must not see one.
func TestClaudeStreamEndedByTheClientIsNotAnUpstreamFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const started = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-5-6","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"

	for _, bridge := range claudeBridges() {
		t.Run(bridge.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
			body := io.MultiReader(strings.NewReader(started), iotest.ErrReader(context.Canceled))
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(body)}

			input, _, _ := bridge.run(c, resp)
			require.Equal(t, 10, input)
			require.Empty(t, GetOpsStreamErrors(c))
			require.NotContains(t, rec.Body.String(), "response.failed")
			if !bridge.stream {
				require.Equal(t, 499, rec.Code)
			}
		})
	}
}

func TestFinishedClaudeStreamWithoutMessageStopStaysComplete(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const finished = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-5-6","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n" +
		"event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}` + "\n\n" +
		"event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n"

	for _, bridge := range claudeBridges() {
		t.Run(bridge.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			body := io.MultiReader(strings.NewReader(finished), iotest.ErrReader(io.ErrUnexpectedEOF))
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(body)}

			input, output, err := bridge.run(c, resp)
			require.NoError(t, err)
			require.Equal(t, 10, input)
			require.Equal(t, 5, output)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "Hello")
			require.NotContains(t, rec.Body.String(), `"error":{`)
			require.Empty(t, GetOpsStreamErrors(c))
		})
	}
}
