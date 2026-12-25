package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Claude declines a request with status 200 and often without a word. Codex and Chat
// clients took that for a finished, empty answer.
func TestClientsLearnThatClaudeDeclined(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const why = "It could enable cyber harm."
	const declined = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-opus-5-6","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n" +
		"event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"` + why + `"}},"usage":{"output_tokens":3}}` + "\n\n" +
		"event: message_stop\n" +
		`data: {"type":"message_stop"}` + "\n\n"

	for _, bridge := range claudeBridges() {
		t.Run(bridge.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(declined))}

			input, output, err := bridge.run(c, resp)
			require.NoError(t, err, "nothing failed")
			require.Equal(t, []int{10, 3}, []int{input, output})
			require.Empty(t, GetOpsStreamErrors(c), "operators must not see a failure of the provider")
			require.Equal(t, http.StatusOK, rec.Code)

			answers := []string{rec.Body.String()}
			if bridge.stream {
				answers = sseDataOf(answers[0])
			}
			said := func(paths ...string) (words []string) {
				for _, answer := range answers {
					for _, path := range paths {
						if word := gjson.Get(answer, path).String(); word != "" {
							words = append(words, word)
						}
					}
				}
				return words
			}
			switch {
			case bridge.chat:
				require.Equal(t, []string{why, "content_filter"}, said("choices.0.message.refusal", "choices.0.delta.refusal", "choices.0.finish_reason"))
				require.Empty(t, said("error"))
			case bridge.stream:
				require.Equal(t, []string{"invalid_prompt", "content_filter", why}, said("response.error.code", "response.incomplete_details.reason", "response.output.0.content.0.refusal"))
				require.Contains(t, rec.Body.String(), "event: response.failed\n")
			default:
				require.Equal(t, []string{"incomplete", "content_filter", why}, said("status", "incomplete_details.reason", "output.0.content.0.refusal"))
			}
		})
	}
}

func sseDataOf(stream string) (payloads []string) {
	for _, line := range strings.Split(stream, "\n") {
		if payload, ok := strings.CutPrefix(line, "data: "); ok {
			payloads = append(payloads, payload)
		}
	}
	return payloads
}

// A model that says no in its own words did answer. Without this, a long request was
// sent to the next account.
func TestOpenlyDeclinedRequestIsNoSilentRefusal(t *testing.T) {
	for _, payload := range []string{
		`{"choices":[{"delta":{"refusal":"I can't help with that."},"finish_reason":"stop"}]}`,
		`{"type":"response.refusal.delta","delta":"I can't help with that."}`,
		`{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"refusal","refusal":"I can't help with that."}]}]}}`,
	} {
		detector := newOpenAIChatSilentRefusalDetector(openAISilentRefusalMinRequestBodyBytes)
		detector.ObservePayload([]byte(payload))
		detector.ObservePayload([]byte(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`))
		require.True(t, detector.ShouldReleaseClientOutput(), payload)
		require.False(t, detector.IsSilentRefusal(), payload)
	}

	detector, stop := newOpenAIChatSilentRefusalDetector(openAISilentRefusalMinRequestBodyBytes), "stop"
	detector.ObserveChatChunk(apicompat.ChatCompletionsChunk{Choices: []apicompat.ChatChunkChoice{{
		Delta: apicompat.ChatDelta{Refusal: "I can't help with that."}, FinishReason: &stop,
	}}})
	require.False(t, detector.IsSilentRefusal())
}
