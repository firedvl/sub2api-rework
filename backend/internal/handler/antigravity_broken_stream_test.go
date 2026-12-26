//go:build unit

package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Codex skips "error" events. The others have to read a sentence, not a code.
func TestOpenAIClientsLearnThatAnAntigravityStreamBrokeOff(t *testing.T) {
	const words = "Upstream response stream was interrupted"
	start := strings.Repeat(`data: {"response":`+googleHello+"}\n\n", 2)
	routes := func(t *testing.T) http.Handler {
		upstream := &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: brokenStream(start)}
		return testGroup{platform: service.PlatformAntigravity}.routes(t, upstream, geminiGroupAccounts()["Antigravity"])
	}
	t.Run("Codex", func(t *testing.T) {
		stream := sendAsCodex(routes(t), `{"model":"gemini-3.1-pro-high","stream":true,"input":"hi"}`).Body.String()

		require.NotContains(t, stream, "event: error")
		_, data, found := strings.Cut(stream, "event: response.failed\ndata: ")
		require.True(t, found, stream)
		require.Equal(t, "stream_read_error", gjson.Get(data, "response.error.code").String())
		require.Equal(t, words, gjson.Get(data, "response.error.message").String())
	})
	for path, body := range map[string]string{
		"/v1/responses":        `{"model":"gemini-3.1-pro-high","stream":true,"input":"hi"}`,
		"/v1/chat/completions": `{"model":"gemini-3.1-pro-high","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
	} {
		t.Run(path, func(t *testing.T) {
			_, reported := readAsSDK(t, path, send(routes(t), path, body).Body.String())

			require.Equal(t, words, reported)
		})
	}
}
