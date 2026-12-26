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

// readAsGoogleSDK reads a stream as Google's libraries do (processStreamResponse in
// js-genai). They skip every frame that starts with an event name and raise an error only
// for an object with a numeric code.
func readAsGoogleSDK(stream string) (text string, code int64, message string) {
	for _, frame := range strings.Split(stream, "\n\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(frame), "data:")
		if !ok {
			continue
		}
		if failure := gjson.Get(data, "error"); failure.IsObject() && failure.Get("code").Type == gjson.Number {
			return text, failure.Get("code").Int(), failure.Get("message").String()
		}
		text += gjson.Get(data, "candidates.0.content.parts.0.text").String()
	}
	return text, 0, ""
}

const googleHello = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1}}`

// A connection that breaks must not look like the end of the answer.
func TestGeminiClientsLearnThatAnAnswerBrokeOff(t *testing.T) {
	const request = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	started := map[string]string{
		"Gemini":      "data: " + googleHello + "\n\n",
		"Antigravity": `data: {"response":` + googleHello + "}\n\n",
	}
	for name, start := range started {
		serve := func(t *testing.T, stream io.Reader) (int, string) {
			setupOpsErrorLogTestQueue(t, 4)
			group := testGroup{platform: service.PlatformGemini, ops: service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)}
			upstream := &cannedUpstream{status: http.StatusOK, contentType: "text/event-stream", body: stream}
			rec := group.serve(t, "/v1beta/models/gemini-3.1-pro-high:streamGenerateContent?alt=sse", request, upstream, geminiGroupAccounts()[name])
			return rec.Code, rec.Body.String()
		}
		logged := func(t *testing.T) *service.OpsInsertErrorLogInput {
			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			return (<-opsErrorLogQueue).entry
		}
		t.Run(name, func(t *testing.T) {
			status, stream := serve(t, brokenStream(start))

			require.Equal(t, http.StatusOK, status)
			text, code, message := readAsGoogleSDK(stream)
			require.Equal(t, "Hello", text)
			require.Equal(t, int64(http.StatusBadGateway), code, stream)
			require.Equal(t, "Upstream response stream was interrupted", message)
			require.NotContains(t, stream, "event:", "Google's Python library fails on such a line")
			entry := logged(t)
			require.Equal(t, http.StatusBadGateway, entry.StatusCode)
			require.Equal(t, "provider", entry.ErrorOwner)
		})
		t.Run(name+", before the first word", func(t *testing.T) {
			status, reply := serve(t, brokenStream(""))

			require.Equal(t, http.StatusBadGateway, status, reply)
			require.Equal(t, int64(http.StatusBadGateway), gjson.Get(reply, "error.code").Int(), reply)
			require.Equal(t, "Upstream response stream was interrupted", gjson.Get(reply, "error.message").String())
			require.Equal(t, http.StatusBadGateway, logged(t).StatusCode)
		})
		t.Run(name+", complete", func(t *testing.T) {
			status, stream := serve(t, strings.NewReader(start))

			require.Equal(t, http.StatusOK, status)
			require.Equal(t, "data: "+googleHello+"\n\n", stream)
			require.Zero(t, OpsErrorLogQueueLength())
		})
	}
}
