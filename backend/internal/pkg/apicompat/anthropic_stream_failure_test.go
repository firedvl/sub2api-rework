package apicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// convertAnthropicStream feeds Anthropic events through the Responses converter
// and ends the stream, the way every caller does.
func convertAnthropicStream(t *testing.T, payloads ...string) ([]ResponsesStreamEvent, *AnthropicEventToResponsesState) {
	t.Helper()
	state := NewAnthropicEventToResponsesState()
	state.Model = "claude-sonnet-5-6"
	var events []ResponsesStreamEvent
	for _, payload := range payloads {
		var event AnthropicStreamEvent
		require.NoError(t, json.Unmarshal([]byte(payload), &event))
		events = append(events, AnthropicEventToResponsesEvents(&event, state)...)
	}
	return append(events, FinalizeAnthropicResponsesStream(state)...), state
}

func responsesEventTypes(events []ResponsesStreamEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

const (
	testAnthropicStart     = `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-5-6","usage":{"input_tokens":10}}}`
	testAnthropicTextStart = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`
	testAnthropicText      = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Half an ans"}}`
	testAnthropicOverload  = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
)

func TestAnthropicStreamFailureReachesResponsesClients(t *testing.T) {
	tests := []struct {
		name        string
		payloads    []string
		wantTypes   []string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "error after some text",
			payloads:    []string{testAnthropicStart, testAnthropicTextStart, testAnthropicText, testAnthropicOverload},
			wantTypes:   []string{"response.created", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.failed"},
			wantCode:    "server_error",
			wantMessage: "Overloaded",
		},
		{
			name:        "error before the message starts",
			payloads:    []string{testAnthropicOverload},
			wantTypes:   []string{"response.failed"},
			wantCode:    "server_error",
			wantMessage: "Overloaded",
		},
		{
			name:        "rate limit keeps the code clients back off on",
			payloads:    []string{testAnthropicStart, `{"type":"error","error":{"type":"rate_limit_error","message":"Slow down"}}`},
			wantTypes:   []string{"response.created", "response.failed"},
			wantCode:    "rate_limit_exceeded",
			wantMessage: "Slow down",
		},
		{
			name:        "error without details",
			payloads:    []string{testAnthropicStart, `{"type":"error"}`},
			wantTypes:   []string{"response.created", "response.failed"},
			wantCode:    "server_error",
			wantMessage: "Upstream response stream ended before completion",
		},
		{
			name:        "stream ends without a stop reason",
			payloads:    []string{testAnthropicStart, testAnthropicTextStart, testAnthropicText},
			wantTypes:   []string{"response.created", "response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.failed"},
			wantCode:    "server_error",
			wantMessage: "Upstream response stream ended before completion",
		},
		{
			name:        "stream ends before the message starts",
			wantTypes:   []string{"response.failed"},
			wantCode:    "server_error",
			wantMessage: "Upstream response stream ended before completion",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events, state := convertAnthropicStream(t, tt.payloads...)
			require.Equal(t, tt.wantTypes, responsesEventTypes(events))

			failed := events[len(events)-1].Response
			require.NotNil(t, failed)
			require.Equal(t, "failed", failed.Status)
			require.NotEmpty(t, failed.ID)
			require.NotNil(t, failed.Error)
			require.Equal(t, tt.wantCode, failed.Error.Code)
			require.Equal(t, tt.wantMessage, failed.Error.Message)
			require.Equal(t, failed.Error, state.Error)
			require.Empty(t, FinalizeAnthropicResponsesStream(state), "a failed stream must end only once")
		})
	}
}

func TestAnthropicStreamFailureDropsOnlyCutOffToolCalls(t *testing.T) {
	const toolStart = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"shell","input":{}}}`
	const cutArguments = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"rm -rf /tmp/bui"}}`
	const wholeArguments = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"ls\"}"}}`

	events, _ := convertAnthropicStream(t, testAnthropicStart, toolStart, cutArguments)
	require.NotContains(t, responsesEventTypes(events), "response.output_item.done", "a client runs a tool call once it is done")
	require.Empty(t, events[len(events)-1].Response.Output)

	events, _ = convertAnthropicStream(t, testAnthropicStart, toolStart, wholeArguments)
	require.Contains(t, responsesEventTypes(events), "response.output_item.done")
	require.Equal(t, "response.failed", events[len(events)-1].Type)
	require.Len(t, events[len(events)-1].Response.Output, 1)
}

func TestAnthropicStreamFailureIsIgnoredAfterTheAnswer(t *testing.T) {
	const stopReason = `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`
	const stop = `{"type":"message_stop"}`
	for name, payloads := range map[string][]string{
		"after the end":         {testAnthropicStart, stopReason, stop, testAnthropicOverload},
		"after the stop reason": {testAnthropicStart, stopReason, testAnthropicOverload},
		"without stop reason":   {testAnthropicStart, stop, testAnthropicOverload},
	} {
		t.Run(name, func(t *testing.T) {
			events, state := convertAnthropicStream(t, payloads...)
			require.Equal(t, []string{"response.created", "response.completed"}, responsesEventTypes(events))
			require.Nil(t, state.Error)

			// Clients that wait for the whole answer follow the same rule.
			var outcome AnthropicStreamOutcome
			for _, payload := range payloads {
				var event AnthropicStreamEvent
				require.NoError(t, json.Unmarshal([]byte(payload), &event))
				outcome.Observe(&event)
			}
			require.Nil(t, outcome.Failure())
		})
	}
}

func TestAnthropicStreamFailureReachesChatClients(t *testing.T) {
	events, _ := convertAnthropicStream(t, testAnthropicStart, testAnthropicTextStart, testAnthropicText, testAnthropicOverload)

	state := NewResponsesEventToChatState()
	state.IncludeUsage = true
	var sse strings.Builder
	for i := range events {
		for _, chunk := range ResponsesEventToChatChunks(&events[i], state) {
			frame, err := ChatChunkToSSE(chunk)
			require.NoError(t, err)
			_, _ = sse.WriteString(frame)
		}
	}
	require.Empty(t, FinalizeResponsesChatStream(state))
	require.Contains(t, sse.String(), "Half an ans")
	// The OpenAI libraries raise an error for this frame.
	require.Contains(t, sse.String(), `data: {"error":{"type":"server_error","code":"server_error","message":"Overloaded"}}`+"\n\n")
	require.NotContains(t, sse.String(), `"finish_reason":"stop"`)
	require.Contains(t, sse.String(), `"prompt_tokens":10`)
}
