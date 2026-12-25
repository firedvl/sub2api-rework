package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// answerEnd is what a client learns about how an answer ended.
type answerEnd struct {
	reason string // stop_reason, finish_reason, or for Responses the reason or error code
	why    string // the explanation for a declined request
	text   string
	tools  int // tool calls in the final message
}

func parseAll[T any](t *testing.T, payloads []string) []T {
	t.Helper()
	parsed := make([]T, len(payloads))
	for i, payload := range payloads {
		require.NoError(t, json.Unmarshal([]byte(payload), &parsed[i]), payload)
	}
	return parsed
}

func endOfResponses(resp *ResponsesResponse) answerEnd {
	end := answerEnd{reason: resp.Status}
	if resp.IncompleteDetails != nil {
		end.reason = resp.IncompleteDetails.Reason
	}
	if resp.Error != nil {
		end.reason = resp.Error.Code
	}
	for _, item := range resp.Output {
		if item.Type == "function_call" {
			end.tools++
		}
		for _, part := range item.Content {
			end.text += part.Text
			end.why += part.Refusal
		}
	}
	return end
}

func endOfChat(resp *ChatCompletionsResponse) answerEnd {
	choice := resp.Choices[0]
	return answerEnd{choice.FinishReason, choice.Message.Refusal, chatMessageContentText(choice.Message.Content), len(choice.Message.ToolCalls)}
}

func endOfClaude(resp *AnthropicResponse) answerEnd {
	end := answerEnd{reason: AnthropicStopReasonString(resp.StopReason)}
	if resp.StopDetails != nil && resp.StopDetails.Explanation != nil {
		end.why = *resp.StopDetails.Explanation
	}
	for _, block := range resp.Content {
		end.text += block.Text
		if block.Type == "tool_use" {
			end.tools++
		}
	}
	return end
}

func endOfChatStream(chunks []ChatCompletionsChunk) answerEnd {
	var end answerEnd
	for _, chunk := range chunks {
		if chunk.Error != nil {
			end.reason = "error " + chunk.Error.Code
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != nil {
				end.text += *choice.Delta.Content
			}
			end.why += choice.Delta.Refusal
			for _, call := range choice.Delta.ToolCalls {
				if call.ID != "" {
					end.tools++
				}
			}
			if choice.FinishReason != nil {
				end.reason += *choice.FinishReason
			}
		}
	}
	return end
}

func endOfClaudeStream(events []AnthropicStreamEvent) answerEnd {
	resp := &AnthropicResponse{}
	for _, event := range events {
		switch event.Type {
		case "content_block_start":
			resp.Content = append(resp.Content, *event.ContentBlock)
		case "content_block_delta":
			resp.Content[*event.Index].Text += event.Delta.Text
		case "message_delta":
			resp.StopReason, resp.StopDetails = &event.Delta.StopReason, event.Delta.StopDetails
		}
	}
	return endOfClaude(resp)
}

// claudeAnswer converts one Claude answer the four ways the gateway does it.
func claudeAnswer(t *testing.T, message string, events ...string) map[string]answerEnd {
	t.Helper()
	whole := parseAll[AnthropicResponse](t, []string{message})[0]
	responses := AnthropicToResponsesResponse(&whole)

	stream, _ := convertAnthropicStream(t, events...)
	chat := NewResponsesEventToChatState()
	var chunks []ChatCompletionsChunk
	for i := range stream {
		chunks = append(chunks, ResponsesEventToChatChunks(&stream[i], chat)...)
	}
	chunks = append(chunks, FinalizeResponsesChatStream(chat)...)

	return map[string]answerEnd{
		"responses":        endOfResponses(responses),
		"responses stream": endOfResponses(stream[len(stream)-1].Response),
		"chat":             endOfChat(ResponsesToChatCompletions(responses, "m")),
		"chat stream":      endOfChatStream(chunks),
	}
}

func gptAnswer(t *testing.T, response string, events ...string) map[string]answerEnd {
	t.Helper()
	whole := parseAll[ResponsesResponse](t, []string{response})[0]
	claude, chat := NewResponsesEventToAnthropicState(), NewResponsesEventToChatState()
	var claudeEvents []AnthropicStreamEvent
	var chunks []ChatCompletionsChunk
	for _, event := range parseAll[ResponsesStreamEvent](t, events) {
		claudeEvents = append(claudeEvents, ResponsesEventToAnthropicEvents(&event, claude)...)
		chunks = append(chunks, ResponsesEventToChatChunks(&event, chat)...)
	}
	return map[string]answerEnd{
		"claude":        endOfClaude(ResponsesToAnthropic(&whole, "m")),
		"claude stream": endOfClaudeStream(claudeEvents),
		"chat":          endOfChat(ResponsesToChatCompletions(&whole, "m")),
		"chat stream":   endOfChatStream(chunks),
	}
}

func chatOnlyAnswer(t *testing.T, completion string, chunks ...string) map[string]answerEnd {
	t.Helper()
	whole := parseAll[ChatCompletionsResponse](t, []string{completion})[0]
	claude := NewChatCompletionsToAnthropicStreamState("m")
	responses := NewChatCompletionsToResponsesStreamState("m")
	var claudeEvents []AnthropicStreamEvent
	for _, chunk := range parseAll[ChatCompletionsChunk](t, chunks) {
		claudeEvents = append(claudeEvents, ChatCompletionsChunkToAnthropicEvents(&chunk, claude)...)
		ChatCompletionsChunkToResponsesEvents(&chunk, responses)
	}
	claudeEvents = append(claudeEvents, FinalizeChatCompletionsAnthropicStream(claude)...)
	responsesEvents := FinalizeChatCompletionsResponsesStream(responses)
	return map[string]answerEnd{
		"claude":           endOfClaude(ChatCompletionsResponseToAnthropic(&whole, "m")),
		"claude stream":    endOfClaudeStream(claudeEvents),
		"responses":        endOfResponses(ChatCompletionsResponseToResponses(&whole, "m", nil, nil, false, nil)),
		"responses stream": endOfResponses(responsesEvents[len(responsesEvents)-1].Response),
	}
}

// A provider that declines a request still answers with status 200. The client has to
// learn it, or an agent stops in the middle of its work without a word.
func TestADeclinedRequestIsNotAFinishedAnswer(t *testing.T) {
	const (
		claudeStart = `{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-5-6","usage":{"input_tokens":10}}}`
		textStart   = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`
		text        = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"First,"}}`
		textStop    = `{"type":"content_block_stop","index":0}`
		toolStart   = `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"run","input":{}}}`
		toolInput   = `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"cmd\":\"ls\"}"}}`
		toolStop    = `{"type":"content_block_stop","index":1}`
		cyber       = `"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"It could enable cyber harm."}`
		messageStop = `{"type":"message_stop"}`
	)

	tests := []struct {
		name string
		got  map[string]answerEnd
		want map[string]answerEnd
	}{
		{
			name: "Claude, before the first word",
			got: claudeAnswer(t, `{"id":"msg_1","model":"claude-opus-5-6","content":[],`+cyber+`}`,
				claudeStart, `{"type":"message_delta","delta":{`+cyber+`},"usage":{"output_tokens":0}}`, messageStop),
			want: map[string]answerEnd{
				"responses": {"content_filter", "It could enable cyber harm.", "", 0},
				// Codex sends the same request up to five more times unless the code says that
				// it is no use.
				"responses stream": {"invalid_prompt", "It could enable cyber harm.", "", 0},
				"chat":             {"content_filter", "It could enable cyber harm.", "", 0},
				"chat stream":      {"content_filter", "It could enable cyber harm.", "", 0},
			},
		},
		{
			name: "Claude, after some text and a complete tool call",
			got: claudeAnswer(t, `{"id":"msg_1","model":"claude-opus-5-6","content":[{"type":"text","text":"First,"},{"type":"tool_use","id":"toolu_1","name":"run","input":{"cmd":"ls"}}],`+cyber+`}`,
				claudeStart, textStart, text, textStop, toolStart, toolInput, toolStop, `{"type":"message_delta","delta":{`+cyber+`}}`, messageStop),
			want: map[string]answerEnd{
				// Anthropic: "Don't run a tool call from a refused response."
				"responses":        {"content_filter", "It could enable cyber harm.", "First,", 0},
				"responses stream": {"invalid_prompt", "It could enable cyber harm.", "First,", 0},
				"chat":             {"content_filter", "It could enable cyber harm.", "First,", 0},
				"chat stream":      {"content_filter", "It could enable cyber harm.", "First,", 1}, // already sent
			},
		},
		{
			name: "Claude, without an explanation and without a last event",
			got: claudeAnswer(t, `{"id":"msg_1","model":"claude-opus-5-6","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":null,"explanation":null}}`,
				claudeStart, `{"type":"message_delta","delta":{"stop_reason":"refusal"}}`),
			want: map[string]answerEnd{
				"responses":        {"content_filter", "The model declined this request.", "", 0},
				"responses stream": {"invalid_prompt", "The model declined this request.", "", 0},
				"chat":             {"content_filter", "The model declined this request.", "", 0},
				"chat stream":      {"content_filter", "The model declined this request.", "", 0},
			},
		},
		{
			name: "Claude, stopped at the end of its context window",
			got: claudeAnswer(t, `{"id":"msg_1","model":"claude-opus-5-6","content":[{"type":"text","text":"First,"}],"stop_reason":"model_context_window_exceeded"}`,
				claudeStart, textStart, text, textStop, `{"type":"message_delta","delta":{"stop_reason":"model_context_window_exceeded"}}`, messageStop),
			want: map[string]answerEnd{
				"responses":        {"max_output_tokens", "", "First,", 0},
				"responses stream": {"max_output_tokens", "", "First,", 0},
				"chat":             {"length", "", "First,", 0},
				"chat stream":      {"length", "", "First,", 0},
			},
		},
		{
			name: "GPT, stopped by its filter",
			got: gptAnswer(t, `{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[]}`,
				`{"type":"response.created","response":{"id":"resp_1"}}`,
				`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[]}}`),
			want: map[string]answerEnd{
				"claude":        {"refusal", "The provider's content filter stopped the answer.", "", 0},
				"claude stream": {"refusal", "The provider's content filter stopped the answer.", "", 0},
				"chat":          {"content_filter", "", "", 0},
				"chat stream":   {"content_filter", "", "", 0},
			},
		},
		{
			// The model's own words are an ordinary answer to a Claude client.
			name: "GPT, declining in its own words",
			got: gptAnswer(t, `{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"I can't help with that."}]}]}`,
				`{"type":"response.created","response":{"id":"resp_1"}}`,
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m1"}}`,
				`{"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"I can't "}`,
				`{"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"help with that."}`,
				`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"I can't help with that."}]}]}}`),
			want: map[string]answerEnd{
				"claude":        {"end_turn", "", "I can't help with that.", 0},
				"claude stream": {"end_turn", "", "I can't help with that.", 0},
				"chat":          {"stop", "I can't help with that.", "", 0},
				"chat stream":   {"stop", "I can't help with that.", "", 0},
			},
		},
		{
			name: "chat-only provider, stopped by its filter",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","content":"First,"},"finish_reason":"content_filter"}]}`,
				`{"id":"c1","choices":[{"delta":{"content":"First,"}}]}`,
				`{"id":"c1","choices":[{"delta":{},"finish_reason":"content_filter"}]}`),
			want: map[string]answerEnd{
				"claude":           {"refusal", "The provider's content filter stopped the answer.", "First,", 0},
				"claude stream":    {"refusal", "The provider's content filter stopped the answer.", "First,", 0},
				"responses":        {"content_filter", "", "First,", 0},
				"responses stream": {"content_filter", "", "First,", 0},
			},
		},
		{
			// OpenRouter reports a Claude refusal like this.
			name: "chat-only provider with an explanation",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","content":null,"refusal":"It could enable cyber harm."},"finish_reason":"content_filter"}]}`,
				`{"id":"c1","choices":[{"delta":{"refusal":"It could enable "}}]}`,
				`{"id":"c1","choices":[{"delta":{"refusal":"cyber harm."},"finish_reason":"content_filter"}]}`),
			want: map[string]answerEnd{
				"claude":           {"refusal", "It could enable cyber harm.", "", 0},
				"claude stream":    {"refusal", "It could enable cyber harm.", "", 0},
				"responses":        {"content_filter", "It could enable cyber harm.", "", 0},
				"responses stream": {"invalid_prompt", "It could enable cyber harm.", "", 0},
			},
		},
		{
			name: "chat-only provider with an explanation after a complete tool call",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}],"refusal":"It could enable cyber harm."},"finish_reason":"content_filter"}]}`,
				`{"id":"c1","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}]}}]}`,
				`{"id":"c1","choices":[{"delta":{"refusal":"It could enable cyber harm."},"finish_reason":"content_filter"}]}`),
			want: map[string]answerEnd{
				"claude":           {"refusal", "It could enable cyber harm.", "", 1}, // Claude clients know not to run it.
				"claude stream":    {"refusal", "It could enable cyber harm.", "", 1},
				"responses":        {"content_filter", "It could enable cyber harm.", "", 0},
				"responses stream": {"invalid_prompt", "It could enable cyber harm.", "", 0},
			},
		},
		{
			name: "chat-only provider, declining in the model's own words",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","content":null,"refusal":"I can't help with that."},"finish_reason":"stop"}]}`,
				`{"id":"c1","choices":[{"delta":{"refusal":"I can't "}}]}`,
				`{"id":"c1","choices":[{"delta":{"refusal":"help with that."},"finish_reason":"stop"}]}`),
			want: map[string]answerEnd{
				"claude":           {"end_turn", "", "I can't help with that.", 0},
				"claude stream":    {"end_turn", "", "I can't help with that.", 0},
				"responses":        {"completed", "I can't help with that.", "", 0},
				"responses stream": {"completed", "I can't help with that.", "", 0},
			},
		},
		{
			name: "Zhipu's filter",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","content":"First,"},"finish_reason":"sensitive"}]}`,
				`{"id":"c1","choices":[{"delta":{"content":"First,"},"finish_reason":"sensitive"}]}`),
			want: map[string]answerEnd{
				"claude":           {"refusal", "The provider's content filter stopped the answer.", "First,", 0},
				"claude stream":    {"refusal", "The provider's content filter stopped the answer.", "First,", 0},
				"responses":        {"content_filter", "", "First,", 0},
				"responses stream": {"content_filter", "", "First,", 0},
			},
		},
		{
			name: "Zhipu's full context window",
			got: chatOnlyAnswer(t, `{"id":"c1","choices":[{"message":{"role":"assistant","content":"First,"},"finish_reason":"model_context_window_exceeded"}]}`,
				`{"id":"c1","choices":[{"delta":{"content":"First,"},"finish_reason":"model_context_window_exceeded"}]}`),
			want: map[string]answerEnd{
				"claude":           {"max_tokens", "", "First,", 0},
				"claude stream":    {"max_tokens", "", "First,", 0},
				"responses":        {"max_output_tokens", "", "First,", 0},
				"responses stream": {"max_output_tokens", "", "First,", 0},
			},
		},
	}

	for _, tt := range tests {
		for route, want := range tt.want {
			t.Run(tt.name+"/"+route, func(t *testing.T) {
				require.Equal(t, want, tt.got[route])
			})
		}
	}
}

// Codex reads the name of the last event: response.completed is a whole answer.
func TestLastEventSaysThatAnAnswerWasCutOff(t *testing.T) {
	const call = `"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}]`
	for _, tt := range []struct{ delta, finishReason, want string }{
		{`"content":"Half an ans"`, "length", "response.incomplete"},
		{`"content":"Half an ans"`, "content_filter", "response.incomplete"},
		{`"content":"An answer."`, "stop", "response.completed"},
		{call, "length", "response.completed"}, // The client goes on with the result.
	} {
		state := NewChatCompletionsToResponsesStreamState("m")
		chunk := parseAll[ChatCompletionsChunk](t, []string{`{"choices":[{"delta":{` + tt.delta + `},"finish_reason":"` + tt.finishReason + `"}]}`})[0]
		ChatCompletionsChunkToResponsesEvents(&chunk, state)
		events := FinalizeChatCompletionsResponsesStream(state)
		require.Equal(t, tt.want, events[len(events)-1].Type, tt.delta+" "+tt.finishReason)
	}
}

// ChatGPT's own backend leaves the output of the last event empty.
func TestDeclinedAnswerIsCollectedFromTheStream(t *testing.T) {
	collected := NewBufferedResponseAccumulator()
	for _, event := range parseAll[ResponsesStreamEvent](t, []string{
		`{"type":"response.refusal.delta","delta":"I can't "}`,
		`{"type":"response.refusal.delta","delta":"help with that."}`,
	}) {
		collected.ProcessEvent(&event)
	}
	response := &ResponsesResponse{Status: "completed"}
	collected.SupplementResponseOutput(response)
	require.Equal(t, answerEnd{"end_turn", "", "I can't help with that.", 0}, endOfClaude(ResponsesToAnthropic(response, "m")))
}
