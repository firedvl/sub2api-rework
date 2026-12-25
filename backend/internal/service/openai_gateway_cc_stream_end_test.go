//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCCReportedError(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    string
	}{
		{"no error field", `{"choices":[{"delta":{"content":"a"},"finish_reason":null}]}`, ""},
		{"null", `{"error":null,"choices":[]}`, ""},
		{"empty text", `{"error":"","choices":[]}`, ""},
		{"empty object", `{"error":{},"choices":[]}`, ""},
		{"false", `{"error":false,"choices":[]}`, ""},
		{"the answer talks about errors", `{"choices":[{"delta":{"content":"{\"error\":\"x\"}"},"finish_reason":null}]}`, ""},
		{"a tool is called error", `{"choices":[{"delta":{"tool_calls":[{"function":{"name":"error"}}]},"finish_reason":null}]}`, ""},
		{"object", `{"error":{"message":"No capacity","code":503}}`, "No capacity"},
		{"text", `{"error":"model overloaded"}`, "model overloaded"},
		{"object without a message", `{"error":{"code":500}}`, `{"code":500}`},
		{"finish reason only", `{"choices":[{"delta":{},"finish_reason":"error"}]}`, "Upstream response failed"},
		{"DashScope puts it into the text", `{"choices":[{"delta":{"content":"Requests rate limit exceeded"},"finish_reason":"error_finish"}]}`, "Requests rate limit exceeded"},
		{"Z.ai lost its connection", `{"choices":[{"delta":{"content":""},"finish_reason":"network_error"}]}`, "Upstream response failed (network_error)"},
		{"DeepSeek ran out of machines", `{"error":{},"choices":[{"delta":{"content":"a"},"finish_reason":"insufficient_system_resource"}]}`, "Upstream response failed (insufficient_system_resource)"},
		{"DeepSeek was interrupted", `{"choices":[{"message":{"content":"Half"},"finish_reason":"aborted"}]}`, "Upstream response failed (aborted)"},
		{"finished", `{"choices":[{"delta":{},"finish_reason":"stop"}]}`, ""},
		{"error in the choice", `{"choices":[{"message":{"content":"Half"},"finish_reason":"error","error":{"code":502,"message":"Provider disconnected"}}]}`, "Provider disconnected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finished := gjson.Get(tt.payload, "choices.0.finish_reason").Str != ""
			message, failed := ccReportedError([]byte(tt.payload), finished)
			require.Equal(t, tt.want != "", failed)
			require.Equal(t, tt.want, message)
		})
	}
}

// Billing needs the usage of a failed answer, even when it follows the error.
func TestFailedChatStreamKeepsItsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const text = `data: {"id":"chatcmpl_1","model":"gpt-5.4","choices":[{"index":0,"delta":{"role":"assistant","content":"Half"},"finish_reason":null}]}` + "\n\n"
	const failure = `data: {"error":{"message":"No capacity"}}` + "\n\n"
	const late = `data: {"id":"chatcmpl_1","model":"gpt-5.4","choices":[{"index":0,"delta":{"content":"late"},"finish_reason":null}]}` + "\n\n"
	const usage = `data: {"id":"chatcmpl_1","model":"gpt-5.4","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":5}}` + "\n\n"

	forwards := map[string]func(*OpenAIGatewayService, *gin.Context) (*OpenAIForwardResult, error){
		"/v1/messages": func(svc *OpenAIGatewayService, c *gin.Context) (*OpenAIForwardResult, error) {
			body := []byte(`{"model":"gpt-5.4","max_tokens":8,"messages":[{"role":"user","content":"hi"}],"stream":true}`)
			return svc.ForwardAsAnthropic(context.Background(), c, forceChatMessagesFallbackAccount(), body, "", "")
		},
		"/v1/responses": func(svc *OpenAIGatewayService, c *gin.Context) (*OpenAIForwardResult, error) {
			body := []byte(`{"model":"gpt-5.4","input":"hi","stream":true}`)
			return svc.Forward(context.Background(), c, forceChatResponsesFallbackAccount(), body)
		},
	}
	for path, forward := range forwards {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(nil))
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(text + failure + late + usage + "data: [DONE]\n\n")),
			}}}

			result, err := forward(svc, c)

			require.ErrorContains(t, err, "No capacity")
			require.NotNil(t, result)
			require.Equal(t, 11, result.Usage.InputTokens)
			require.Equal(t, 5, result.Usage.OutputTokens)
			require.Contains(t, rec.Body.String(), "Half")
			require.NotContains(t, rec.Body.String(), "late")
		})
	}
}

// Grok and some self-hosted servers report the usage so far in every chunk. Only
// usage that comes after the last output shows that the answer is finished.
func TestRunningUsageDoesNotFinishAnAnswer(t *testing.T) {
	const usage = `"usage":{"prompt_tokens":3,"completion_tokens":4}`
	const role = `{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}],` + usage + `}`
	const text = `{"choices":[{"index":0,"delta":{"content":"Half"},"finish_reason":null}],` + usage + `}`
	const reasoning = `{"choices":[{"index":0,"delta":{"content":null,"reasoning_content":"Think"}}],` + usage + `}`
	const toolCall = `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"a"}}]}}],` + usage + `}`
	const finalUsage = `{"choices":[],` + usage + `}`
	const finalUsageWithChoice = `{"choices":[{"index":0,"delta":{"role":"assistant","content":"","tool_calls":[]}}],` + usage + `}`

	tests := []struct {
		name     string
		chunks   []string
		finished bool
	}{
		{"text", []string{role, text, text}, false},
		{"reasoning", []string{role, reasoning}, false},
		{"tool call", []string{role, toolCall}, false},
		{"text after a role chunk with usage", []string{role, `{"choices":[{"index":0,"delta":{"content":"Half"}}]}`}, false},
		{"final usage without choices", []string{role, text, finalUsage}, true},
		{"final usage with an empty choice", []string{role, text, finalUsageWithChoice}, true},
		{"finish reason in the last text chunk", []string{role, `{"choices":[{"index":0,"delta":{"content":"."},"finish_reason":"stop"}],` + usage + `}`}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var state openAIRawStreamTerminalState
			for _, chunk := range tt.chunks {
				state.ObserveDataLine(chunk)
			}
			require.Equal(t, tt.finished, state.Terminated())
		})
	}
}
