package apicompat

import "encoding/json"

// MarkForCaching marks what Claude should keep in its prompt cache: the tools, the
// system prompt, and the conversation up to the last message. OpenAI caches prompts by
// itself, so its formats cannot say this, while Claude caches only what is marked.
// Claude allows four marks. They are free; only the tokens written and read cost money.
//
// A single question without tools stays unmarked: hardly anything reads it again, and
// writing costs a quarter more than plain input.
//
// https://platform.claude.com/docs/en/build-with-claude/prompt-caching
func (r *AnthropicRequest) MarkForCaching() {
	if n := len(r.Tools); n > 0 {
		r.Tools[n-1].CacheControl = &AnthropicCacheControl{Type: "ephemeral"}
	}
	r.System = markLastBlock(r.System)

	last := len(r.Messages) - 1
	if last < 0 || (last == 0 && len(r.Tools) == 0) {
		return
	}
	r.Messages[last].Content = markLastBlock(r.Messages[last].Content)
	// The previous request ended with the user message before that. Claude only looks
	// about 20 blocks back for an earlier entry, so mark the place it was written.
	for i := last - 1; i >= 0; i-- {
		if r.Messages[i].Role == "user" {
			r.Messages[i].Content = markLastBlock(r.Messages[i].Content)
			return
		}
	}
}

// markLastBlock marks the last block of a text or a list of blocks. Claude refuses a
// mark on thinking, so it goes on the block before.
func markLastBlock(content json.RawMessage) json.RawMessage {
	blocks := parseContentBlocks(content)
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Type == "thinking" || blocks[i].Type == "redacted_thinking" {
			continue
		}
		blocks[i].CacheControl = &AnthropicCacheControl{Type: "ephemeral"}
		if marked, err := json.Marshal(blocks); err == nil {
			return marked
		}
		break
	}
	return content
}
