package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A tool call cut off by the output limit is not valid JSON. It used to make the
// whole answer unencodable, so the client got an empty HTTP 200.
func TestToolCallsWithoutUsableArgumentsStillGiveAnAnswer(t *testing.T) {
	fromChat := func(arguments, finishReason string) *AnthropicResponse {
		return ChatCompletionsResponseToAnthropic(&ChatCompletionsResponse{Choices: []ChatChoice{{
			Message: ChatMessage{Role: "assistant", ToolCalls: []ChatToolCall{{
				ID: "call_1", Type: "function",
				Function: ChatFunctionCall{Name: "Write", Arguments: arguments},
			}}},
			FinishReason: finishReason,
		}}}, "gpt-5.6")
	}
	fromResponses := func(arguments, status, reason string) *AnthropicResponse {
		resp := &ResponsesResponse{ID: "resp_1", Status: status, Output: []ResponsesOutput{{
			Type: "function_call", CallID: "call_1", Name: "Write", Arguments: arguments,
		}}}
		if reason != "" {
			resp.IncompleteDetails = &ResponsesIncompleteDetails{Reason: reason}
		}
		return ResponsesToAnthropic(resp, "gpt-5.6")
	}

	const cutOff = `{"path":"/tm`
	tests := map[string]struct {
		response   *AnthropicResponse
		stopReason string
		input      string
	}{
		"chat cut off":           {fromChat(cutOff, "length"), "max_tokens", ""},
		"chat malformed":         {fromChat(cutOff, "tool_calls"), "end_turn", ""},
		"chat no arguments":      {fromChat(" ", "tool_calls"), "tool_use", `{}`},
		"chat complete":          {fromChat(`{"path":"/tmp"}`, "tool_calls"), "tool_use", `{"path":"/tmp"}`},
		"responses cut off":      {fromResponses(cutOff, "incomplete", "max_output_tokens"), "max_tokens", ""},
		"responses malformed":    {fromResponses(cutOff, "completed", ""), "end_turn", ""},
		"responses no arguments": {fromResponses("", "completed", ""), "tool_use", `{}`},
		"responses complete":     {fromResponses(`{"path":"/tmp"}`, "completed", ""), "tool_use", `{"path":"/tmp"}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := json.Marshal(tt.response)
			require.NoError(t, err)
			require.Equal(t, tt.stopReason, AnthropicStopReasonString(tt.response.StopReason))
			require.Len(t, tt.response.Content, 1)
			block := tt.response.Content[0]
			if tt.input == "" {
				require.Equal(t, "text", block.Type)
				return
			}
			require.Equal(t, "tool_use", block.Type)
			require.JSONEq(t, tt.input, string(block.Input))
		})
	}
}

// Clients keep such a call in their history and send it with every later request.
func TestBrokenToolCallInHistoryDoesNotBreakTheConversation(t *testing.T) {
	convert := func(t *testing.T, arguments string) []AnthropicMessage {
		t.Helper()
		input, err := json.Marshal([]map[string]any{
			{"role": "user", "content": "write a file"},
			{"type": "function_call", "call_id": "call_1", "name": "Write", "arguments": arguments},
			{"type": "function_call_output", "call_id": "call_1", "output": "result"},
			{"role": "user", "content": "try again"},
		})
		require.NoError(t, err)
		out, err := ResponsesToAnthropicRequest(&ResponsesRequest{Model: "claude-opus-5-6", Input: input})
		require.NoError(t, err)
		for _, message := range out.Messages {
			require.NotContains(t, []string{"", "null"}, string(message.Content), "Anthropic rejects a message without content")
		}
		return out.Messages
	}

	for _, broken := range []string{`{"path":"/tm`, `"/tmp"`, `[1]`} {
		messages := convert(t, broken)
		encoded, err := json.Marshal(messages)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), "tool_use", "arguments %s", broken)
		require.NotContains(t, string(encoded), "tool_result", "arguments %s", broken)
		require.Contains(t, string(encoded), "try again")
	}
	for arguments, input := range map[string]string{"": `{}`, " ": `{}`, "null": `{}`, `{"path":"/tmp"}`: `{"path":"/tmp"}`} {
		var blocks []AnthropicContentBlock
		require.NoError(t, json.Unmarshal(convert(t, arguments)[1].Content, &blocks))
		require.Len(t, blocks, 1)
		require.Equal(t, "tool_use", blocks[0].Type)
		require.JSONEq(t, input, string(blocks[0].Input))
	}
}
