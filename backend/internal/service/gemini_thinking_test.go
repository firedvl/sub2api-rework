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

// Without the setting the model thinks as much as it likes: a quick question waits for
// minutes, a hard one gets too little thought, and the client cannot change it.
func TestGoogleLearnsHowMuchToThink(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		messages = `{"model":"MODEL","max_tokens":100,SETTING"messages":[{"role":"user","content":"hi"}]}`
		chat     = `{"model":"MODEL",SETTING"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"reasoning","text":"old thought"},{"type":"text","text":"ok"}],"reasoning_content":"old thought"},{"role":"user","content":"go on"}]}`
		changed  = `{"model":"MODEL","max_tokens":100,SETTING"output_config":{"effort":"high"},"messages":[{"role":"user","content":"hi"},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`
	)
	gemini := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1,
		Credentials: map[string]any{"api_key": "k", "model_mapping": map[string]any{"claude-opus-5-6": "gemini-4-neon", "gemini-4-neon": "gemini-4-neon", "gemini-3.6-flash": "gemini-3.6-flash"}}}
	antigravity := newAntigravityCompatAccount(AccountTypeOAuth)
	antigravity.Credentials["model_mapping"] = map[string]any{
		"gemini-3.8-flash-low": "gemini-3.8-flash-low", "gemini-3.8-flash-medium": "gemini-3.8-flash-medium", "gemini-3.8-flash-high": "gemini-3.8-flash-high"}

	for _, test := range []struct{ name, model, format, setting, want, recorded string }{
		{"Claude client", "claude-opus-5-6", messages, `"thinking":{"type":"adaptive"},"output_config":{"effort":"max"},`, `{"thinkingLevel":"xhigh","includeThoughts":true}`, "xhigh"},
		{"Claude client", "gemini-4-neon", messages, `"thinking":{"type":"adaptive"},"output_config":{"effort":"medium"},`, `{"thinkingLevel":"medium","includeThoughts":true}`, "medium"},
		{"Claude client", "gemini-4-neon", messages, `"thinking":{"type":"enabled","budget_tokens":1024},`, `{"thinkingLevel":"low","includeThoughts":true}`, "low"},
		{"Claude client", "gemini-3.6-flash", messages, `"thinking":{"type":"disabled"},`, `{"thinkingLevel":"minimal"}`, "minimal"},
		{"Claude client", "gemini-4-neon", messages, ``, ``, ""},
		{"Claude client that changed the effort", "gemini-4-neon", changed, `"thinking":{"type":"adaptive"},`, `{"thinkingLevel":"low","includeThoughts":true}`, "low"},
		{"Chat client", "gemini-4-neon", chat, `"reasoning_effort":"low",`, `{"thinkingLevel":"low","includeThoughts":true}`, "low"},
		{"Chat client", "gemini-4-neon", chat, `"reasoning_effort":"xhigh",`, `{"thinkingLevel":"xhigh","includeThoughts":true}`, "xhigh"},
		{"Chat client", "gemini-4-neon", chat, `"reasoning_effort":"none",`, `{"thinkingLevel":"low"}`, "low"},
		{"Chat client", "gemini-4-neon", chat, ``, `{"includeThoughts":true}`, ""},
		{"Antigravity, Chat client", "gemini-3.8-flash", chat, `"reasoning_effort":"medium",`, `{"thinkingLevel":"medium","includeThoughts":true}`, "medium"},
		{"Antigravity, Chat client", "gemini-3.8-flash", chat, `"reasoning_effort":"none",`, `{"thinkingLevel":"low"}`, "none"},
		{"Antigravity, Chat client", "gemini-3.8-flash", chat, ``, ``, ""},
	} {
		t.Run(test.name+"/"+test.model+"/"+test.setting, func(t *testing.T) {
			body := []byte(strings.NewReplacer("MODEL", test.model, "SETTING", test.setting).Replace(test.format))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			upstream := &partsUpstream{}

			var result *ForwardResult
			var err error
			toGemini := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}
			switch {
			case strings.HasPrefix(test.name, "Antigravity"):
				result, err = newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream).ForwardAsChatCompletions(context.Background(), c, antigravity, body, nil)
			case test.format == chat:
				result, err = toGemini.ForwardAsChatCompletions(context.Background(), c, gemini, body)
			default:
				result, err = toGemini.Forward(context.Background(), c, gemini, body)
			}
			require.NoError(t, err)

			request := gjson.ParseBytes(upstream.body)
			if inner := request.Get("request"); inner.Exists() {
				if level := gjson.Get(test.want, "thinkingLevel").String(); level != "" {
					require.Equal(t, "gemini-3.8-flash-"+level, request.Get("model").String())
				}
				request = inner
			}
			if got := request.Get("generationConfig.thinkingConfig").Raw; test.want == "" {
				require.Empty(t, got)
			} else {
				require.JSONEq(t, test.want, got)
			}
			require.NotContains(t, string(upstream.body), "old thought", "Gemini would take it for text of its answer")
			recorded := ""
			if result.ReasoningEffort != nil {
				recorded = *result.ReasoningEffort
			}
			require.Equal(t, test.recorded, recorded)
		})
	}
}

func TestGeminiThoughtFragmentBoundaries(t *testing.T) {
	parts := []any{
		map[string]any{"thought": true, "text": "one"},
		map[string]any{"thought": true, "text": " two"},
		map[string]any{"thoughtSignature": "gemini-call:1:a", "functionCall": map[string]any{"name": "a"}},
		map[string]any{"text": "answer"},
		map[string]any{"thoughtSignature": "gemini-call:1:b", "functionCall": map[string]any{"name": "b"}},
		map[string]any{"thought": true, "text": "last"},
	}
	response := map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": parts}}}}
	out, _, err := convertGeminiToClaudeMessage(response, "model", []byte(`{"candidates":[{"finishReason":"STOP"}]}`), false, true)
	require.NoError(t, err)
	blocks, ok := out["content"].([]any)
	require.True(t, ok)
	require.Len(t, blocks, 6)
	require.Equal(t, map[string]any{"type": "thinking", "thinking": "one two", "signature": "gemini-call:1:a"}, blocks[0])
	for index, name := range map[int]string{1: "a", 4: "b"} {
		call, ok := blocks[index].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "tool_use", call["type"])
		require.Equal(t, name, call["name"])
	}
	require.Equal(t, map[string]any{"type": "text", "text": "answer"}, blocks[2])
	require.Equal(t, map[string]any{"type": "thinking", "thinking": "", "signature": "gemini-call:1:b"}, blocks[3])
	require.Equal(t, map[string]any{"type": "thinking", "thinking": "last", "signature": ""}, blocks[5])
}

// Google marks thoughts with "thought": true, in the same list as the answer.
func TestGeminiThoughtsAreNotPartOfTheAnswer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	chunks := []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"Let me ","thought":true}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"think.","thought":true}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"The answer "}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"is 42."},{"functionCall":{"name":"save","args":{"n":42}},"thoughtSignature":"s"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9,"thoughtsTokenCount":90}}`,
	}
	const whole = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Let me think.","thought":true},{"text":"The answer is 42."},{"functionCall":{"name":"save","args":{"n":42}},"thoughtSignature":"s"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9,"thoughtsTokenCount":90}}`

	accounts := map[string]*Account{
		"API key":     {ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}},
		"Code Assist": {ID: 2, Platform: PlatformGemini, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "t", "project_id": "p"}},
	}
	for name, account := range accounts {
		for _, stream := range []string{"true", "false"} {
			// Code Assist only streams, so the gateway joins the pieces
			answer, header := whole, "application/json"
			if codeAssist := name == "Code Assist"; codeAssist || stream == "true" {
				answer, header = "", "text/event-stream"
				for _, chunk := range chunks {
					if codeAssist {
						chunk = `{"response":` + chunk + `}`
					}
					answer += "data: " + chunk + "\r\n\r\n"
				}
			}
			forward := func(t *testing.T, body string, send func(*GeminiMessagesCompatService, *gin.Context, []byte) (*ForwardResult, error)) string {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {header}}, Body: io.NopCloser(strings.NewReader(answer))}}
				service := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}
				if account.Type == AccountTypeOAuth {
					service.tokenProvider = &GeminiTokenProvider{tokenCache: &fakeGeminiTokenCache{token: "t"}}
				}
				result, err := send(service, c, []byte(body))
				require.NoError(t, err)
				require.Equal(t, 99, result.Usage.OutputTokens)
				return recorder.Body.String()
			}

			t.Run(name+"/Claude client/stream "+stream, func(t *testing.T) {
				got := forward(t, `{"model":"gemini-4-neon","max_tokens":100,"stream":`+stream+`,"thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`,
					func(s *GeminiMessagesCompatService, c *gin.Context, body []byte) (*ForwardResult, error) {
						return s.Forward(context.Background(), c, account, body)
					})
				require.Equal(t, []string{"thinking: Let me think.", "text: The answer is 42.", `tool_use: save {"n":42}`}, claudeBlocks(t, got))
			})
			t.Run(name+"/Chat client/stream "+stream, func(t *testing.T) {
				got := forward(t, `{"model":"gemini-4-neon","stream":`+stream+`,"messages":[{"role":"user","content":"hi"}]}`,
					func(s *GeminiMessagesCompatService, c *gin.Context, body []byte) (*ForwardResult, error) {
						return s.ForwardAsChatCompletions(context.Background(), c, account, body)
					})
				var reasoning, content, call string
				for _, data := range answerObjects(got) {
					for _, message := range []gjson.Result{gjson.Get(data, "choices.0.delta"), gjson.Get(data, "choices.0.message")} {
						reasoning += message.Get("reasoning_content").String()
						content += message.Get("content").String()
						call += message.Get("tool_calls.0.function.name").String() + message.Get("tool_calls.0.function.arguments").String()
					}
				}
				require.Equal(t, "Let me think.", reasoning)
				require.Equal(t, "The answer is 42.", content)
				require.Equal(t, `save{"n":42}`, call)
			})
		}
	}
}

// answerObjects returns the JSON objects of an answer, streamed or not.
func answerObjects(answer string) []string {
	if !strings.Contains(answer, "data: ") {
		return []string{answer}
	}
	var objects []string
	for line := range strings.Lines(answer) {
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok && data != "[DONE]" {
			objects = append(objects, data)
		}
	}
	return objects
}

// claudeBlocks reads the content of a Messages answer the way an SDK does. It fails if a
// streamed block starts before the last one ended.
func claudeBlocks(t *testing.T, answer string) []string {
	t.Helper()
	show := func(block gjson.Result, streamed string) string {
		kind := block.Get("type").String()
		text := block.Get(kind).String() + streamed
		if kind == "tool_use" {
			if streamed == "" {
				streamed = block.Get("input").Raw
			}
			text = block.Get("name").String() + " " + streamed
		}
		return kind + ": " + text
	}
	var blocks []string
	if !strings.Contains(answer, "data: ") {
		gjson.Get(answer, "content").ForEach(func(_, block gjson.Result) bool {
			blocks = append(blocks, show(block, ""))
			return true
		})
		return blocks
	}
	var open gjson.Result
	var streamed string
	for _, data := range answerObjects(answer) {
		event := gjson.Parse(data)
		switch event.Get("type").String() {
		case "content_block_start":
			require.False(t, open.Exists(), "a block started inside another one")
			require.Equal(t, int64(len(blocks)), event.Get("index").Int())
			open, streamed = event.Get("content_block"), ""
		case "content_block_delta":
			require.True(t, open.Exists())
			streamed += event.Get("delta.text").String() + event.Get("delta.thinking").String() + event.Get("delta.partial_json").String()
		case "content_block_stop":
			blocks = append(blocks, show(open, streamed))
			open = gjson.Result{}
		}
	}
	require.False(t, open.Exists())
	return blocks
}
