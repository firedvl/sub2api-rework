//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Some providers answer 200 and put the failure into the body.
func TestErrorInsideASuccessfulChatReplyIsReported(t *testing.T) {
	const reply = `{"error":{"message":"No capacity","code":502},"user_id":"u"}`
	requests := map[string]string{
		"/v1/chat/completions": `{"model":"gpt-5.4","messages":[{"role":"user","content":"hi"}]}`,
		"/v1/messages":         messagesRequest(false),
		"/v1/responses":        `{"model":"gpt-5.4","input":"hi"}`,
	}
	for path, request := range requests {
		t.Run(path, func(t *testing.T) {
			rec := serveOpenAI(t, path, request, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(reply)})

			t.Log(rec.Code, rec.Body.String())
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Equal(t, "No capacity", gjson.Get(rec.Body.String(), "error.message").String())
		})
	}
}

func TestErrorInsideAChatStreamIsSentOnce(t *testing.T) {
	const request = `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	for name, body := range map[string]string{
		"then the connection closes": chatText + chatError,
		"then done":                  chatText + chatErrorFinish + chatDone,
		"before any output":          chatError,
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOpenAI(t, "/v1/chat/completions", request, chatOnlyAccount(), &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: strings.NewReader(body)})

			t.Log(rec.Code, rec.Body.String())
			require.Equal(t, 1, strings.Count(rec.Body.String(), "Provider disconnected unexpectedly"))
			require.NotContains(t, rec.Body.String(), "event: error")
		})
	}
}

// Ops must blame the provider account, not the gateway, for an answer that broke off.
func TestBrokenAnswerIsLoggedAsAProviderFailure(t *testing.T) {
	const chat = `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	const responses = `{"model":"gpt-5.4","input":"hi","stream":true}`
	const claudeText = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[]}}` + "\n\n"
	const responsesText = "event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"Half"}` + "\n\n"
	stream := func(body io.Reader) *cannedUpstream {
		return &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: body}
	}
	tests := []struct {
		name     string
		path     string
		request  string
		account  service.Account
		upstream *cannedUpstream
	}{
		{"chat, ends early", "/v1/chat/completions", chat, chatOnlyAccount(), stream(strings.NewReader(chatText))},
		{"chat, reports an error", "/v1/chat/completions", chat, chatOnlyAccount(), stream(strings.NewReader(chatText + chatErrorFinish + chatDone))},
		{"responses, ends early", "/v1/responses", responses, chatOnlyAccount(), stream(strings.NewReader(chatText))},
		{"responses, reports an error", "/v1/responses", responses, chatOnlyAccount(), stream(strings.NewReader(chatText + chatError))},
		{"messages, ends early", "/v1/messages", messagesRequest(true), chatOnlyAccount(), stream(strings.NewReader(chatText))},
		{"messages, connection breaks", "/v1/messages", messagesRequest(true), chatOnlyAccount(), stream(brokenStream(chatText))},
		{"messages, reports an error", "/v1/messages", messagesRequest(true), chatOnlyAccount(), stream(strings.NewReader(chatText + chatError))},
		{"messages, reports an error without streaming", "/v1/messages", messagesRequest(false), chatOnlyAccount(),
			&cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(`{"error":{"message":"No capacity"}}`)}},
		{"messages from a responses upstream, ends early", "/v1/messages", messagesRequest(true), responsesAPIAccount(), stream(strings.NewReader(responsesText))},
		{"messages from a responses upstream, connection breaks", "/v1/messages", messagesRequest(true), responsesAPIAccount(), stream(brokenStream(responsesText))},
		{"messages from a claude upstream, ends early", "/v1/messages", messagesRequest(true), nativeClaudeAccount(), stream(strings.NewReader(claudeText))},
		{"messages from a claude upstream, connection breaks", "/v1/messages", messagesRequest(true), nativeClaudeAccount(), stream(brokenStream(claudeText))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

			serveOpenAIWithOps(t, tt.path, tt.request, tt.account, tt.upstream, ops)

			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, "provider", entry.ErrorOwner, "%s %s", entry.ErrorPhase, entry.ErrorMessage)
			require.Equal(t, http.StatusBadGateway, entry.StatusCode)
			require.NotNil(t, entry.UpstreamErrorsJSON)
			require.Contains(t, *entry.UpstreamErrorsJSON, `"account_id":1`)
		})
	}
}
