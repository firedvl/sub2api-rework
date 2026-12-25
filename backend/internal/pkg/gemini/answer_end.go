package gemini

import (
	"cmp"
	"fmt"
	"net/http"

	"github.com/tidwall/gjson"
)

// AnswerEnd collects how Google ended an answer. The HTTP status is 200 even if Google
// blocked the prompt, filtered the answer or broke it off with an error of its own.
type AnswerEnd struct {
	// Whole is for an answer that Google sent in one piece. It is complete even if it does
	// not say how it ended.
	Whole bool

	finishReason  string
	finishMessage string
	blockReason   string
	failure       *AnswerError
}

// AnswerError says why an answer broke off.
type AnswerError struct {
	Status  int    // the HTTP status that fits
	Reason  string // Google's name for it, empty if the answer just stopped
	Message string
}

func (e *AnswerError) Error() string { return e.Message }

// ClaudeType is the error type by which a Claude client decides what to do next.
func (e *AnswerError) ClaudeType() string {
	switch e.Status {
	case http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable:
		return "overloaded_error"
	case http.StatusGatewayTimeout:
		return "timeout_error"
	}
	return "api_error"
}

// ClaudeStop is the end of an answer in Claude's format, the delta of message_delta.
type ClaudeStop struct {
	Reason   string       `json:"stop_reason"`
	Sequence *string      `json:"stop_sequence"`
	Details  *StopDetails `json:"stop_details,omitempty"`
}

// StopDetails says why a request was declined.
type StopDetails struct {
	Type        string  `json:"type"` // "refusal"
	Category    *string `json:"category"`
	Explanation *string `json:"explanation"`
}

// filterTexts holds the finish reasons that say that Google filtered the answer. The
// texts are those of Google's own CLI.
var filterTexts = map[string]string{
	"SAFETY":                   "Response stopped due to safety reasons.",
	"RECITATION":               "Response stopped due to recitation policy.",
	"LANGUAGE":                 "Response stopped due to unsupported language.",
	"BLOCKLIST":                "Response stopped due to forbidden terms.",
	"PROHIBITED_CONTENT":       "Response stopped due to prohibited content.",
	"SPII":                     "Response stopped due to sensitive personally identifiable information.",
	"IMAGE_SAFETY":             "Response stopped due to image safety violations.",
	"IMAGE_PROHIBITED_CONTENT": "Response stopped due to prohibited image content.",
	"IMAGE_RECITATION":         "Response stopped.",
	"ESCALATION":               "Response stopped.",
}

// FilterText describes a finish reason that says that Google filtered the answer.
func FilterText(finishReason string) (text string, filtered bool) {
	text, filtered = filterTexts[finishReason]
	return text, filtered
}

// Read looks for the end of the answer in an event of a stream or in a whole reply.
func (e *AnswerEnd) Read(event []byte) { e.read(gjson.ParseBytes(event)) }

func (e *AnswerEnd) read(event gjson.Result) {
	event.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "response": // Code Assist and Antigravity wrap the answer
			e.read(value)
		case "error":
			if value.IsObject() {
				e.failure = reportedError(value)
			}
		case "promptFeedback":
			switch reason := value.Get("blockReason").Str; reason {
			case "", "BLOCK_REASON_UNSPECIFIED", "BLOCKED_REASON_UNSPECIFIED":
			default:
				e.blockReason = reason
			}
		case "candidates":
			candidate := value.Get("0")
			if reason := candidate.Get("finishReason").Str; reason != "" {
				e.finishReason, e.finishMessage = reason, candidate.Get("finishMessage").Str
			}
		}
		return true
	})
}

func reportedError(reported gjson.Result) *AnswerError {
	failure := &AnswerError{
		Status:  int(reported.Get("code").Int()),
		Reason:  cmp.Or(reported.Get("status").Str, "UNKNOWN"),
		Message: cmp.Or(reported.Get("message").Str, "Gemini reported an error"),
	}
	if failure.Status < 400 || failure.Status > 599 {
		failure.Status = http.StatusBadGateway
	}
	return failure
}

// Known reports whether Google said how the answer ended.
func (e *AnswerEnd) Known() bool {
	return e.finishReason != "" || e.blockReason != "" || e.failure != nil
}

// StreamStop is Stop for a Claude client that has already seen the text of the answer. If
// Google then lost a tool call, it returns the stop reason of a tool call. Claude Code
// notices that there is none and asks the model for it.
func (e *AnswerEnd) StreamStop(hasText, hasToolCall bool) (ClaudeStop, *AnswerError) {
	if e.failure == nil && hasText && (e.finishReason == "MALFORMED_FUNCTION_CALL" || e.finishReason == "UNEXPECTED_TOOL_CALL") {
		return ClaudeStop{Reason: "tool_use"}, nil
	}
	return e.Stop(hasText, hasToolCall)
}

// Stop translates the end for a Claude client, or returns why the answer broke off.
// hasText and hasToolCall say what is in the answer. Like Google's own CLI, it accepts
// an answer with a tool call whatever the finish reason is.
func (e *AnswerEnd) Stop(hasText, hasToolCall bool) (ClaudeStop, *AnswerError) {
	if e.failure != nil {
		return ClaudeStop{}, e.failure
	}
	if e.blockReason != "" {
		return declined("Gemini blocked the prompt (" + e.blockReason + ").")
	}
	if text, filtered := FilterText(e.finishReason); filtered {
		if e.finishMessage != "" {
			text = e.finishMessage
		}
		return declined(text)
	}
	if hasToolCall {
		return ClaudeStop{Reason: "tool_use"}, nil
	}

	switch e.finishReason {
	case "STOP":
		return ClaudeStop{Reason: "end_turn"}, nil
	case "MAX_TOKENS", "CONTINUATION":
		return ClaudeStop{Reason: "max_tokens"}, nil
	case "":
		if e.Whole && hasText {
			return ClaudeStop{Reason: "end_turn"}, nil
		}
		return ClaudeStop{}, &AnswerError{Status: http.StatusBadGateway, Message: "Gemini's answer broke off (missing terminal event)"}
	case "MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL", "TOO_MANY_TOOL_CALLS",
		"MALFORMED_RESPONSE", "MISSING_THOUGHT_SIGNATURE", "PUP_LIMITED_DISABLED":
	default:
		if hasText {
			return ClaudeStop{Reason: "end_turn"}, nil
		}
	}
	message := fmt.Sprintf("Gemini's answer broke off (%s)", e.finishReason)
	if e.finishMessage != "" {
		message += fmt.Sprintf(": %.300s", e.finishMessage)
	}
	return ClaudeStop{}, &AnswerError{Status: http.StatusBadGateway, Reason: e.finishReason, Message: message}
}

func declined(explanation string) (ClaudeStop, *AnswerError) {
	return ClaudeStop{Reason: "refusal", Details: &StopDetails{Type: "refusal", Explanation: &explanation}}, nil
}
