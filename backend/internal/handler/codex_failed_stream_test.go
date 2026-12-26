//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// OpenAI reports a failure in a stream with an "error" event and response.failed behind
// it. Codex skips the first one. It then tells the user only that the connection broke.
func TestCodexLearnsWhyAStreamFailed(t *testing.T) {
	const (
		created = "event: response.created\n" + `data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}` + "\n\n"
		word    = "event: response.output_text.delta\n" + `data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"hello"}` + "\n\n"
		broken  = "event: error\n" + `data: {"type":"error","error":{"type":"server_error","code":"server_error","message":"The model crashed"}}` + "\n\n"
		failed  = "event: response.failed\n" + `data: {"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"The model crashed"}}}` + "\n\n"
		done    = `data: {"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n\n"
		request = `{"model":"gpt-5.4","stream":true,"input":"hi"}`
	)
	serve := func(t *testing.T, asCodex bool, account service.Account, streams ...string) *httptest.ResponseRecorder {
		var accounts []service.Account
		upstream := &slowUpstream{parts: map[int64][]string{}}
		for i, stream := range streams {
			account.ID, account.Priority = int64(i+1), i+1
			accounts = append(accounts, account)
			upstream.parts[account.ID] = []string{stream}
		}
		routes, body := openAIRoutes(t, accounts, upstream, nil), request
		if account.Platform == service.PlatformGrok {
			body = strings.Replace(request, "gpt-5.4", "grok-4.5", 1)
		}
		if asCodex {
			return sendAsCodex(routes, body)
		}
		return send(routes, "/v1/responses", body)
	}
	grok := apiKeyAccount(service.PlatformGrok, map[string]any{}, nil)

	for _, tt := range []struct {
		name    string
		account service.Account
		stream  string
	}{
		{"OpenAI", responsesAPIAccount(), created + word + broken + failed},
		{"only an error event", responsesAPIAccount(), created + word + broken},
		{"error fields at the top", responsesAPIAccount(), created + word + "event: error\n" + `data: {"type":"error","code":"server_error","message":"The model crashed","param":null}` + "\n\n"},
		{"without event names", responsesAPIAccount(), created + word + broken[len("event: error\n"):]},
		{"Grok", grok, created + word + broken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, true, tt.account, tt.stream)

			require.Equal(t, http.StatusOK, rec.Code)
			require.NotContains(t, rec.Body.String(), `"type":"error"`)
			require.NotContains(t, rec.Body.String(), "event: error")
			require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.failed"`), rec.Body.String())
			_, data, _ := strings.Cut(rec.Body.String(), word)
			_, data, _ = strings.Cut(data, "data: ")
			require.Equal(t, "The model crashed", gjson.Get(data, "response.error.message").String())
			require.Equal(t, "server_error", gjson.Get(data, "response.error.code").String())
			require.Equal(t, "resp_1", gjson.Get(data, "response.id").String())
		})
	}
	t.Run("the connection to the provider breaks", func(t *testing.T) {
		routes := openAIRoutes(t, []service.Account{responsesAPIAccount()}, &cannedUpstream{
			status: http.StatusOK, contentType: "text/event-stream", body: brokenStream(created + word),
		}, nil)

		_, data, _ := strings.Cut(sendAsCodex(routes, request).Body.String(), word)
		event, data, _ := strings.Cut(data, "\ndata: ")
		require.Equal(t, "event: response.failed", event)
		require.Equal(t, "upstream_stream_read_error", gjson.Get(data, "response.error.code").String())
		require.Equal(t, "Upstream response stream was interrupted", gjson.Get(data, "response.error.message").String())
		require.Equal(t, 1, strings.Count(data, "response.failed"), data)
	})
	t.Run("other clients keep the event", func(t *testing.T) {
		rec := serve(t, false, responsesAPIAccount(), created+word+broken+failed)

		require.Equal(t, created+word+broken, rec.Body.String())
	})
	t.Run("another account takes over before the first word", func(t *testing.T) {
		rec := serve(t, true, responsesAPIAccount(), created+broken+failed, created+word+done)

		require.Contains(t, rec.Body.String(), "hello")
		require.NotContains(t, rec.Body.String(), "crashed")
	})
}
