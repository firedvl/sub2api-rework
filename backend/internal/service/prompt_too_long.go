package service

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// promptTooLongPattern finds the words for a full context that isOpenAIContextWindowError
// does not know from OpenAI itself. The text must be in lower case.
var promptTooLongPattern = regexp.MustCompile(strings.Join([]string{
	`prompt is too long|prompt_too_long`,                          // Claude
	`input is too long for requested model`,                       // Bedrock
	`maximum prompt length is \d`,                                 // xAI
	`input length \(\d+ tokens\) exceeds`,                         // xAI
	`exceeded model token limit`,                                  // Kimi
	`prompt (?:too long|exceeds max length)`,                      // Zhipu
	`token count.*exceeds the (?:limit|maximum number of tokens)`, // Gemini, Copilot
	`range of input length should be`,                             // Qwen
	`exceeds the maximum allowed input length`,                    // Poolside
	`(?:longer|greater) than the (?:model's )?context length`,     // Together, LM Studio
	`when context the overflows`,                                  // LM Studio
	`exceeds the available context size`,                          // llama.cpp
	`reduce the length of the messages or completion`,             // Groq, Cerebras
}, "|"))

var (
	promptTokenLimitPattern = regexp.MustCompile(`(?i)\b(?:limit|maximum|allowed|available|context length)\b[^\d.;]{0,40}\b(\d[\d,]{3,})\b|\b(\d[\d,]{3,}) maximum context length`)
	tokenCountPattern       = regexp.MustCompile(`\b\d[\d,]{3,}\b`)
)

// googleTooManyBytes is how Google refuses a request for its size, with status 400.
const googleTooManyBytes = "request payload size exceeds the limit"

// ClaudeSizeError turns the error reply of a provider that has no room for the request
// into the one Claude gives, and returns the status that belongs to it. Claude Code then
// shortens the chat or leaves out images by itself and goes on. It knows no other words:
// a chat too long for a GPT, Gemini or Kimi model would be stuck for good. The status
// is 0 for all other errors.
func ClaudeSizeError(reply []byte) ([]byte, int) {
	said := extractUpstreamErrorMessage(reply)
	status, kind := http.StatusBadRequest, "invalid_request_error"
	message, tooLong := claudePromptTooLongMessage(said)
	if strings.Contains(strings.ToLower(said), googleTooManyBytes) {
		status, kind, message, tooLong = http.StatusRequestEntityTooLarge, "request_too_large", said, true
	}
	if !tooLong || !gjson.ValidBytes(reply) {
		return nil, 0
	}
	// Other fields stay, such as the request ID.
	for _, field := range [][2]string{{"type", "error"}, {"error.type", kind}, {"error.message", message}} {
		next, err := sjson.SetBytes(reply, field[0], field[1])
		if err != nil {
			return nil, 0
		}
		reply = next
	}
	return reply, status
}

// ResponsesContextError gives the error of a full context the code that OpenAI has for it,
// in an error reply or in a response.failed event. Codex shortens a chat by itself only
// after this code.
func ResponsesContextError(payload []byte) ([]byte, bool) {
	path := "error"
	if gjson.GetBytes(payload, "response.error").Exists() {
		path = "response.error"
	}
	message := gjson.GetBytes(payload, path+".message").String()
	if !isOpenAIContextWindowError(message, nil) && !strings.Contains(strings.ToLower(message), googleTooManyBytes) {
		return nil, false
	}
	return withContextLengthCode(payload, path)
}

// CodexSizeError does the same for a reply to Codex with this status. A request of too
// many bytes counts as well: Codex has no other way to make it smaller.
func CodexSizeError(reply []byte, status int) ([]byte, bool) {
	if status == http.StatusRequestEntityTooLarge && gjson.GetBytes(reply, "error").IsObject() {
		return withContextLengthCode(reply, "error")
	}
	return ResponsesContextError(reply)
}

func withContextLengthCode(payload []byte, path string) ([]byte, bool) {
	payload, err := sjson.SetBytes(payload, path+".code", "context_length_exceeded")
	return payload, err == nil
}

func claudePromptTooLongMessage(message string) (string, bool) {
	if !isOpenAIContextWindowError(message, nil) {
		return "", false
	}
	const words = "prompt is too long"
	lower := strings.ToLower(message)
	for _, known := range []string{words, "input is too long for requested model", "capability_rejected: prompt_too_long"} {
		if strings.Contains(lower, known) {
			return message, true
		}
	}
	// Claude Code works out from the two numbers how much it has to drop.
	if m := promptTokenLimitPattern.FindStringSubmatch(message); m != nil {
		limit, sent := tokenCount(m[1]+m[2]), 0
		for _, number := range tokenCountPattern.FindAllString(message, -1) {
			sent = max(sent, tokenCount(number))
		}
		if sent > limit {
			return fmt.Sprintf("%s: %d tokens > %d maximum", words, sent, limit), true
		}
	}
	return words + ": " + message, true
}

// tokenCount reads a number of tokens. Longer numbers are IDs or times.
func tokenCount(text string) int {
	n, err := strconv.Atoi(strings.ReplaceAll(text, ",", ""))
	if err != nil || n > 99_999_999 {
		return 0
	}
	return n
}
