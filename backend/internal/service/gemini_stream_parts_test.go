//go:build unit

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiStreamKeepsParallelToolCallsApart(t *testing.T) {
	const (
		callSF     = `{"functionCall":{"name":"get_weather","args":{"city":"SF"}}}`
		callNYC    = `{"functionCall":{"name":"get_weather","args":{"city":"NYC"}}}`
		callTime   = `{"functionCall":{"name":"get_time"}}`
		callSFID1  = `{"functionCall":{"id":"1","name":"get_weather","args":{"city":"SF"}}}`
		callSFID2  = `{"functionCall":{"id":"2","name":"get_weather","args":{"city":"SF"}}}`
		textPart   = `{"text":"Checking. "}`
		argsSF     = `get_weather {"city":"SF"}`
		argsNYC    = `get_weather {"city":"NYC"}`
		argsNoTime = `get_time {}`
	)
	tests := map[string]struct {
		chunks []string
		want   []string
	}{
		"same function twice in one chunk":  {[]string{callSF + "," + callNYC}, []string{argsSF, argsNYC}},
		"same function in separate chunks":  {[]string{callSF, callNYC}, []string{argsSF, argsNYC}},
		"identical calls in one chunk":      {[]string{callSF + "," + callSF}, []string{argsSF, argsSF}},
		"identical calls with separate IDs": {[]string{callSFID1, callSFID2}, []string{argsSF, argsSF}},
		"different functions":               {[]string{callSF + "," + callTime}, []string{argsSF, argsNoTime}},
		"every chunk repeats the answer": {
			[]string{textPart + "," + callSF, textPart + "," + callSF + "," + callNYC, textPart + "," + callSF + "," + callNYC},
			[]string{argsSF, argsNYC},
		},
		"arguments as text in pieces": {
			[]string{`{"functionCall":{"name":"get_weather","args":"{\"city\":"}}`, `{"functionCall":{"name":"get_weather","args":"\"SF\"}"}}`},
			[]string{argsSF},
		},
	}

	for name, tt := range tests {
		var body strings.Builder
		for _, parts := range tt.chunks {
			body.WriteString(`data: {"candidates":[{"content":{"parts":[` + parts + `]}}]}` + "\n\n")
		}
		svc := &GeminiMessagesCompatService{}

		t.Run("messages/"+name, func(t *testing.T) {
			stream := runGeminiStream(t, body.String(), func(c *gin.Context, resp *http.Response) error {
				_, err := svc.handleStreamingResponse(c, resp, time.Now(), "claude-opus-5-6")
				return err
			})
			var names, arguments, ids []string
			position := map[int64]int{}
			for _, event := range sseTestData(stream) {
				switch {
				case event.Get("content_block.type").String() == "tool_use":
					position[event.Get("index").Int()] = len(names)
					names = append(names, event.Get("content_block.name").String())
					ids = append(ids, event.Get("content_block.id").String())
					arguments = append(arguments, "")
				case event.Get("delta.type").String() == "input_json_delta":
					arguments[position[event.Get("index").Int()]] += event.Get("delta.partial_json").String()
				}
			}
			requireToolCalls(t, tt.want, names, arguments, ids)
		})
		t.Run("chat/"+name, func(t *testing.T) {
			stream := runGeminiStream(t, body.String(), func(c *gin.Context, resp *http.Response) error {
				_, err := svc.handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), "gemini-3.7-flash", false, false)
				return err
			})
			var names, arguments, ids []string
			for _, chunk := range sseTestData(stream) {
				for _, call := range chunk.Get("choices.0.delta.tool_calls").Array() {
					index := int(call.Get("index").Int())
					if index == len(names) {
						names = append(names, call.Get("function.name").String())
						ids = append(ids, call.Get("id").String())
						arguments = append(arguments, "")
					}
					arguments[index] += call.Get("function.arguments").String()
				}
			}
			requireToolCalls(t, tt.want, names, arguments, ids)
		})
	}
}

func TestGeminiStreamKeepsEveryPieceOfText(t *testing.T) {
	tests := map[string]struct {
		chunks []string
		want   string
	}{
		"a later chunk equals the start of the answer": {
			[]string{"```", "sh\nls\n", "```", "\nThen:\n", "```", "sh\npwd\n", "```"},
			"```sh\nls\n```\nThen:\n```sh\npwd\n```",
		},
		"every chunk repeats the answer":          {[]string{"He", "Hello", "Hello", "Hello world"}, "Hello world"},
		"one repeat is shorter than the last":     {[]string{"Hello", "Hello world", "Hello", "Hello world!"}, "Hello world!"},
		"empty chunks between repeated answers":   {[]string{"Hello", "", "Hello world"}, "Hello world"},
		"a trailing null character is not text":   {[]string{"Hello", " world\u0000"}, "Hello world"},
		"new text only, with a repeated sentence": {[]string{"Yes. ", "No. ", "Yes. ", "No. "}, "Yes. No. Yes. No. "},
	}
	for name, tt := range tests {
		var body strings.Builder
		for _, chunk := range tt.chunks {
			encoded, err := json.Marshal(chunk)
			require.NoError(t, err)
			body.WriteString(`data: {"candidates":[{"content":{"parts":[{"text":` + string(encoded) + `}]}}]}` + "\n\n")
		}
		svc := &GeminiMessagesCompatService{}
		t.Run("messages/"+name, func(t *testing.T) {
			var got strings.Builder
			for _, event := range sseTestData(runGeminiStream(t, body.String(), func(c *gin.Context, resp *http.Response) error {
				_, err := svc.handleStreamingResponse(c, resp, time.Now(), "claude-opus-5-6")
				return err
			})) {
				got.WriteString(event.Get("delta.text").String())
			}
			require.Equal(t, tt.want, got.String())
		})
		t.Run("chat/"+name, func(t *testing.T) {
			var got strings.Builder
			for _, chunk := range sseTestData(runGeminiStream(t, body.String(), func(c *gin.Context, resp *http.Response) error {
				_, err := svc.handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), "gemini-3.7-flash", false, false)
				return err
			})) {
				got.WriteString(chunk.Get("choices.0.delta.content").String())
			}
			require.Equal(t, tt.want, got.String())
		})
	}
}

func runGeminiStream(t *testing.T, body string, handle func(*gin.Context, *http.Response) error) string {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	require.NoError(t, handle(c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}))
	return rec.Body.String()
}

func sseTestData(stream string) []gjson.Result {
	var events []gjson.Result
	for line := range strings.Lines(stream) {
		if data, ok := strings.CutPrefix(line, "data: "); ok && gjson.Valid(data) {
			events = append(events, gjson.Parse(data))
		}
	}
	return events
}

func requireToolCalls(t *testing.T, want, names, arguments, ids []string) {
	t.Helper()
	got := make([]string, len(names))
	unique := map[string]struct{}{}
	for i, name := range names {
		got[i] = name + " " + arguments[i]
		unique[ids[i]] = struct{}{}
	}
	require.Equal(t, want, got)
	require.Len(t, unique, len(ids), "every call needs its own ID")
}
