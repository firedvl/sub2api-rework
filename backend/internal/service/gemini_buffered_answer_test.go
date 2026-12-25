//go:build unit

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Google Code Assist only streams, so the gateway joins the chunks for a client
// that asked for the whole answer.
func TestGeminiBufferedAnswerKeepsEveryPart(t *testing.T) {
	const (
		toolThenEmptyText = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Looking it up."}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1}}
{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"q":"x"}},"thoughtSignature":"tool-signature"},{"functionCall":{"name":"now"}}]}}]}
{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9}}`
		cutOff = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Once upon"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2}}
{"candidates":[{"content":{"role":"model","parts":[{"text":" a time"}]}}]}
{"candidates":[{"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9}}`
		thoughts = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Let me think.","thought":true}]}}]}
{"candidates":[{"content":{"role":"model","parts":[{"text":"42"}]}}]}
{"candidates":[{"content":{"role":"model","parts":[{"text":".","thoughtSignature":"text-signature"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9}}`
	)
	stream := func(chunks string) *http.Response {
		var body strings.Builder
		for chunk := range strings.Lines(chunks) {
			body.WriteString(`data: {"response":` + strings.TrimSpace(chunk) + "}\n\n")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body.String()))}
	}
	antigravity := newAntigravityTestService(&config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}})

	native := map[string]func(t *testing.T, chunks string) gjson.Result{
		"code assist": func(t *testing.T, chunks string) gjson.Result {
			answer, _, err := collectGeminiSSE(stream(chunks).Body, true)
			require.NoError(t, err)
			encoded, err := json.Marshal(answer)
			require.NoError(t, err)
			return gjson.ParseBytes(encoded)
		},
		"antigravity": func(t *testing.T, chunks string) gjson.Result {
			c, rec := newGeminiNativeTestContext(t)
			result, err := antigravity.handleGeminiStreamToNonStreaming(c, stream(chunks), time.Now())
			require.NoError(t, err)
			require.Equal(t, 9, result.usage.OutputTokens)
			return gjson.ParseBytes(rec.Body.Bytes())
		},
	}
	for name, collect := range native {
		t.Run(name, func(t *testing.T) {
			answer := collect(t, toolThenEmptyText)
			require.JSONEq(t, `[
				{"text":"Looking it up."},
				{"functionCall":{"name":"lookup","args":{"q":"x"}},"thoughtSignature":"tool-signature"},
				{"functionCall":{"name":"now"}}
			]`, answer.Get("candidates.0.content.parts").Raw)
			require.Equal(t, "STOP", answer.Get("candidates.0.finishReason").String())
			require.Equal(t, int64(9), answer.Get("usageMetadata.candidatesTokenCount").Int())

			answer = collect(t, cutOff)
			require.JSONEq(t, `[{"text":"Once upon a time"}]`, answer.Get("candidates.0.content.parts").Raw)
			require.Equal(t, "MAX_TOKENS", answer.Get("candidates.0.finishReason").String())
			require.Equal(t, int64(9), answer.Get("usageMetadata.candidatesTokenCount").Int())

			answer = collect(t, thoughts)
			require.JSONEq(t, `[
				{"text":"Let me think.","thought":true},
				{"text":"42.","thoughtSignature":"text-signature"}
			]`, answer.Get("candidates.0.content.parts").Raw)
		})
	}

	claude := map[string]func(t *testing.T, chunks string) gjson.Result{
		"code assist": func(t *testing.T, chunks string) gjson.Result {
			answer, _, err := collectGeminiSSE(stream(chunks).Body, true)
			require.NoError(t, err)
			raw, err := json.Marshal(answer)
			require.NoError(t, err)
			message, _, err := convertGeminiToClaudeMessage(answer, "claude-opus-5-6", raw, false, false)
			require.NoError(t, err)
			encoded, err := json.Marshal(message)
			require.NoError(t, err)
			return gjson.ParseBytes(encoded)
		},
		"antigravity": func(t *testing.T, chunks string) gjson.Result {
			c, _ := newGeminiNativeTestContext(t)
			message, result, err := antigravity.collectClaudeStreamResponse(c, stream(chunks), time.Now(), "claude-opus-5-6")
			require.NoError(t, err)
			require.Equal(t, 9, result.usage.OutputTokens)
			return gjson.ParseBytes(message)
		},
	}
	for name, collect := range claude {
		t.Run("as Claude message/"+name, func(t *testing.T) {
			message := collect(t, toolThenEmptyText)
			require.Equal(t, "tool_use", message.Get("stop_reason").String())
			require.Equal(t, `["text","tool_use","tool_use"]`, message.Get("content.#.type").Raw)
			require.JSONEq(t, `{"q":"x"}`, message.Get("content.1.input").Raw)
			require.JSONEq(t, `{}`, message.Get("content.2.input").Raw)

			message = collect(t, cutOff)
			require.Equal(t, "Once upon a time", message.Get("content.0.text").String())
			require.Equal(t, "max_tokens", message.Get("stop_reason").String())
			require.Equal(t, int64(9), message.Get("usage.output_tokens").Int())
		})
	}
}

// Claude clients add up the three input counts to see how full the context is.
func TestGeminiAnswerReportsCachedInputToClaudeClients(t *testing.T) {
	const chunk = `{"candidates":[{"content":{"parts":[{"text":"Hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"cachedContentTokenCount":900,"candidatesTokenCount":5}}`
	const want = `{"input_tokens":100,"cache_read_input_tokens":900,"output_tokens":5}`

	var parsed map[string]any
	require.NoError(t, json.Unmarshal([]byte(chunk), &parsed))
	message, _, err := convertGeminiToClaudeMessage(parsed, "claude-opus-5-6", []byte(chunk), false, true)
	require.NoError(t, err)
	encoded, err := json.Marshal(message["usage"])
	require.NoError(t, err)
	require.JSONEq(t, want, string(encoded))

	stream := runGeminiStream(t, "data: "+chunk+"\n\n", func(c *gin.Context, resp *http.Response) error {
		_, err := (&GeminiMessagesCompatService{}).handleStreamingResponse(c, resp, time.Now(), "claude-opus-5-6")
		return err
	})
	var usage string
	for _, event := range sseTestData(stream) {
		if event.Get("type").String() == "message_delta" {
			usage = event.Get("usage").Raw
		}
	}
	require.JSONEq(t, want, usage)
}
