package apicompat

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
)

// ---------------------------------------------------------------------------
// Non-streaming: AnthropicResponse → ResponsesResponse
// ---------------------------------------------------------------------------

const anthropicThinkingEnvelopePrefix = "anthropic-thinking-v1:"

func encodeAnthropicThinking(block AnthropicContentBlock) string {
	// Only fields belonging to the signed thinking block are retained.
	payload, _ := json.Marshal(struct {
		Type      string `json:"type"`
		Thinking  string `json:"thinking"`
		Signature string `json:"signature,omitempty"`
		Data      string `json:"data,omitempty"`
	}{block.Type, block.Thinking, block.Signature, block.Data})
	return anthropicThinkingEnvelopePrefix + base64.RawStdEncoding.EncodeToString(payload)
}

// AnthropicToResponsesResponse converts an Anthropic Messages response into a
// Responses API response. This is the reverse of ResponsesToAnthropic and
// enables Anthropic upstream responses to be returned in OpenAI Responses format.
func AnthropicToResponsesResponse(resp *AnthropicResponse) *ResponsesResponse {
	id := resp.ID
	if id == "" {
		id = generateResponsesID()
	}

	// Anthropic responses carry no creation timestamp, so stamp now — the same
	// synthesize-what-the-client-requires rule the generated id above follows.
	out := &ResponsesResponse{
		ID:        id,
		Object:    "response",
		CreatedAt: time.Now().Unix(),
		Model:     resp.Model,
	}

	var outputs []ResponsesOutput
	var msgParts []ResponsesContentPart
	refused := AnthropicStopReasonString(resp.StopReason) == "refusal"

	for _, block := range resp.Content {
		switch block.Type {
		case "thinking", "redacted_thinking":
			if claude.RequiresSignedThinkingHistory(resp.Model) && (block.Signature != "" || block.Data != "") {
				item := ResponsesOutput{Type: "reasoning", ID: generateItemID(), EncryptedContent: encodeAnthropicThinking(block)}
				if block.Thinking != "" {
					item.Summary = []ResponsesSummary{{Type: "summary_text", Text: block.Thinking}}
				}
				outputs = append(outputs, item)
				continue
			}
			if block.Thinking != "" {
				outputs = append(outputs, ResponsesOutput{
					Type: "reasoning",
					ID:   generateItemID(),
					Summary: []ResponsesSummary{{
						Type: "summary_text",
						Text: block.Thinking,
					}},
				})
			}
		case "text":
			if claude.RequiresSignedThinkingHistory(resp.Model) && block.Text != "" {
				outputs = append(outputs, ResponsesOutput{Type: "message", ID: generateItemID(), Role: "assistant", Status: "completed", Content: []ResponsesContentPart{{Type: "output_text", Text: block.Text}}})
				continue
			}
			if block.Text != "" {
				msgParts = append(msgParts, ResponsesContentPart{
					Type: "output_text",
					Text: block.Text,
				})
			}
		case "tool_use":
			if refused {
				continue // Anthropic: a tool call from a refused response must not run.
			}
			args := "{}"
			if len(block.Input) > 0 {
				args = string(block.Input)
			}
			outputs = append(outputs, ResponsesOutput{
				Type:      "function_call",
				ID:        generateItemID(),
				CallID:    toResponsesCallID(block.ID),
				Name:      block.Name,
				Arguments: args,
				Status:    "completed",
			})
		}
	}

	if refused {
		msgParts = append(msgParts, resp.StopDetails.refusalPart())
	}

	// Assemble message output item from text parts
	if len(msgParts) > 0 {
		outputs = append(outputs, ResponsesOutput{
			Type:    "message",
			ID:      generateItemID(),
			Role:    "assistant",
			Content: msgParts,
			Status:  "completed",
		})
	}

	if len(outputs) == 0 {
		outputs = append(outputs, ResponsesOutput{
			Type:    "message",
			ID:      generateItemID(),
			Role:    "assistant",
			Content: []ResponsesContentPart{{Type: "output_text", Text: ""}},
			Status:  "completed",
		})
	}
	out.Output = outputs

	// Map stop_reason → status
	out.Status, out.IncompleteDetails = anthropicResponsesTerminalState(AnthropicStopReasonString(resp.StopReason))

	// Usage
	// Anthropic's input_tokens excludes cache_read/cache_creation, while OpenAI
	// Responses' input_tokens is the total including cached tokens. Add them back
	// when converting so downstream consumers see OpenAI semantics.
	totalInputTokens := resp.Usage.InputTokens +
		resp.Usage.CacheReadInputTokens +
		resp.Usage.CacheCreationInputTokens
	out.Usage = &ResponsesUsage{
		InputTokens:              totalInputTokens,
		OutputTokens:             resp.Usage.OutputTokens,
		TotalTokens:              totalInputTokens + resp.Usage.OutputTokens,
		CacheCreationInputTokens: resp.Usage.CacheCreationInputTokens,
	}
	if resp.Usage.CacheReadInputTokens > 0 {
		out.Usage.InputTokensDetails = &ResponsesInputTokensDetails{
			CachedTokens: resp.Usage.CacheReadInputTokens,
		}
	}

	return out
}

// refusalPart carries the reason why the model declined the request.
func (d *AnthropicStopDetails) refusalPart() ResponsesContentPart {
	text := "The model declined this request."
	if d != nil && d.Explanation != nil && *d.Explanation != "" {
		text = *d.Explanation
	}
	return ResponsesContentPart{Type: "refusal", Refusal: text}
}

// ---------------------------------------------------------------------------
// Streaming: AnthropicStreamEvent → []ResponsesStreamEvent (stateful converter)
// ---------------------------------------------------------------------------

// AnthropicEventToResponsesState tracks state for converting a sequence of
// Anthropic SSE events into Responses SSE events.
type AnthropicEventToResponsesState struct {
	ResponseID     string
	Model          string
	Created        int64
	SequenceNumber int

	// CreatedSent tracks whether response.created has been emitted.
	CreatedSent bool
	// CompletedSent tracks whether the terminal event has been emitted.
	CompletedSent bool

	// Current output tracking
	OutputIndex     int
	CurrentItemID   string
	CurrentItemType string // "message" | "function_call" | "reasoning"

	// For message output: accumulate text parts
	ContentIndex int
	// TextAccum accumulates the current text part so that output_text.done and
	// content_part.done can carry the full text (deltas carry increments only).
	TextAccum string

	// For function_call: track per-output info
	CurrentCallID string
	CurrentName   string

	// Content of the currently open item, folded into Outputs when it closes.
	CurrentContent             []ResponsesContentPart // message
	CurrentArgs                string                 // function_call
	CurrentSummary             string                 // reasoning
	CurrentThinking            AnthropicContentBlock
	PreserveThinkingSignatures bool

	// PendingToolInput holds tool arguments that arrived complete on
	// content_block_start instead of as input_json_delta. It is consumed when
	// closing the item, and only when no delta ever arrived, so a canonical
	// Anthropic stream keeps its exact event sequence.
	PendingToolInput string

	// Outputs accumulates every closed output item so that response.completed
	// can carry the full output list. The OpenAI SDK's get_final_response()
	// parses the terminal event's response directly; without this, clients see
	// an empty output_text.
	Outputs []ResponsesOutput

	// Usage from message_start / message_delta. InputTokens here follows
	// Anthropic semantics (excludes cached tokens); they are added back when
	// emitting the OpenAI Responses usage.
	InputTokens              int
	OutputTokens             int
	CacheReadInputTokens     int
	CacheCreationInputTokens int

	StopReason  string
	StopDetails *AnthropicStopDetails

	// Error is set when the stream broke off before the answer was finished.
	Error *ResponsesError
}

// NewAnthropicEventToResponsesState returns an initialised stream state.
func NewAnthropicEventToResponsesState() *AnthropicEventToResponsesState {
	return &AnthropicEventToResponsesState{
		Created: time.Now().Unix(),
	}
}

// AnthropicEventToResponsesEvents converts a single Anthropic SSE event into
// zero or more Responses SSE events, updating state as it goes.
func AnthropicEventToResponsesEvents(
	evt *AnthropicStreamEvent,
	state *AnthropicEventToResponsesState,
) []ResponsesStreamEvent {
	switch evt.Type {
	case "message_start":
		return anthToResHandleMessageStart(evt, state)
	case "content_block_start":
		return anthToResHandleContentBlockStart(evt, state)
	case "content_block_delta":
		return anthToResHandleContentBlockDelta(evt, state)
	case "content_block_stop":
		return anthToResHandleContentBlockStop(evt, state)
	case "message_delta":
		return anthToResHandleMessageDelta(evt, state)
	case "message_stop":
		return anthToResHandleMessageStop(state)
	case "error":
		if state.StopReason != "" {
			return nil // The answer was already finished.
		}
		return failResponsesStream(state, anthropicStreamFailure(evt.Error))
	default:
		return nil
	}
}

// FinalizeAnthropicResponsesStream emits synthetic termination events if the
// stream ended without a proper message_stop. Only a stop reason proves that the
// answer was finished; without one the response is reported as failed.
func FinalizeAnthropicResponsesStream(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CompletedSent {
		return nil
	}
	if !state.CreatedSent || state.StopReason == "" {
		return failResponsesStream(state, anthropicStreamFailure(nil))
	}
	return finishResponsesStream(state)
}

// ResponsesEventToSSE formats a ResponsesStreamEvent as an SSE data line.
func ResponsesEventToSSE(evt ResponsesStreamEvent) (string, error) {
	data, err := json.Marshal(evt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("event: %s\ndata: %s\n\n", evt.Type, data), nil
}

// --- internal handlers ---

func anthToResHandleMessageStart(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.Message != nil {
		state.ResponseID = evt.Message.ID
		state.PreserveThinkingSignatures = state.PreserveThinkingSignatures || claude.RequiresSignedThinkingHistory(evt.Message.Model)
		if state.Model == "" {
			state.Model = evt.Message.Model
		}
		if evt.Message.Usage.InputTokens > 0 {
			state.InputTokens = evt.Message.Usage.InputTokens
		}
		if evt.Message.Usage.CacheReadInputTokens > 0 {
			state.CacheReadInputTokens = evt.Message.Usage.CacheReadInputTokens
		}
		if evt.Message.Usage.CacheCreationInputTokens > 0 {
			state.CacheCreationInputTokens = evt.Message.Usage.CacheCreationInputTokens
		}
	}

	if state.CreatedSent {
		return nil
	}
	state.CreatedSent = true

	// Emit response.created
	return []ResponsesStreamEvent{makeResponsesCreatedEvent(state)}
}

func anthToResHandleContentBlockStart(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.ContentBlock == nil {
		return nil
	}

	var events []ResponsesStreamEvent

	switch evt.ContentBlock.Type {
	case "thinking", "redacted_thinking":
		// 开新 item 前必须先关掉在开的那个，与下面的 tool_use 分支一致。
		// 一个 message item 在它的 text 块 content_block_stop 时是刻意保持打开的
		// （同一 item 里可能还有后续 text 块），所以 thinking 块到来时它仍然开着：
		// 不关就直接被 CurrentItemType/CurrentItemID 覆盖，累积在 CurrentContent
		// 里的助手文本既不会进 state.Outputs，也拿不到 output_item.done，
		// response.completed 于是只带 reasoning——客户端看到的是「成功但无输出」。
		// 交错思考（interleaved-thinking，本仓库在 anthropic-beta 透传里明确支持）
		// 会稳定产生 text → thinking 这个顺序。
		events = append(events, closeCurrentResponsesItem(state)...)

		state.CurrentItemID = generateItemID()
		state.CurrentItemType = "reasoning"
		state.CurrentThinking = *evt.ContentBlock
		state.CurrentSummary = evt.ContentBlock.Thinking
		state.ContentIndex = 0

		events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Item: &ResponsesOutput{
				Type: "reasoning",
				ID:   state.CurrentItemID,
			},
		}))

	case "text":
		// If we don't have an open message item, open one
		if state.CurrentItemType != "message" {
			// 走到这里时 CurrentItemType 只可能是 ""（前一个 reasoning/function_call
			// 已在自己的 content_block_stop 里关闭）；保留这次关闭是为了让三个分支
			// 的「开新 item 前先关旧的」保持同一条不变式，而不是留一个仅 text 例外。
			events = append(events, closeCurrentResponsesItem(state)...)

			state.CurrentItemID = generateItemID()
			state.CurrentItemType = "message"
			state.ContentIndex = 0

			events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
				OutputIndex: state.OutputIndex,
				Item: &ResponsesOutput{
					Type:   "message",
					ID:     state.CurrentItemID,
					Role:   "assistant",
					Status: "in_progress",
				},
			}))
		}

		// response.content_part.added must precede the output_text.delta events
		// for that part. The message item is added with content: [], and the
		// OpenAI SDK's accumulating stream helper (client.responses.stream) only
		// appends a content part when it sees content_part.added. Without it the
		// following output_text.delta indexes output.content[content_index] and
		// raises IndexError. Raw event iteration
		// (responses.create(stream=True)) does not accumulate, which is why this
		// went unnoticed.
		events = append(events, makeResponsesEvent(state, "response.content_part.added", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			ContentIndex: state.ContentIndex,
			ItemID:       state.CurrentItemID,
			Part:         &ResponsesContentPart{Type: "output_text", Text: ""},
		}))
		state.TextAccum = ""

	case "tool_use":
		// Close previous item if any
		events = append(events, closeCurrentResponsesItem(state)...)

		state.CurrentItemID = generateItemID()
		state.CurrentItemType = "function_call"
		state.CurrentCallID = toResponsesCallID(evt.ContentBlock.ID)
		state.CurrentName = evt.ContentBlock.Name
		// The canonical Anthropic stream leaves input empty here and streams the
		// arguments as input_json_delta, but Anthropic-compatible relays may put
		// the complete arguments on this event and never send a delta. Keep them
		// as a seed rather than emitting now: a delta, if one follows, is
		// authoritative and must not be concatenated onto this JSON.
		state.PendingToolInput = seedToolArguments(evt.ContentBlock.Input)

		events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Item: &ResponsesOutput{
				Type:   "function_call",
				ID:     state.CurrentItemID,
				CallID: state.CurrentCallID,
				Name:   state.CurrentName,
				Status: "in_progress",
			},
		}))
	}

	return events
}

func anthToResHandleContentBlockDelta(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.Delta == nil {
		return nil
	}

	switch evt.Delta.Type {
	case "text_delta":
		if evt.Delta.Text == "" {
			return nil
		}
		state.TextAccum += evt.Delta.Text
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.output_text.delta", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			ContentIndex: state.ContentIndex,
			Delta:        evt.Delta.Text,
			ItemID:       state.CurrentItemID,
		})}

	case "thinking_delta":
		if evt.Delta.Thinking == "" {
			return nil
		}
		state.CurrentSummary += evt.Delta.Thinking
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.reasoning_summary_text.delta", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			SummaryIndex: 0,
			Delta:        evt.Delta.Thinking,
			ItemID:       state.CurrentItemID,
		})}

	case "input_json_delta":
		if evt.Delta.PartialJSON == "" {
			return nil
		}
		// A real delta supersedes whatever content_block_start carried; keeping
		// both would splice two complete JSON documents together.
		state.PendingToolInput = ""
		state.CurrentArgs += evt.Delta.PartialJSON
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Delta:       evt.Delta.PartialJSON,
			ItemID:      state.CurrentItemID,
			CallID:      state.CurrentCallID,
			Name:        state.CurrentName,
		})}

	case "signature_delta":
		// Keep signatures in the opaque bridge envelope, never in visible text.
		if state.PreserveThinkingSignatures {
			state.CurrentThinking.Signature += evt.Delta.Signature
		}
		return nil
	}

	return nil
}

func anthToResHandleContentBlockStop(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	switch state.CurrentItemType {
	case "reasoning":
		// Emit reasoning summary done + output item done
		events := []ResponsesStreamEvent{
			makeResponsesEvent(state, "response.reasoning_summary_text.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				SummaryIndex: 0,
				ItemID:       state.CurrentItemID,
			}),
		}
		events = append(events, closeCurrentResponsesItem(state)...)
		return events

	case "function_call":
		return closeCurrentResponsesItem(state)

	case "message":
		// Text block is done: emit output_text.done then content_part.done (the
		// order OpenAI uses), both carrying the part's full text. The message
		// item itself stays open since more blocks may follow.
		text := state.TextAccum
		state.TextAccum = ""
		contentIndex := state.ContentIndex
		state.CurrentContent = append(state.CurrentContent, ResponsesContentPart{Type: "output_text", Text: text})
		// 关掉一个 part 就推进 content_index：上面那句注释说的「item 保持打开，
		// 因为后面可能还有块」正是这里的触发条件。不推进的话，同一 item 里第二个
		// text 块会再发一次 content_part.added(content_index=0)，与第一个 part 撞在
		// 同一下标上——SDK 的累积式 stream helper 按 content[content_index] 写入，
		// 后一个 part 直接覆盖前一个，可见文本丢失。
		// 只在这里推进：新 item 的 content_index 由 closeCurrentResponsesItem 归 0。
		state.ContentIndex++
		return []ResponsesStreamEvent{
			makeResponsesEvent(state, "response.output_text.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				ContentIndex: contentIndex,
				ItemID:       state.CurrentItemID,
				Text:         text,
			}),
			makeResponsesEvent(state, "response.content_part.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				ContentIndex: contentIndex,
				ItemID:       state.CurrentItemID,
				Part:         &ResponsesContentPart{Type: "output_text", Text: text},
			}),
		}
	}

	return nil
}

func anthToResHandleMessageDelta(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.Usage != nil {
		state.OutputTokens = evt.Usage.OutputTokens
		if evt.Usage.InputTokens > 0 {
			state.InputTokens = evt.Usage.InputTokens
		}
		if evt.Usage.CacheReadInputTokens > 0 {
			state.CacheReadInputTokens = evt.Usage.CacheReadInputTokens
		}
		if evt.Usage.CacheCreationInputTokens > 0 {
			state.CacheCreationInputTokens = evt.Usage.CacheCreationInputTokens
		}
	}
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		state.StopReason = evt.Delta.StopReason
		state.StopDetails = evt.Delta.StopDetails
	}

	return nil
}

func anthToResHandleMessageStop(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CompletedSent {
		return nil
	}
	return finishResponsesStream(state)
}

// finishResponsesStream ends the stream the way the model ended its answer.
func finishResponsesStream(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.StopReason == "tool_use" && state.CurrentItemType != "function_call" &&
		!slices.ContainsFunc(state.Outputs, func(item ResponsesOutput) bool { return item.Type == "function_call" }) {
		return failResponsesStream(state, lostToolCall())
	}
	state.CompletedSent = true
	if state.StopReason == "refusal" {
		return []ResponsesStreamEvent{makeResponsesRefusedEvent(state)}
	}
	events := closeCurrentResponsesItem(state)
	status, incompleteDetails := anthropicResponsesTerminalState(state.StopReason)
	return append(events, makeResponsesCompletedEvent(state, status, incompleteDetails))
}

// makeResponsesRefusedEvent ends a declined answer with response.failed. On
// response.incomplete, Codex sends the whole conversation up to five more times, and
// Anthropic says that the same request is usually declined again.
func makeResponsesRefusedEvent(state *AnthropicEventToResponsesState) ResponsesStreamEvent {
	outputs := make([]ResponsesOutput, 0, len(state.Outputs)+1)
	for _, item := range state.Outputs {
		if item.Type != "function_call" { // Anthropic: it must not run.
			outputs = append(outputs, item)
		}
	}
	refusal := state.StopDetails.refusalPart()
	state.Outputs = append(outputs, ResponsesOutput{
		Type:    "message",
		ID:      generateItemID(),
		Role:    "assistant",
		Content: []ResponsesContentPart{refusal},
		Status:  "completed",
	})
	event := makeResponsesCompletedEvent(state, "failed", &ResponsesIncompleteDetails{Reason: "content_filter"})
	event.Response.Error = declinedError(refusal.Refusal)
	return event
}

// declinedError tells a client that it is no use to send the same request again.
func declinedError(explanation string) *ResponsesError {
	return &ResponsesError{
		Code:    "invalid_prompt",
		Message: explanation + " Edit your last message, start a new chat or use another model.",
	}
}

// --- helper functions ---

// anthropicStreamFailure describes a broken stream with the error codes that
// Responses clients know. A nil cause means the stream just stopped.
func anthropicStreamFailure(cause *AnthropicStreamError) *ResponsesError {
	failure := &ResponsesError{Code: "server_error", Message: "Upstream response stream ended before completion"}
	if cause == nil {
		return failure
	}
	switch cause.Type {
	case "rate_limit_error":
		failure.Code = "rate_limit_exceeded"
	case "invalid_request_error":
		failure.Code = "invalid_prompt" // Codex would repeat any other failed request.
	}
	if cause.Message != "" {
		failure.Message = cause.Message
	}
	return failure
}

// lostToolCall is the failure of an answer that announces a tool call and ends without
// one. A coding agent would take the text before it for the end of its work.
func lostToolCall() *ResponsesError {
	return &ResponsesError{Code: "server_error", Message: "The model announced a tool call but sent none"}
}

// AnthropicStreamOutcome tells callers that collect a whole Anthropic stream
// whether the answer was finished. It follows the same rules as the converter
// for streaming clients.
type AnthropicStreamOutcome struct {
	finished bool
	toolCall bool
	lostCall bool
	failure  *ResponsesError
}

// Observe has to see every event of the stream.
func (o *AnthropicStreamOutcome) Observe(evt *AnthropicStreamEvent) {
	switch evt.Type {
	case "content_block_start":
		o.toolCall = o.toolCall || (evt.ContentBlock != nil && evt.ContentBlock.Type == "tool_use")
	case "message_stop":
		o.finished = true
	case "message_delta":
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			o.finished = true
			o.lostCall = evt.Delta.StopReason == "tool_use" && !o.toolCall
		}
	case "error":
		if o.failure == nil {
			o.failure = anthropicStreamFailure(evt.Error)
		}
	}
}

// Failure returns why the answer cannot be used, or nil when it was finished.
func (o *AnthropicStreamOutcome) Failure() *ResponsesError {
	if o.lostCall {
		return lostToolCall()
	}
	if o.finished {
		return nil
	}
	if o.failure == nil {
		return anthropicStreamFailure(nil)
	}
	return o.failure
}

// failResponsesStream ends the stream with response.failed. The open item stays
// open, because clients act on finished items: a tool call that was cut off must
// not run. A tool call whose arguments are complete is still delivered.
func failResponsesStream(state *AnthropicEventToResponsesState, failure *ResponsesError) []ResponsesStreamEvent {
	if state.CompletedSent {
		return nil
	}
	state.CompletedSent = true
	state.Error = failure
	if state.ResponseID == "" {
		state.ResponseID = generateResponsesID()
	}

	var events []ResponsesStreamEvent
	if state.CurrentItemType == "function_call" && json.Valid([]byte(state.CurrentArgs+state.PendingToolInput)) {
		events = closeCurrentResponsesItem(state)
	}
	failed := makeResponsesCompletedEvent(state, "failed", nil)
	failed.Response.Error = failure
	return append(events, failed)
}

func anthropicResponsesTerminalState(stopReason string) (string, *ResponsesIncompleteDetails) {
	switch stopReason {
	case "max_tokens", "model_context_window_exceeded":
		return "incomplete", &ResponsesIncompleteDetails{Reason: "max_output_tokens"}
	case "refusal":
		return "incomplete", &ResponsesIncompleteDetails{Reason: "content_filter"}
	}
	return "completed", nil
}

// seedToolArguments normalizes a tool_use content block's inline input into a
// seed for the streaming converter. Empty, absent and no-argument payloads
// return "" so the existing "{}" fallback still applies and no empty delta is
// synthesized.
func seedToolArguments(input json.RawMessage) string {
	trimmed := strings.TrimSpace(string(input))
	switch trimmed {
	case "", "{}", "null":
		return ""
	}
	return trimmed
}

func closeCurrentResponsesItem(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CurrentItemType == "" {
		return nil
	}
	var events []ResponsesStreamEvent
	if state.CurrentItemType == "function_call" {
		// All accepted close paths must replay inline input before the done event.
		if state.CurrentArgs == "" && state.PendingToolInput != "" {
			state.CurrentArgs = state.PendingToolInput
			events = append(events, makeResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
				OutputIndex: state.OutputIndex,
				Delta:       state.PendingToolInput,
				ItemID:      state.CurrentItemID,
				CallID:      state.CurrentCallID,
				Name:        state.CurrentName,
			}))
		}
		events = append(events, makeResponsesEvent(state, "response.function_call_arguments.done", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			ItemID:      state.CurrentItemID,
			CallID:      state.CurrentCallID,
			Name:        state.CurrentName,
			Arguments:   state.CurrentArgs,
		}))
	}

	// Assemble the full item: both output_item.done and response.completed must
	// carry its content. Emitting only {type,id,status} makes SDK-side
	// accumulation produce an empty output.
	item := ResponsesOutput{
		Type:   state.CurrentItemType,
		ID:     state.CurrentItemID,
		Status: "completed",
	}
	switch state.CurrentItemType {
	case "message":
		item.Role = "assistant"
		item.Content = state.CurrentContent
	case "function_call":
		item.CallID = state.CurrentCallID
		item.Name = state.CurrentName
		args := state.CurrentArgs
		if args == "" {
			args = "{}"
		}
		item.Arguments = args
	case "reasoning":
		if state.PreserveThinkingSignatures && (state.CurrentThinking.Signature != "" || state.CurrentThinking.Data != "") {
			state.CurrentThinking.Thinking = state.CurrentSummary
			item.EncryptedContent = encodeAnthropicThinking(state.CurrentThinking)
		}
		if state.CurrentSummary != "" {
			item.Summary = []ResponsesSummary{{Type: "summary_text", Text: state.CurrentSummary}}
		}
	}
	state.Outputs = append(state.Outputs, item)

	// Reset
	state.CurrentItemType = ""
	state.CurrentItemID = ""
	state.CurrentCallID = ""
	state.CurrentName = ""
	state.CurrentContent = nil
	state.CurrentArgs = ""
	state.PendingToolInput = ""
	state.CurrentSummary = ""
	state.CurrentThinking = AnthropicContentBlock{}
	state.TextAccum = ""
	state.OutputIndex++
	state.ContentIndex = 0

	return append(events, makeResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
		OutputIndex: state.OutputIndex - 1, // Use the index before increment
		Item:        &item,
	}))
}

func makeResponsesCreatedEvent(state *AnthropicEventToResponsesState) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++
	return ResponsesStreamEvent{
		Type:           "response.created",
		SequenceNumber: seq,
		Response: &ResponsesResponse{
			ID:        state.ResponseID,
			Object:    "response",
			CreatedAt: state.Created,
			Model:     state.Model,
			Status:    "in_progress",
			Output:    []ResponsesOutput{},
		},
	}
}

func makeResponsesCompletedEvent(
	state *AnthropicEventToResponsesState,
	status string,
	incompleteDetails *ResponsesIncompleteDetails,
) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++

	// Anthropic's input_tokens excludes cache_read/cache_creation; add them
	// back to match OpenAI Responses semantics where input_tokens is the total.
	totalInputTokens := state.InputTokens + state.CacheReadInputTokens + state.CacheCreationInputTokens
	usage := &ResponsesUsage{
		InputTokens:              totalInputTokens,
		OutputTokens:             state.OutputTokens,
		TotalTokens:              totalInputTokens + state.OutputTokens,
		CacheCreationInputTokens: state.CacheCreationInputTokens,
	}
	if state.CacheReadInputTokens > 0 {
		usage.InputTokensDetails = &ResponsesInputTokensDetails{
			CachedTokens: state.CacheReadInputTokens,
		}
	}

	eventType := "response." + status

	// Carry the output items accumulated over the stream. The SDK's
	// get_final_response() reads them straight from the terminal event, so an
	// empty list leaves clients with an empty result.
	outputs := state.Outputs
	if outputs == nil {
		outputs = []ResponsesOutput{}
	}

	return ResponsesStreamEvent{
		Type:           eventType,
		SequenceNumber: seq,
		Response: &ResponsesResponse{
			ID:                state.ResponseID,
			Object:            "response",
			CreatedAt:         state.Created,
			Model:             state.Model,
			Status:            status,
			Output:            outputs,
			Usage:             usage,
			IncompleteDetails: incompleteDetails,
		},
	}
}

func makeResponsesEvent(state *AnthropicEventToResponsesState, eventType string, template *ResponsesStreamEvent) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++

	evt := *template
	evt.Type = eventType
	evt.SequenceNumber = seq
	return evt
}

func generateResponsesID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "resp_" + hex.EncodeToString(b)
}

func generateItemID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "item_" + hex.EncodeToString(b)
}
