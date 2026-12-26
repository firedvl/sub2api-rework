package service

import (
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// bufferedAnthropicResponse assembles content for the non-streaming bridges.
// Block starts can reallocate Content, so keep builders independent of its
// backing array. Never copy a strings.Builder after the first write.
type bufferedAnthropicResponse struct {
	message        *apicompat.AnthropicResponse
	usage          ClaudeUsage
	keepSignatures bool
	first          anthropicBlockBuffer
	others         map[int]*anthropicBlockBuffer
}

type anthropicBlockBuffer struct {
	text, thinking, signature strings.Builder
	inputScanned              int
	inputPrefix               byte
}

func (b *bufferedAnthropicResponse) observe(event *apicompat.AnthropicStreamEvent) {
	switch event.Type {
	case "message_start":
		if event.Message != nil {
			b.message = event.Message
			b.first = anthropicBlockBuffer{}
			b.others = nil
			mergeAnthropicUsage(&b.usage, event.Message.Usage)
		}
	case "message_delta":
		if event.Usage != nil {
			mergeAnthropicUsage(&b.usage, *event.Usage)
		}
		if event.Delta != nil && event.Delta.StopReason != "" && b.message != nil {
			b.message.StopReason = apicompat.AnthropicStopReasonPtr(event.Delta.StopReason)
			b.message.StopDetails = event.Delta.StopDetails
		}
	case "content_block_start":
		if event.ContentBlock != nil && b.message != nil {
			b.message.Content = append(b.message.Content, *event.ContentBlock)
		}
	case "content_block_delta":
		if b.message == nil || event.Delta == nil || event.Index == nil {
			return
		}
		idx := *event.Index
		if idx < 0 || idx >= len(b.message.Content) {
			return
		}
		block := &b.message.Content[idx]
		buf := &b.first
		if idx > 0 {
			if b.others == nil {
				b.others = make(map[int]*anthropicBlockBuffer)
			}
			buf = b.others[idx]
			if buf == nil {
				buf = &anthropicBlockBuffer{}
				b.others[idx] = buf
			}
		}
		delta := event.Delta
		switch delta.Type {
		case "text_delta":
			appendAnthropicText(&buf.text, &block.Text, delta.Text)
		case "thinking_delta":
			appendAnthropicText(&buf.thinking, &block.Thinking, delta.Thinking)
		case "signature_delta":
			if b.keepSignatures {
				appendAnthropicText(&buf.signature, &block.Signature, delta.Signature)
			}
		case "input_json_delta":
			block.Input = buf.appendRawJSON(block.Input, delta.PartialJSON)
		}
	}
}

// A tool's initial {} stands in for its actual input. It can also arrive
// split across deltas. Scan each byte at most once while it could still be
// an empty object, then just append, even if the JSON is incomplete.
func (b *anthropicBlockBuffer) appendRawJSON(input json.RawMessage, fragment string) json.RawMessage {
	const ordinary = 'x'
	if b.inputPrefix != ordinary {
		for _, c := range input[b.inputScanned:] {
			switch {
			case c == ' ' || c == '\n' || c == '\r' || c == '\t':
				continue
			case c == '{' && b.inputPrefix == 0, c == '}' && b.inputPrefix == '{':
				b.inputPrefix = c
			default:
				b.inputPrefix = ordinary
				return append(input, fragment...)
			}
		}
		if b.inputPrefix == '}' {
			input = input[:0]
			b.inputPrefix = 0
		}
		b.inputScanned = len(input)
	}
	return append(input, fragment...)
}

func appendAnthropicText(builder *strings.Builder, dst *string, fragment string) {
	if fragment == "" {
		return
	}
	if *dst == "" {
		*dst = fragment
		return
	}
	if builder.Len() == 0 {
		builder.Grow(len(*dst) + len(fragment))
		_, _ = builder.WriteString(*dst)
	}
	_, _ = builder.WriteString(fragment)
	*dst = builder.String()
}
