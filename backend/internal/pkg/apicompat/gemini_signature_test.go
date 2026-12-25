package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
)

// GPT and Grok answer 400 to reasoning that they did not encrypt.
func TestGeminiSignaturesDoNotReachResponsesAccounts(t *testing.T) {
	content, err := json.Marshal([]AnthropicContentBlock{
		{Type: "thinking", Thinking: "Hm.", Signature: gemini.WrapCallSignature(7, "sigA")},
		{Type: "text", Text: "Fish."},
	})
	require.NoError(t, err)

	sent, err := AnthropicToResponses(&AnthropicRequest{Model: "gpt-5.4", Messages: []AnthropicMessage{{Role: "assistant", Content: content}}})

	require.NoError(t, err)
	require.Contains(t, string(sent.Input), "Fish.")
	require.NotContains(t, string(sent.Input), "sigA")
}
