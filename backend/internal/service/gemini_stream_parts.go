package service

import (
	"encoding/json"
	"maps"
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

// geminiStreamText returns the new text of each chunk. Google sends only new text.
// Some compatible upstreams repeat the whole answer in every chunk. The first chunk
// that does not start with the answer so far rules that out for the whole stream.
type geminiStreamText struct {
	sent    string
	repeats bool // a chunk has repeated the answer
	newOnly bool // a chunk has not, so the answer no longer needs to be kept
}

func (t *geminiStreamText) next(chunk string) string {
	chunk = strings.TrimSuffix(chunk, "\u0000")
	if t.newOnly || chunk == "" {
		return chunk
	}
	if rest, ok := strings.CutPrefix(chunk, t.sent); ok {
		t.repeats = t.sent != ""
		t.sent = chunk
		return rest
	}
	if t.repeats && strings.HasPrefix(t.sent, chunk) {
		return ""
	}
	t.newOnly, t.sent = true, ""
	return chunk
}

// mergeGeminiChunk adds a chunk to the answer collected so far. A later value wins,
// and a field the chunk leaves out keeps its value, because the finish reason and
// the final usage can arrive in a chunk without parts. The caller collects the parts
// and adds them with mergeCollectedPartsToResponse.
func mergeGeminiChunk(answer, chunk map[string]any) map[string]any {
	if answer == nil {
		return chunk
	}
	candidate, later := firstGeminiCandidate(answer), firstGeminiCandidate(chunk)
	candidates, exists := answer["candidates"]
	maps.Copy(answer, chunk)
	if candidate != nil {
		maps.Copy(candidate, later)
	}
	if exists && (candidate != nil || later == nil) {
		answer["candidates"] = candidates
	}
	return answer
}

func firstGeminiCandidate(answer map[string]any) map[string]any {
	candidates, _ := answer["candidates"].([]any)
	if len(candidates) == 0 {
		return nil
	}
	candidate, _ := candidates[0].(map[string]any)
	return candidate
}
