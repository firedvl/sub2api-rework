package gemini

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The names are those of Google's FinishReason and BlockReason, as of December 2026.
func TestAnswerEnd(t *testing.T) {
	const (
		declined = "refusal"
		broken   = "error"
	)
	endings := []struct {
		reasons                       []string
		nothing, text, toolCall, seen string // seen: a Claude client already saw the text
	}{
		{[]string{"STOP"}, "end_turn", "end_turn", "tool_use", "end_turn"},
		{[]string{"MAX_TOKENS", "CONTINUATION"}, "max_tokens", "max_tokens", "tool_use", "max_tokens"},
		{[]string{
			"SAFETY", "RECITATION", "LANGUAGE", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "ESCALATION",
			"IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION",
		}, declined, declined, declined, declined},
		{[]string{"MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL"}, broken, broken, "tool_use", "tool_use"},
		{[]string{
			"", "TOO_MANY_TOOL_CALLS", "MALFORMED_RESPONSE", "MISSING_THOUGHT_SIGNATURE", "PUP_LIMITED_DISABLED",
		}, broken, broken, "tool_use", broken},
		{[]string{"OTHER", "IMAGE_OTHER", "NO_IMAGE", "FINISH_REASON_UNSPECIFIED", "SOMETHING_NEW"}, broken, "end_turn", "tool_use", "end_turn"},
	}
	for _, ending := range endings {
		for _, reason := range ending.reasons {
			t.Run("finish reason "+reason, func(t *testing.T) {
				var end AnswerEnd
				end.Read([]byte(`{"response":{"candidates":[{"content":{"parts":[{"text":"Hi"}]}}]}}`))
				require.False(t, end.Known())
				end.Read([]byte(`{"response":{"candidates":[{"finishReason":"` + reason + `"}]}}`))
				end.Read([]byte(`{"usageMetadata":{"promptTokenCount":1}}`))
				require.Equal(t, reason != "", end.Known())

				for _, check := range []struct {
					want string
					stop func(hasText, hasToolCall bool) (ClaudeStop, *AnswerError)
					args [2]bool
				}{
					{ending.nothing, end.Stop, [2]bool{false, false}},
					{ending.text, end.Stop, [2]bool{true, false}},
					{ending.toolCall, end.Stop, [2]bool{true, true}},
					{ending.nothing, end.StreamStop, [2]bool{false, false}},
					{ending.seen, end.StreamStop, [2]bool{true, false}},
					{ending.toolCall, end.StreamStop, [2]bool{true, true}},
				} {
					stop, failure := check.stop(check.args[0], check.args[1])
					if check.want == broken {
						require.NotNil(t, failure, check.args)
						require.Equal(t, reason, failure.Reason)
						continue
					}
					require.Nil(t, failure, check.args)
					require.Equal(t, check.want, stop.Reason, check.args)
					require.Equal(t, check.want == declined, stop.Details != nil)
				}
			})
		}
	}
}

func TestAnswerEndExplains(t *testing.T) {
	tests := []struct {
		name, event, explanation string
		failure                  *AnswerError
	}{
		{"blocked prompt", `{"promptFeedback":{"blockReason":"SAFETY"}}`, "Gemini blocked the prompt (SAFETY).", nil},
		{"filter", `{"candidates":[{"finishReason":"SPII"}]}`, "Response stopped due to sensitive personally identifiable information.", nil},
		{"filter in Google's words", `{"candidates":[{"finishReason":"SAFETY","finishMessage":"Blocked by the filter for weapons."}]}`, "Blocked by the filter for weapons.", nil},
		{"unspecified block reason", `{"promptFeedback":{"blockReason":"BLOCK_REASON_UNSPECIFIED"},"candidates":[{"finishReason":"STOP"}]}`, "", nil},
		{"unspecified block reason of Vertex", `{"promptFeedback":{"blockReason":"BLOCKED_REASON_UNSPECIFIED"},"candidates":[{"finishReason":"STOP"}]}`, "", nil},
		{
			"broken tool call", `{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL","finishMessage":"Malformed function call: print(save(42))"}]}`, "",
			&AnswerError{502, "MALFORMED_FUNCTION_CALL", "Gemini's answer broke off (MALFORMED_FUNCTION_CALL): Malformed function call: print(save(42))"},
		},
		{"no end", `{}`, "", &AnswerError{502, "", "Gemini's answer broke off (missing terminal event)"}},
		{
			"error", `{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}`, "",
			&AnswerError{503, "UNAVAILABLE", "The model is overloaded."},
		},
		{"error without details", `{"error":{}}`, "", &AnswerError{502, "UNKNOWN", "Gemini reported an error"}},
		{"no error", `{"error":null,"candidates":[{"finishReason":"STOP"}]}`, "", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var end AnswerEnd
			end.Read([]byte(test.event))
			stop, failure := end.Stop(false, false)
			require.Equal(t, test.failure, failure)
			if test.explanation == "" {
				require.Nil(t, stop.Details)
				return
			}
			require.Equal(t, "refusal", stop.Details.Type)
			require.Equal(t, test.explanation, *stop.Details.Explanation)
		})
	}
}

func TestWholeAnswerNeedsNoReason(t *testing.T) {
	end := AnswerEnd{Whole: true}
	end.Read([]byte(`{"candidates":[{"content":{"parts":[{"text":"Hi"}]}}]}`))

	stop, failure := end.Stop(true, false)
	require.Nil(t, failure)
	require.Equal(t, "end_turn", stop.Reason)

	_, failure = end.Stop(false, false)
	require.NotNil(t, failure, "there is no answer")
}

func BenchmarkAnswerEndRead(b *testing.B) {
	event := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"A few words of an answer that is being streamed."}]},"index":0}],"usageMetadata":{"promptTokenCount":12000,"candidatesTokenCount":40,"totalTokenCount":12040},"modelVersion":"gemini-4-argon","responseId":"abc"}`)
	b.ReportAllocs()
	for b.Loop() {
		var end AnswerEnd
		end.Read(event)
	}
}
