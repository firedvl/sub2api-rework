//go:build unit

package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// Chunks of a chat-only upstream.
const (
	chatText        = `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{"role":"assistant","content":"Half an ans"},"finish_reason":null}]}` + "\n\n"
	chatFinished    = `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	chatUsage       = `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}` + "\n\n"
	chatDone        = "data: [DONE]\n\n"
	chatError       = `data: {"error":{"message":"Provider disconnected unexpectedly","code":502}}` + "\n\n"
	chatErrorFinish = `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","model":"gpt-5.4","error":{"code":"server_error","message":"Provider disconnected unexpectedly"},"choices":[{"index":0,"delta":{"content":""},"finish_reason":"error"}]}` + "\n\n"
)

const (
	cutOff      = "Upstream response stream ended before completion"
	interrupted = "Upstream response stream was interrupted"
)

func brokenStream(text string) io.Reader {
	return io.MultiReader(strings.NewReader(text), failingReader{errors.New("connection reset by peer")})
}

func nativeClaudeAccount() service.Account {
	return apiKeyAccount(service.PlatformKimi, map[string]any{"api_protocol": service.APIProtocolAnthropic}, nil)
}

func messagesRequest(stream bool) string {
	return fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`, stream)
}

type messagesEvent struct{ name, data string }

func messagesEvents(t *testing.T, body string) []messagesEvent {
	t.Helper()
	var events []messagesEvent
	for _, frame := range strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		name, data, ok := strings.Cut(frame, "\n")
		require.True(t, ok, "incomplete event %q in %q", frame, body)
		events = append(events, messagesEvent{
			name: strings.TrimPrefix(name, "event: "),
			data: strings.TrimPrefix(data, "data: "),
		})
	}
	return events
}

func TestBrokenMessagesStreamEndsWithOneError(t *testing.T) {
	const responsesText = "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
		"event: response.output_item.added\n" +
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}` + "\n\n" +
		"event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"Half an ans"}` + "\n\n"
	const claudeText = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}` + "\n\n" +
		"event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Half an ans"}}` + "\n\n"
	const claudeError = "event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"
	tests := []struct {
		name        string
		account     service.Account
		body        io.Reader
		wantType    string
		wantMessage string
	}{
		{"responses upstream ends early", responsesAPIAccount(), strings.NewReader(responsesText), "api_error", cutOff},
		{"responses upstream connection breaks", responsesAPIAccount(), brokenStream(responsesText), "api_error", interrupted},
		{"claude upstream ends early", nativeClaudeAccount(), strings.NewReader(claudeText), "api_error", cutOff},
		{"claude upstream connection breaks", nativeClaudeAccount(), brokenStream(claudeText), "api_error", interrupted},
		{"claude upstream reports its own error", nativeClaudeAccount(), strings.NewReader(claudeText + claudeError), "overloaded_error", "Overloaded"},
		{"chat upstream ends early", chatOnlyAccount(), strings.NewReader(chatText), "api_error", cutOff},
		{"chat upstream connection breaks", chatOnlyAccount(), brokenStream(chatText), "api_error", interrupted},
		{"chat upstream reports an error", chatOnlyAccount(), strings.NewReader(chatText + chatError), "api_error", "Provider disconnected unexpectedly"},
		{"chat upstream reports an error and says done", chatOnlyAccount(), strings.NewReader(chatText + chatErrorFinish + chatDone), "api_error", "Provider disconnected unexpectedly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveOpenAI(t, "/v1/messages", messagesRequest(true), tt.account, &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: tt.body})

			events := messagesEvents(t, rec.Body.String())
			require.Contains(t, rec.Body.String(), "Half an ans")
			var errorEvents []messagesEvent
			for _, event := range events {
				require.NotEqual(t, "message_stop", event.name)
				if event.name == "error" {
					errorEvents = append(errorEvents, event)
				}
			}
			require.Len(t, errorEvents, 1, rec.Body.String())
			require.Equal(t, events[len(events)-1], errorEvents[0], "the error must be the last event")
			require.Equal(t, "error", gjson.Get(errorEvents[0].data, "type").String())
			require.Equal(t, tt.wantType, gjson.Get(errorEvents[0].data, "error.type").String())
			require.Equal(t, tt.wantMessage, gjson.Get(errorEvents[0].data, "error.message").String())
		})
	}
}

// A finished JSON error must stay valid JSON.
func TestMessagesErrorReplyIsNotFollowedByAnEvent(t *testing.T) {
	tests := []struct {
		name     string
		account  service.Account
		stream   bool
		upstream cannedUpstream
		want     string
	}{
		{"rejected by a responses upstream", responsesAPIAccount(), true,
			cannedUpstream{status: http.StatusBadRequest, contentType: "application/json", body: strings.NewReader(`{"error":{"message":"invalid roles","type":"invalid_request_error"}}`)}, "invalid roles"},
		{"rejected by a claude upstream", nativeClaudeAccount(), true,
			cannedUpstream{status: http.StatusBadRequest, contentType: "application/json", body: strings.NewReader(`{"type":"error","error":{"message":"invalid roles","type":"invalid_request_error"}}`)}, "invalid roles"},
		{"unreadable answer from a chat upstream", chatOnlyAccount(), false,
			cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(`<html>`)}, "Failed to parse upstream response"},
		{"answer from a chat upstream is too large", chatOnlyAccount(), false,
			cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(strings.Repeat("x", 5000))}, "Upstream response too large"},
		{"answer from a claude upstream is too large", nativeClaudeAccount(), false,
			cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(strings.Repeat("x", 5000))}, "Upstream response too large"},
		{"responses upstream ends early without streaming", responsesAPIAccount(), false,
			cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: strings.NewReader("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n")}, "Upstream stream ended without a terminal response event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveOpenAI(t, "/v1/messages", messagesRequest(tt.stream), tt.account, &tt.upstream)

			require.GreaterOrEqual(t, rec.Code, http.StatusBadRequest)
			require.True(t, gjson.Valid(rec.Body.String()), rec.Body.String())
			require.Equal(t, "error", gjson.Get(rec.Body.String(), "type").String())
			require.Equal(t, tt.want, gjson.Get(rec.Body.String(), "error.message").String())
		})
	}
}

func TestBrokenResponsesStreamEndsWithOneFailure(t *testing.T) {
	const request = `{"model":"gpt-5.4","input":"hi","stream":true}`
	tests := []struct {
		name        string
		body        io.Reader
		wantCode    string
		wantMessage string
	}{
		{"chat upstream ends early", strings.NewReader(chatText), "upstream_stream_truncated", cutOff},
		{"chat upstream connection breaks", brokenStream(chatText), "upstream_stream_read_error", interrupted},
		{"chat upstream reports an error", strings.NewReader(chatText + chatError), "upstream_error", "Provider disconnected unexpectedly"},
		{"chat upstream reports an error and says done", strings.NewReader(chatText + chatErrorFinish + chatDone), "upstream_error", "Provider disconnected unexpectedly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serveOpenAI(t, "/v1/responses", request, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: tt.body})

			require.Contains(t, rec.Body.String(), "Half an ans")
			require.NotContains(t, rec.Body.String(), "response.completed")
			events := messagesEvents(t, rec.Body.String())
			last := events[len(events)-1]
			require.Equal(t, "response.failed", last.name, rec.Body.String())
			require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
			require.Equal(t, tt.wantCode, gjson.Get(last.data, "response.error.code").String())
			require.Equal(t, tt.wantMessage, gjson.Get(last.data, "response.error.message").String())
		})
	}
}

// A chat upstream may stop after any of its final signals.
func TestFinishedChatStreamIsNotReportedAsBroken(t *testing.T) {
	bodies := map[string]func() io.Reader{
		"finish reason only":                 func() io.Reader { return strings.NewReader(chatText + chatFinished) },
		"finish reason and usage":            func() io.Reader { return strings.NewReader(chatText + chatFinished + chatUsage) },
		"done only":                          func() io.Reader { return strings.NewReader(chatText + chatDone) },
		"connection breaks after the answer": func() io.Reader { return brokenStream(chatText + chatFinished + chatUsage) },
		"empty error field": func() io.Reader {
			return strings.NewReader(strings.Replace(chatText, `"id"`, `"error":null,"id"`, 1) + chatFinished + chatDone)
		},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			messages := serveOpenAI(t, "/v1/messages", messagesRequest(true), chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: body()})
			require.Contains(t, messages.Body.String(), "event: message_stop")
			require.NotContains(t, messages.Body.String(), "event: error")

			responses := serveOpenAI(t, "/v1/responses", `{"model":"gpt-5.4","input":"hi","stream":true}`, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: body()})
			require.Contains(t, responses.Body.String(), "event: response.completed")
			require.NotContains(t, responses.Body.String(), "response.failed")
		})
	}
}

func TestCutOffChatStreamWithRunningUsageEndsWithAnError(t *testing.T) {
	const withUsage = `data: {"id":"1","object":"chat.completion.chunk","model":"grok-4.6","choices":[{"index":0,"delta":{"role":"assistant","content":"Half an ans"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}` + "\n\n"
	requests := map[string]string{
		"/v1/chat/completions": `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		"/v1/messages":         messagesRequest(true),
		"/v1/responses":        `{"model":"gpt-5.4","input":"hi","stream":true}`,
	}
	for path, request := range requests {
		t.Run(path, func(t *testing.T) {
			rec := serveOpenAI(t, path, request, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: strings.NewReader(withUsage)})

			require.Contains(t, rec.Body.String(), "Half an ans")
			require.Contains(t, rec.Body.String(), cutOff)
		})
	}
}
