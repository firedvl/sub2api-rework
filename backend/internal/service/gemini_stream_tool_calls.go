package service

import (
	"encoding/json"
	"slices"
	"strings"
)

// geminiStreamToolCall is one functionCall part of a streamed Gemini answer.
type geminiStreamToolCall struct {
	id       string
	name     string
	argsJSON string
	// partial marks arguments sent as text, which can arrive in pieces.
	// Arguments sent as an object are always complete.
	partial bool
}

func parseGeminiStreamToolCall(part map[string]any) (geminiStreamToolCall, bool) {
	functionCall, ok := part["functionCall"].(map[string]any)
	if !ok || functionCall == nil {
		return geminiStreamToolCall{}, false
	}
	call := geminiStreamToolCall{name: "tool", argsJSON: "{}"}
	call.id, _ = functionCall["id"].(string)
	if name, _ := functionCall["name"].(string); strings.TrimSpace(name) != "" {
		call.name = name
	}
	switch args := functionCall["args"].(type) {
	case nil:
	case string:
		call.partial = true
		if strings.TrimSpace(args) != "" {
			call.argsJSON = args
		}
	default:
		if encoded, err := json.Marshal(args); err == nil {
			call.argsJSON = string(encoded)
		}
	}
	return call, true
}

// repeatedGeminiToolCalls returns how many calls at the start of a chunk were sent
// before. Some compatible upstreams repeat the whole answer in every chunk.
func repeatedGeminiToolCalls(sent []geminiStreamToolCall, parts []map[string]any) int {
	if len(sent) == 0 {
		return 0
	}
	calls := make([]geminiStreamToolCall, 0, len(parts))
	for _, part := range parts {
		if call, ok := parseGeminiStreamToolCall(part); ok {
			calls = append(calls, call)
		}
	}
	if len(calls) < len(sent) || !slices.Equal(calls[:len(sent)], sent) {
		return 0
	}
	return len(sent)
}
