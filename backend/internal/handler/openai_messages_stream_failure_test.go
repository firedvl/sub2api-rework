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
	const cutOff = "Upstream response stream ended before completion"
	const interrupted = "Upstream response stream was interrupted"

	broken := func(text string) io.Reader {
		return io.MultiReader(strings.NewReader(text), failingReader{errors.New("connection reset by peer")})
	}
	tests := []struct {
		name        string
		account     service.Account
		body        io.Reader
		wantType    string
		wantMessage string
	}{
		{"responses upstream ends early", responsesAPIAccount(), strings.NewReader(responsesText), "api_error", cutOff},
		{"responses upstream connection breaks", responsesAPIAccount(), broken(responsesText), "api_error", interrupted},
		{"claude upstream ends early", nativeClaudeAccount(), strings.NewReader(claudeText), "api_error", cutOff},
		{"claude upstream connection breaks", nativeClaudeAccount(), broken(claudeText), "api_error", interrupted},
		{"claude upstream reports its own error", nativeClaudeAccount(), strings.NewReader(claudeText + claudeError), "overloaded_error", "Overloaded"},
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
