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

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Three tools ran at the same time. The results come back in another order, one tool
// failed, two returned a file, and Claude Code ends the turn with a reminder.
const chatWithToolFiles = `{"model":"MODEL","max_tokens":1000,"messages":[
{"role":"user","content":"Check the design"},
{"role":"assistant","content":[
 {"type":"thinking","thinking":"SECRET THOUGHT","signature":"EoYB"},
 {"type":"tool_use","id":"toolu_1","name":"Read","input":{"n":1}},
 {"type":"tool_use","id":"toolu_2","name":"Read","input":{"n":2}},
 {"type":"tool_use","id":"toolu_3","name":"Read","input":{"n":3}}]},
{"role":"user","content":[
 {"type":"tool_result","tool_use_id":"toolu_3","is_error":true,"content":"File does not exist."},
 {"type":"tool_result","tool_use_id":"toolu_2","content":[{"type":"text","text":"PDF file read"},{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"UERG"}}]},
 {"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"Screenshot"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"UE5H"}}]},
 {"type":"text","text":"Keep the list current."}]}]}`

func TestGeminiSeesTheFilesThatToolsReturn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		sig     = `"thoughtSignature":"skip_thought_signature_validator"`
		png     = `{"inlineData":{"mimeType":"image/png","data":"UE5H"}}`
		pdf     = `{"inlineData":{"mimeType":"application/pdf","data":"UERG"}}`
		remind  = `{"text":"Keep the list current."}`
		failed  = `{"functionResponse":{"name":"Read","response":{"error":"File does not exist."}}}`
		pdfRead = `{"functionResponse":{"name":"Read","response":{"content":"PDF file read"}}}`
		start   = `[{"role":"user","parts":[{"text":"Check the design"}]},{"role":"model","parts":[
			{"functionCall":{"name":"Read","args":{"n":1}},` + sig + `},{"functionCall":{"name":"Read","args":{"n":2}},` + sig + `},{"functionCall":{"name":"Read","args":{"n":3}},` + sig + `}]},`
	)
	gemini := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}

	for model, test := range map[string]struct {
		account *Account
		want    string
	}{
		"gemini-3.5-flash": {gemini, start + `{"role":"user","parts":[
			{"functionResponse":{"name":"Read","response":{"content":"Screenshot"},"parts":[` + png + `]}},` + pdfRead + `,` + failed + `]},
			{"role":"user","parts":[` + remind + `,` + pdf + `]}]`},
		"gemini-2.5-pro": {gemini, start + `{"role":"user","parts":[
			{"functionResponse":{"name":"Read","response":{"content":"Screenshot"}}},` + pdfRead + `,` + failed + `]},
			{"role":"user","parts":[` + remind + `,` + pdf + `,` + png + `]}]`},
		"gemini-3.1-pro-high": {newAntigravityCompatAccount(AccountTypeOAuth), `[{"role":"user","parts":[{"text":"Check the design"}]},{"role":"model","parts":[
			{"text":"SECRET THOUGHT","thought":true,"thoughtSignature":"EoYB"},
			{"functionCall":{"id":"toolu_1","name":"Read","args":{"n":1}},` + sig + `},{"functionCall":{"id":"toolu_2","name":"Read","args":{"n":2}},` + sig + `},{"functionCall":{"id":"toolu_3","name":"Read","args":{"n":3}},` + sig + `}]},
			{"role":"user","parts":[
			{"functionResponse":{"id":"toolu_3","name":"Read","response":{"result":"File does not exist."}}},
			{"functionResponse":{"id":"toolu_2","name":"Read","response":{"result":"PDF file read"}}},
			{"functionResponse":{"id":"toolu_1","name":"Read","response":{"result":"Screenshot"}}}]},
			{"role":"user","parts":[` + remind + `,` + pdf + `,` + png + `]}]`},
	} {
		t.Run(model, func(t *testing.T) {
			answer, contentType, path := `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`, "application/json", "contents"
			if test.account.Platform == PlatformAntigravity {
				answer, contentType, path = `data: {"response":`+answer+"}\n\n", "text/event-stream", "request.contents"
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(answer))}}
			body := []byte(strings.Replace(chatWithToolFiles, "MODEL", model, 1))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))

			var err error
			if test.account.Platform == PlatformAntigravity {
				_, err = newAntigravityCompatService(config.GatewayConfig{}, upstream).Forward(context.Background(), c, test.account, body, false)
			} else {
				_, err = (&GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}).Forward(context.Background(), c, test.account, body)
			}
			require.NoError(t, err)
			require.JSONEq(t, test.want, gjson.GetBytes(upstream.lastBody, path).Raw)
		})
	}
}
