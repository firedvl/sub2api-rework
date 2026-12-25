//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Claude clients on a Bedrock account must see what they see on any other Claude account.
func TestBedrockStreamsForClaudeClients(t *testing.T) {
	forward := func(t *testing.T, resp *http.Response, clientLeaves bool) (string, *gin.Context, *ForwardResult, error) {
		t.Helper()
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		if clientLeaves {
			c.Writer = &nativeGeminiFailWriter{ResponseWriter: c.Writer}
		}
		body := []byte(`{"model":"claude-opus-4-8","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))

		cfg := &config.Config{}
		cfg.Gateway.StreamKeepaliveInterval = 1
		s := &GatewayService{cfg: cfg, httpUpstream: &anthropicHTTPUpstreamRecorder{resp: resp}, rateLimitService: &RateLimitService{cfg: cfg}}
		result, err := s.Forward(context.Background(), c, bedrockTestAccount("key", nil), &ParsedRequest{Body: NewRequestBodyRef(body), Model: "claude-opus-4-8", Stream: true})
		return rec.Body.String(), c, result, err
	}
	answer := append(append([][]byte{}, bedrockAnswerStart...), bedrockAnswerEnd...)
	started := func(frames ...[]byte) *http.Response {
		return bedrockStreamOf(append(append([][]byte{}, bedrockAnswerStart...), frames...)...)
	}
	brokenAfter := func(frames ...[]byte) *http.Response {
		resp := bedrockStreamOf()
		resp.Body = io.NopCloser(&errTailReader{data: bytes.Join(frames, nil), err: errors.New("connection reset")})
		return resp
	}

	t.Run("whole answer", func(t *testing.T) {
		stream, c, result, err := forward(t, bedrockStreamOf(answer...), false)
		require.NoError(t, err)
		require.Equal(t, `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-8","content":[],"stop_reason":null,"usage":{"input_tokens":21,"cache_read_input_tokens":5,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello from Bedrock"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}

event: message_stop
data: {"type":"message_stop","usage":{"input_tokens":21,"output_tokens":9}}

`, stream)
		require.Equal(t, "text/event-stream", c.Writer.Header().Get("Content-Type"))
		require.Equal(t, "aws-request-1", c.Writer.Header().Get("X-Request-Id"))
		require.Equal(t, "aws-request-1", result.RequestID)
		require.Equal(t, "claude-opus-4-8", result.Model)
		require.Equal(t, "eu.anthropic.claude-opus-4-8", result.UpstreamModel)
		require.Equal(t, 21, result.Usage.InputTokens)
		require.Equal(t, 9, result.Usage.OutputTokens)
		require.Equal(t, 5, result.Usage.CacheReadInputTokens)
		require.Nil(t, result.UsageObservationComplete)
	})

	t.Run("the model thinks for a while", func(t *testing.T) {
		resp := upstreamThatPauses(1400*time.Millisecond, string(bytes.Join(answer[:2], nil)), string(bytes.Join(answer[2:], nil)))
		stream, _, _, err := forward(t, resp, false)
		require.NoError(t, err)
		before, _, found := strings.Cut(stream, "event: content_block_delta")
		require.True(t, found)
		require.Contains(t, before, "event: ping\n", "the client heard nothing while the model was thinking")
	})

	t.Run("exception", func(t *testing.T) {
		for _, tt := range []struct {
			kind   string
			status int
		}{
			{"throttlingException", http.StatusTooManyRequests},
			{"serviceUnavailableException", 529},
			{"validationException", http.StatusBadRequest},
			{"internalServerException", http.StatusBadGateway},
			{"modelStreamErrorException", http.StatusBadGateway},
		} {
			for name, resp := range map[string]*http.Response{
				"before the answer": bedrockStreamOf(bedrockException(tt.kind, "the reason")),
				"during the answer": started(bedrockException(tt.kind, "the reason")),
			} {
				t.Run(tt.kind+" "+name, func(t *testing.T) {
					stream, c, result, err := forward(t, resp, false)
					var failover *UpstreamFailoverError
					require.ErrorAs(t, err, &failover, "the handler must learn the reason, and before the answer it can try another account")
					require.Equal(t, tt.status, failover.StatusCode)
					require.Contains(t, string(failover.ResponseBody), "the reason")
					require.Nil(t, result)
					require.Equal(t, name == "during the answer", stream != "")

					events := upstreamErrorEventsFromContext(t, c)
					require.Len(t, events, 1)
					require.Equal(t, "the reason", events[0].Message)
					require.Equal(t, tt.status, events[0].UpstreamStatusCode)
					require.Equal(t, "aws-request-1", events[0].UpstreamRequestID)
				})
			}
		}
	})

	t.Run("connection breaks before the answer", func(t *testing.T) {
		stream, _, _, err := forward(t, brokenAfter(), false)
		var failover *UpstreamFailoverError
		require.ErrorAs(t, err, &failover)
		require.Empty(t, stream)
	})

	for name, resp := range map[string]*http.Response{
		"connection breaks during the answer": brokenAfter(bedrockAnswerStart...),
		"answer ends inside a frame":          started(bedrockAnswerEnd[0][:20]),
		"answer ends without an end":          started(),
	} {
		t.Run(name, func(t *testing.T) {
			stream, _, result, err := forward(t, resp, false)
			require.Error(t, err, "half an answer must not count as a whole one")
			require.Contains(t, stream, "Hello from Bedrock")
			require.NotNil(t, result, "the tokens used so far")
			require.Equal(t, 21, result.Usage.InputTokens)
			require.False(t, *result.UsageObservationComplete)
			require.Empty(t, result.UpstreamResponseModel, "the usage log would call it a different model")
		})
	}

	t.Run("client leaves", func(t *testing.T) {
		_, _, result, err := forward(t, bedrockStreamOf(answer...), true)
		require.NoError(t, err)
		require.True(t, result.ClientDisconnect)
		require.Equal(t, 9, result.Usage.OutputTokens)
	})
}
