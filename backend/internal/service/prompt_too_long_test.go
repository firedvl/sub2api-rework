//go:build unit

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaudePromptTooLongMessage(t *testing.T) {
	for _, tt := range []struct{ provider, message, want string }{
		{"OpenAI Responses", "Your input exceeds the context window of this model. Please adjust your input and try again.",
			"prompt is too long: Your input exceeds the context window of this model. Please adjust your input and try again."},
		{"OpenAI Chat", "This model's maximum context length is 128000 tokens. However, your messages resulted in 150000 tokens. Please reduce the length of the messages.",
			"prompt is too long: 150000 tokens > 128000 maximum"},
		{"DeepSeek", "This model's maximum context length is 131072 tokens. However, you requested 148736 tokens (140544 in the messages, 8192 in the completion). Please reduce the length of the messages or completion.",
			"prompt is too long: 148736 tokens > 131072 maximum"},
		{"OpenRouter", "This endpoint's maximum context length is 200,000 tokens. However, you requested about 250,000 tokens (240,000 of text input, 10,000 in the output).",
			"prompt is too long: 250000 tokens > 200000 maximum"},
		{"LiteLLM", "Requested token count exceeds the model's maximum context length of 262144 tokens. You requested a total of 262462 tokens: 230462 tokens from the input messages and 32000 tokens for the completion.",
			"prompt is too long: 262462 tokens > 262144 maximum"},
		{"xAI", "This model's maximum prompt length is 131072 but the request contains 537812 tokens.",
			"prompt is too long: 537812 tokens > 131072 maximum"},
		{"xAI, older words", "Input length (131054 tokens) exceeds the maximum allowed length (131038 tokens).",
			"prompt is too long: 131054 tokens > 131038 maximum"},
		{"Kimi", "Invalid request: Your request exceeded model token limit: 262144 (requested: 291351)",
			"prompt is too long: 291351 tokens > 262144 maximum"},
		{"Zhipu", "Prompt exceeds max length", "prompt is too long: Prompt exceeds max length"},
		{"Zhipu, in Claude's format", "[1261][Prompt too long][20261225130118ab12]", "prompt is too long: [1261][Prompt too long][20261225130118ab12]"},
		{"MiniMax", "invalid params, context window exceeds limit (2013)", "prompt is too long: invalid params, context window exceeds limit (2013)"},
		{"Qwen", "<400> InternalError.Algo.InvalidParameter: Range of input length should be [1, 129024]",
			"prompt is too long: <400> InternalError.Algo.InvalidParameter: Range of input length should be [1, 129024]"},
		{"Gemini", "The input token count (1196265) exceeds the maximum number of tokens allowed (1048576).",
			"prompt is too long: 1196265 tokens > 1048576 maximum"},
		{"Gemini, without a count", "The input token count exceeds the maximum number of tokens allowed 1048576.",
			"prompt is too long: The input token count exceeds the maximum number of tokens allowed 1048576."},
		{"Mistral", "Prompt contains 65673 tokens and 0 draft tokens, too large for model with 32768 maximum context length",
			"prompt is too long: 65673 tokens > 32768 maximum"},
		{"Together", "The input (516368 tokens) is longer than the model's context length (262144 tokens).",
			"prompt is too long: 516368 tokens > 262144 maximum"},
		{"Poolside", "Input length 131393 exceeds the maximum allowed input length of 131040 tokens.",
			"prompt is too long: 131393 tokens > 131040 maximum"},
		{"Copilot", "prompt token count of 100000 exceeds the limit of 64000", "prompt is too long: 100000 tokens > 64000 maximum"},
		{"Cerebras", "Please reduce the length of the messages or completion. Current length is 135000 while limit is 131072",
			"prompt is too long: 135000 tokens > 131072 maximum"},
		{"llama.cpp", "request (10000 tokens) exceeds the available context size (8192 tokens), try increasing it",
			"prompt is too long: 10000 tokens > 8192 maximum"},
		{"LM Studio", "The number of tokens to keep from the initial prompt is greater than the context length.",
			"prompt is too long: The number of tokens to keep from the initial prompt is greater than the context length."},
		{"LM Studio, older words", "Trying to keep the first 15857 tokens when context the overflows. However, the model is loaded with context length of only 4096 tokens, which is not enough.",
			"prompt is too long: 15857 tokens > 4096 maximum"},
		{"Ollama", "prompt too long; exceeded max context length by 5000 tokens", "prompt is too long: prompt too long; exceeded max context length by 5000 tokens"},
		{"vLLM, no room for the answer", "'max_tokens' or 'max_completion_tokens' is too large: 8000. This model's maximum context length is 32768 tokens and your request has 30000 input tokens (8000 > 32768 - 30000).",
			"prompt is too long: 'max_tokens' or 'max_completion_tokens' is too large: 8000. This model's maximum context length is 32768 tokens and your request has 30000 input tokens (8000 > 32768 - 30000)."},
		{"a long request ID", "This model's maximum context length is 8192 tokens. (request id: 20261225130118123456789)",
			"prompt is too long: This model's maximum context length is 8192 tokens. (request id: 20261225130118123456789)"},
	} {
		t.Run(tt.provider, func(t *testing.T) {
			got, tooLong := claudePromptTooLongMessage(tt.message)
			require.True(t, tooLong)
			require.Equal(t, tt.want, got)
		})
	}
	for _, known := range []string{
		"prompt is too long: 213462 tokens > 200000 maximum",
		"Input is too long for requested model.",
		"capability_rejected: prompt_too_long",
	} {
		got, tooLong := claudePromptTooLongMessage(known)
		require.True(t, tooLong, known)
		require.Equal(t, known, got, "Claude Code knows these words already")
	}
	for _, other := range []string{
		"",
		"Upstream request failed",
		"max_tokens is too large: 200000. This model supports at most 128000 completion tokens, whereas you provided 200000.",
		"Rate limit reached for gpt-5 on tokens per min (TPM): Limit 30000, Used 28000, Requested 45000.",
		"Request too large for gpt-5 on tokens per min (TPM): Limit 30000, Requested 45000. The input or output tokens must be reduced in order to run successfully.",
		"Request too large for model `llama-3.3-70b-versatile` on tokens per minute (TPM): Limit 12000, Requested 17420, please reduce your message size and try again.",
		"ThrottlingException: Too many tokens, please wait before trying again.",
		"Request exceeds the maximum size",
		"Invalid 'tools[0].function.name': string too long. Expected a string with maximum length 64, but got a string with length 80 instead.",
		"You exceeded your current quota, please check your plan and billing details.",
	} {
		_, tooLong := claudePromptTooLongMessage(other)
		require.False(t, tooLong, other)
	}
}

func TestClaudePromptTooLongKeepsOtherFields(t *testing.T) {
	for reply, want := range map[string]string{
		`{"type":"error","error":{"type":"api_error","message":"Your request exceeded model token limit: 262144 (requested: 291351)"},"request_id":"req_1"}`: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 291351 tokens > 262144 maximum"},"request_id":"req_1"}`,
		`{"message":"Input is too long for requested model."}`: `{"type":"error","error":{"type":"invalid_request_error","message":"Input is too long for requested model."},"message":"Input is too long for requested model."}`,
	} {
		got, status := ClaudeSizeError([]byte(reply))
		require.Equal(t, http.StatusBadRequest, status)
		require.JSONEq(t, want, string(got))
	}
	_, status := ClaudeSizeError([]byte("maximum context length is 8192 tokens"))
	require.Zero(t, status, "not a JSON reply")
}
