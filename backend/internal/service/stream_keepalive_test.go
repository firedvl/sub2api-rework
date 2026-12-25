package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// upstreamThatPauses sends the parts of a stream with a pause before each one but
// the first.
func upstreamThatPauses(pause time.Duration, parts ...string) *http.Response {
	reader, writer := io.Pipe()
	go func() {
		for i, part := range parts {
			if i > 0 {
				time.Sleep(pause)
			}
			if _, err := io.WriteString(writer, part); err != nil {
				return
			}
		}
		_ = writer.Close()
	}()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       reader,
	}
}

// A model can think for minutes without sending anything a client may see. Proxies
// and clients close a connection that stays quiet for that long.
func TestEveryStreamStaysAliveWhileTheModelThinks(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		claudeStart = "event: message_start\n" +
			`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-opus-5-6","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
		// Claude's own pings must not count, because these clients never see them.
		claudePing = "event: ping\ndata: {\"type\": \"ping\"}\n\n"
		claudeRest = "event: content_block_start\n" +
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
			"event: content_block_delta\n" +
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"the answer"}}` + "\n\n" +
			"event: content_block_stop\n" +
			`data: {"type":"content_block_stop","index":0}` + "\n\n" +
			"event: message_delta\n" +
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n" +
			"event: message_stop\n" +
			`data: {"type":"message_stop"}` + "\n\n"

		chatStart = `data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Let me think. "}}]}` + "\n\n"
		// So do the comments of chat providers such as OpenRouter.
		chatComment = ": PROCESSING\n\n"
		chatRest    = `data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"the answer"}}]}` + "\n\n" +
			`data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}` + "\n\n" +
			"data: [DONE]\n\n"

		openAIStart = `data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}` + "\n\n" +
			`data: {"type":"response.output_text.delta","delta":"Let me think. "}` + "\n\n"
		openAIKeepalive = `data: {"type":"keepalive","sequence_number":3}` + "\n\n"
		openAIRest      = `data: {"type":"response.output_text.delta","delta":"the answer"}` + "\n\n" +
			`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n\n"

		geminiStart = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Let me think. "}]}}]}` + "\r\n\r\n"
		geminiRest  = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"the answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5}}` + "\r\n\r\n"
	)
	claude := []string{claudeStart, claudePing, claudeRest}
	chat := []string{chatStart, chatComment, chatRest}
	gemini := []string{geminiStart, "", geminiRest}
	// These two check only once per interval, so they get twice the time.
	openAI := []string{openAIStart, openAIKeepalive, openAIKeepalive, openAIKeepalive, openAIRest}

	const model = "claude-opus-5-6"
	noTools := apicompat.ResponsesClientToolMapping{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

	const ping = "event: ping\ndata: {\"type\": \"ping\"}"
	geminiToGemini := func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
		_, err := (&GeminiMessagesCompatService{cfg: cfg}).handleNativeStreamingResponse(c, resp, time.Now(), false, &Account{ID: 1, Platform: PlatformGemini}, "")
		return err
	}

	streams := []struct {
		name  string
		parts []string
		frame string
		run   func(*config.Config, *gin.Context, *http.Response) error
	}{
		{"claude account to responses", claude, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&GatewayService{cfg: cfg}).handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), noTools)
			return err
		}},
		{"claude account to chat", claude, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&GatewayService{cfg: cfg}).handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now())
			return err
		}},
		{"claude protocol to responses", claude, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).handleResponsesStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), noTools)
			return err
		}},
		{"claude protocol to chat", claude, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).handleCCStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now())
			return err
		}},
		{"chat provider to claude", chat, ping, func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).streamChatCompletionsAsAnthropic(c, resp, account, model, model, model, nil, nil, time.Now())
			return err
		}},
		{"chat provider to responses", chat, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).streamChatCompletionsAsResponses(c, resp, account, model, nil, nil, false, nil, model, model, nil, nil, time.Now())
			return err
		}},
		{"chat provider to chat", []string{chatStart, "", chatRest}, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).streamRawChatCompletions(c, resp, account, model, model, model, nil, nil, time.Now(), 0)
			return err
		}},
		{"openai to claude", openAI, "event: ping\ndata: {\"type\":\"ping\"}", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).handleAnthropicStreamingResponse(resp, c, account, model, model, model, time.Now())
			return err
		}},
		{"openai to chat", openAI, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&OpenAIGatewayService{cfg: cfg}).handleChatStreamingResponse(resp, c, account, model, model, model, time.Now(), 0)
			return err
		}},
		{"gemini to claude", gemini, ping, func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&GeminiMessagesCompatService{cfg: cfg}).handleStreamingResponse(c, resp, time.Now(), model)
			return err
		}},
		{"gemini to chat", gemini, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			_, err := (&GeminiMessagesCompatService{cfg: cfg}).handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), model, false, false)
			return err
		}},
		{"gemini to responses", gemini, ":", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			gemini := &GeminiMessagesCompatService{cfg: cfg, httpUpstream: &anthropicHTTPUpstreamRecorder{resp: resp}}
			account := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}}
			_, err := gemini.ForwardAsResponses(context.Background(), c, account, []byte(`{"model":"gemini","input":"hi","stream":true}`))
			return err
		}},
		{"gemini to gemini", gemini, ":", geminiToGemini},
		// Google's own Go and Python SDKs fail on a comment.
		{"gemini to google sdk", gemini, "", func(cfg *config.Config, c *gin.Context, resp *http.Response) error {
			c.Request.Header.Set("User-Agent", "google-genai-sdk/1.71.0 gl-go/go1.28")
			return geminiToGemini(cfg, c, resp)
		}},
	}

	for _, tt := range streams {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{}
			cfg.Gateway.StreamKeepaliveInterval = 1

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			writer := c.Writer

			// The upstream itself never waits for a whole second.
			require.NoError(t, tt.run(cfg, c, upstreamThatPauses(700*time.Millisecond, tt.parts...)))
			require.Equal(t, writer, c.Writer, "the handler gets its writer back")

			var frames, answerAt, frameAt int
			for i, event := range strings.Split(strings.TrimSpace(strings.ReplaceAll(rec.Body.String(), "\r\n", "\n")), "\n\n") {
				if event == tt.frame {
					frames++
					frameAt = i
					continue
				}
				if strings.Contains(event, "the answer") && answerAt == 0 {
					answerAt = i
				}
				requireWholeSSEEvent(t, event)
			}
			if tt.frame == "" {
				return
			}
			require.Positive(t, frames, "the client heard nothing for too long:\n%s", rec.Body.String())
			require.Less(t, frameAt, answerAt, "it must arrive while the model thinks")
		})
	}
}

func TestStreamKeepaliveWaitsForAWholeEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	original := c.Writer

	stop := startStreamKeepalive(c, time.Hour, ":\n\n")
	w, ok := c.Writer.(*streamKeepaliveWriter)
	require.True(t, ok)
	want := ""
	send := func(text string) {
		t.Helper()
		_, err := io.WriteString(c.Writer, text)
		require.NoError(t, err)
		want += text
		w.beat()
		require.Equal(t, want, rec.Body.String(), "the client just heard from us")
	}
	anHourLater := func(frame string) {
		t.Helper()
		w.lastWrite = w.lastWrite.Add(-time.Hour)
		w.beat()
		want += frame
		require.Equal(t, want, rec.Body.String())
	}

	anHourLater("") // an error may still need its own status, or another account may answer
	for _, newline := range []string{"\n", "\r\n"} {
		send("event: message" + newline)
		anHourLater("")
		send("data: {}" + newline)
		anHourLater("")
		send(newline)
		anHourLater(":\n\n")
		anHourLater(":\n\n") // for as long as the silence lasts
	}

	stop()
	anHourLater("")
	require.Equal(t, original, c.Writer)

	keepStreamAlive(c, &config.Config{}, ":\n\n")()
	require.Equal(t, original, c.Writer, "0 turns it off")
}

func requireWholeSSEEvent(t *testing.T, event string) {
	t.Helper()
	data := ""
	for _, line := range strings.Split(event, "\n") {
		if payload, ok := strings.CutPrefix(line, "data: "); ok {
			data = payload
			continue
		}
		require.True(t, strings.HasPrefix(line, "event: "), "unexpected line %q", line)
	}
	require.True(t, data == "[DONE]" || json.Valid([]byte(data)), "broken event %q", event)
}
