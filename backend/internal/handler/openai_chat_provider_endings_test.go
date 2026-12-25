//go:build unit

package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Chat-only providers have endings of their own. A client that does not know them takes
// half an answer for a finished one.
func TestClientsUnderstandTheEndingsOfChatOnlyProviders(t *testing.T) {
	endings := []struct {
		provider, reason, delta string
		want                    string // how an OpenAI client sees it
		message                 string
	}{
		{"DeepSeek", "insufficient_system_resource", `{"content":""}`, "error", "Upstream response failed (insufficient_system_resource)"},
		{"DeepSeek", "aborted", `{"content":""}`, "error", "Upstream response failed (aborted)"},
		{"Z.ai", "network_error", `{"content":""}`, "error", "Upstream response failed (network_error)"},
		{"OpenRouter", "error", `{"content":""}`, "error", "Upstream response failed"},
		{"DashScope", "error_finish", `{"content":"Requests rate limit exceeded"}`, "error", "Requests rate limit exceeded"},
		{"Z.ai", "sensitive", `{}`, "content_filter", ""},
		{"Z.ai", "model_context_window_exceeded", `{}`, "length", ""},
		{"OpenAI", "stop", `{}`, "stop", ""},
		{"OpenAI", "length", `{}`, "length", ""},
	}
	const usage = `"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}`

	for _, ending := range endings {
		for _, stream := range []string{"true", "false"} {
			answer, contentType := chatText+`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":`+ending.delta+`,"finish_reason":"`+ending.reason+`"}],`+usage+"}\n\n"+chatDone, "text/event-stream"
			if stream == "false" {
				if ending.provider == "DashScope" {
					continue // It only uses this in streams.
				}
				answer, contentType = `{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-5.4","choices":[{"index":0,"message":{"role":"assistant","content":"Half an ans"},"finish_reason":"`+ending.reason+`"}],`+usage+`}`, "application/json"
			}
			for path, request := range map[string]string{
				"/v1/chat/completions": `{"model":"gpt-5.4","stream":` + stream + `,"messages":[{"role":"user","content":"hi"}]}`,
				"/v1/messages":         messagesRequest(stream == "true"),
				"/v1/responses":        `{"model":"gpt-5.4","stream":` + stream + `,"input":"hi"}`,
			} {
				t.Run(ending.provider+"/"+ending.reason+path+"/stream="+stream, func(t *testing.T) {
					rec := serveOpenAI(t, path, request, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: contentType, body: strings.NewReader(answer)})

					got, message := chatEndingAsSeen(rec.Body.String())
					require.Equal(t, ending.want, got, rec.Body.String())
					require.Equal(t, ending.message, message)
					if stream == "false" {
						require.Equal(t, ending.want == "error", rec.Code == http.StatusBadGateway, rec.Code)
					}
				})
			}
		}
	}
}

// chatEndingAsSeen reads an answer in any format until its end, like a client library.
func chatEndingAsSeen(answer string) (ending, message string) {
	var events []string
	if gjson.Valid(answer) {
		events = []string{answer}
	}
	for _, line := range strings.Split(answer, "\n") {
		if payload, ok := strings.CutPrefix(line, "data: "); ok {
			events = append(events, payload)
		}
	}
	standard := map[string]string{
		"end_turn": "stop", "max_tokens": "length", "refusal": "content_filter",
		"completed": "stop", "incompletemax_output_tokens": "length", "incompletecontent_filter": "content_filter",
	}
	for _, event := range events {
		if event == "[DONE]" {
			break
		}
		response := gjson.Parse(event)
		if inner := response.Get("response"); inner.Exists() {
			response = inner
		}
		if failure := response.Get("error"); failure.IsObject() {
			return "error", failure.Get("message").Str
		}
		reason := response.Get("choices.0.finish_reason").Str + response.Get("delta.stop_reason").Str + response.Get("stop_reason").Str
		if response.Get("output").Exists() {
			reason = response.Get("status").Str + response.Get("incomplete_details.reason").Str
		}
		if reason == "" || reason == "in_progress" {
			continue
		}
		ending = reason
		if known := standard[reason]; known != "" {
			ending = known
		}
	}
	return ending, ""
}
