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
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Claude Code looks at a screenshot and a PDF and finds a tool. Then the client adds
// a tool, writes reminders and lowers the effort inside the chat.
const claudeCodeChatWithEveryPart = `{"model":"claude-opus-5-6","max_tokens":2000,"output_config":{"effort":"high"},
"tools":[
 {"name":"Read","description":"Reads a file","input_schema":{"type":"object","properties":{"file_path":{"type":"string"}}}},
 {"name":"ToolSearch","description":"Finds tools","input_schema":{"type":"object","properties":{"query":{"type":"string"}}}},
 {"name":"mcp__git__log","description":"Git log","input_schema":{"type":"object","properties":{}},"defer_loading":true},
 {"name":"mcp__git__blame","description":"Git blame","input_schema":{"type":"object","properties":{}},"defer_loading":true},
 {"type":"web_fetch_20260318","name":"web_fetch"}],
"messages":[
 {"role":"user","content":[{"type":"text","text":"Check the design"}]},
 {"role":"system","clear_at":"next_user_message","content":"EXPIRED REMINDER"},
 {"role":"assistant","content":[
  {"type":"thinking","thinking":"SECRET THOUGHT","signature":"EoYBclaude"},
  {"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/work/screen.png"}},
  {"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"/work/spec.pdf"}},
  {"type":"tool_use","id":"toolu_3","name":"ToolSearch","input":{"query":"git"}}]},
 {"role":"user","content":[
  {"type":"tool_result","tool_use_id":"toolu_2","content":[{"type":"text","text":"PDF file read: /work/spec.pdf"},{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"UERG"}}]},
  {"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"UE5H"}}]},
  {"type":"tool_result","tool_use_id":"toolu_3","content":[{"type":"tool_reference","tool_name":"mcp__git__log"}]},
  {"type":"text","text":"Tool loaded."}]},
 {"role":"system","content":[{"type":"text","text":"The task list is empty."},{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"mcp__new__run","description":"Runs","input_schema":{"type":"object","properties":{}}}}}]},
 {"role":"system","content":[],"output_config":{"effort":"low"}}]}`

type partsUpstream struct{ body []byte }

func (u *partsUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	u.body = body
	header, answer := "application/json", ""
	switch {
	case strings.Contains(req.URL.Path, "/chat/completions"):
		answer = `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	case strings.Contains(req.URL.Path, "/responses"):
		return openAICompatSSECompletedResponse("resp_1", "gpt-5.6"), err
	default:
		answer = `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`
		if strings.Contains(req.URL.Path, "v1internal") {
			header, answer = "text/event-stream", `data: {"response":`+answer+"}\n\n"
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {header}}, Body: io.NopCloser(strings.NewReader(answer))}, err
}

func (u *partsUpstream) DoWithTLS(req *http.Request, proxy string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, accountID, concurrency)
}

// chatAsSeen writes a request in any provider's format as one line per part.
func chatAsSeen(body []byte) (lines, tools []string) {
	add := func(role, text string) { lines = append(lines, role+": "+text) }
	if request := gjson.GetBytes(body, "request"); request.Exists() {
		body = []byte(request.Raw) // Antigravity
	}
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool { // Responses
		switch item.Get("type").Str {
		case "function_call":
			add("call", item.Get("name").Str)
		case "function_call_output":
			add("result", item.Get("output").String())
		case "message":
			item.Get("content").ForEach(func(_, part gjson.Result) bool {
				if strings.Contains(part.Get("text").Str, "todo-guard") {
					return true // the gateway's own advice for GPT
				}
				add(item.Get("role").Str, part.Get("text").Str+part.Get("image_url").Str+part.Get("filename").Str+part.Get("file_data").Str)
				return true
			})
		}
		return true
	})
	gjson.GetBytes(body, "messages").ForEach(func(_, message gjson.Result) bool { // Chat
		role := strings.Replace(message.Get("role").Str, "tool", "result", 1)
		if content := message.Get("content"); content.IsArray() {
			content.ForEach(func(_, part gjson.Result) bool {
				add(role, part.Get("text").Str+part.Get("image_url.url").Str)
				return true
			})
		} else if content.Str != "" {
			add(role, content.Str)
		}
		message.Get("tool_calls.#.function.name").ForEach(func(_, name gjson.Result) bool {
			add("call", name.Str)
			return true
		})
		return true
	})
	contents := gjson.GetBytes(body, "contents")
	contents.ForEach(func(_, content gjson.Result) bool { // Gemini
		add(content.Get("role").Str, "")
		content.Get("parts").ForEach(func(_, part gjson.Result) bool {
			data := func(p gjson.Result) string { return p.Get("inlineData.mimeType").Str + p.Get("inlineData.data").Str }
			if call := part.Get("functionCall.name"); call.Exists() {
				add("call", call.Str)
			} else if result := part.Get("functionResponse"); result.Exists() {
				text := result.Get("response.content").Str + result.Get("response.result").Str
				result.Get("parts").ForEach(func(_, p gjson.Result) bool { text += data(p); return true })
				add("result", text)
			} else {
				add("part", part.Get("text").Str+data(part))
			}
			return true
		})
		return true
	})
	for _, path := range []string{"tools.#.name", "tools.#.function.name", "tools.#.functionDeclarations.#.name"} {
		gjson.GetBytes(body, path+"|@flatten").ForEach(func(_, name gjson.Result) bool {
			tools = append(tools, name.Str)
			return true
		})
	}
	return lines, tools
}

func TestEveryPartOfAClaudeCodeChatReachesTheModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		found  = "Tools loaded and ready to use: mcp__git__log"
		png    = "data:image/png;base64,UE5H"
		pdf    = "document.pdfdata:application/pdf;base64,UERG"
		noPDF  = "PDF file read: /work/spec.pdf\n\n[PDF is not shown: this model cannot read PDF files here. Use its text, or pictures of its pages, instead.]"
		remind = "<system-reminder>\nThe task list is empty.\n</system-reminder>"
	)
	responses := []string{"user: Check the design", "call: Read", "call: Read", "call: ToolSearch",
		"result: PDF file read: /work/spec.pdf", "result: (see attachment)", "result: " + found,
		"user: Tool loaded.", "user: " + pdf, "user: " + png, "developer: The task list is empty."}
	openAIAccount := func(platform, accountType string, credentials map[string]any, extra map[string]any) *Account {
		return &Account{ID: 1, Name: "test", Platform: platform, Type: accountType, Status: StatusActive, Concurrency: 1, Credentials: credentials, Extra: extra}
	}

	for name, test := range map[string]struct {
		account *Account
		model   string
		seen    []string
		effort  string
	}{
		"OpenAI": {
			account: rawGPT56ResponsesAPIKeyAccount("gpt-5.6", "gpt-5.6"), model: "gpt-5.6",
			seen: responses, effort: "reasoning.effort",
		},
		"ChatGPT sign-in": {
			account: openAIAccount(PlatformOpenAI, AccountTypeOAuth, map[string]any{"access_token": "t", "chatgpt_account_id": "a"}, nil), model: "gpt-5.6",
			seen: responses, effort: "reasoning.effort",
		},
		"Grok": {
			account: openAIAccount(PlatformGrok, AccountTypeAPIKey, map[string]any{"api_key": "k"}, nil), model: "grok-4.6",
			seen: []string{"user: Check the design", "call: Read", "call: Read", "call: ToolSearch",
				"result: " + noPDF, "result: (see attachment)", "result: " + found,
				"user: Tool loaded.", "user: " + png, "developer: The task list is empty."},
			effort: "reasoning.effort",
		},
		"chat only": {
			account: openAIAccount(PlatformOpenAI, AccountTypeAPIKey, map[string]any{"api_key": "k", "base_url": "https://chat.example.com"},
				map[string]any{"openai_responses_mode": "force_chat_completions"}), model: "some-model",
			seen: []string{"user: Check the design", "call: Read", "call: Read", "call: ToolSearch",
				"result: (see attachment)", "result: " + noPDF, "result: " + found,
				"user: Tool loaded.", "user: " + png, "user: " + remind},
			effort: "reasoning_effort",
		},
		"Gemini 3": {
			account: openAIAccount(PlatformGemini, AccountTypeAPIKey, map[string]any{"api_key": "k"}, nil), model: "gemini-3.5-flash",
			seen: []string{"user: ", "part: Check the design", "model: ", "call: Read", "call: Read", "call: ToolSearch",
				"user: ", "result: (see attachment)image/pngUE5H", "result: PDF file read: /work/spec.pdf", "result: " + found,
				"part: Tool loaded.", "part: application/pdfUERG", "user: ", "part: " + remind},
		},
		"Gemini 2.5": {
			account: openAIAccount(PlatformGemini, AccountTypeAPIKey, map[string]any{"api_key": "k"}, nil), model: "gemini-2.5-pro",
			seen: []string{"user: ", "part: Check the design", "model: ", "call: Read", "call: Read", "call: ToolSearch",
				"user: ", "result: (see attachment)", "result: PDF file read: /work/spec.pdf", "result: " + found,
				"part: Tool loaded.", "part: application/pdfUERG", "part: image/pngUE5H", "user: ", "part: " + remind},
		},
		"Antigravity": {
			account: newAntigravityCompatAccount(AccountTypeOAuth), model: "gemini-3.1-pro-high",
			seen: []string{"user: ", "part: Check the design", "model: ", "part: SECRET THOUGHT", "call: Read", "call: Read", "call: ToolSearch",
				"user: ", "result: PDF file read: /work/spec.pdf", "result: (see attachment)", "result: " + found,
				"part: Tool loaded.", "part: application/pdfUERG", "part: image/pngUE5H", "user: ", "part: " + remind},
		},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &partsUpstream{}
			body := []byte(strings.Replace(claudeCodeChatWithEveryPart, "claude-opus-5-6", test.model, 1))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))

			var err error
			switch test.account.Platform {
			case PlatformGemini:
				_, err = (&GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}).Forward(context.Background(), c, test.account, body)
			case PlatformAntigravity:
				_, err = newAntigravityCompatService(config.GatewayConfig{}, upstream).Forward(context.Background(), c, test.account, body, false)
			default:
				_, err = (&OpenAIGatewayService{httpUpstream: upstream, cfg: rawChatCompletionsTestConfig()}).ForwardAsAnthropic(context.Background(), c, test.account, body, "", "")
			}
			require.NoError(t, err)

			seen, tools := chatAsSeen(upstream.body)
			require.Equal(t, test.seen, seen)
			require.Equal(t, []string{"Read", "ToolSearch", "mcp__git__log", "mcp__new__run"}, tools)
			if test.effort != "" {
				require.Equal(t, "low", gjson.GetBytes(upstream.body, test.effort).String())
			}
		})
	}
}

// The line differs from chat to chat and stands at the very start. Behind it no provider
// can reuse the tools and the system prompt that it read for another chat.
func TestClaudeCodesBillingLineStaysOut(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const line = "x-anthropic-billing-header: cc_version=2.1.358.a1b; cc_entrypoint=cli;"
	forms := map[string]string{
		"blocks":     `[{"type":"text","text":"` + line + `"},{"type":"text","text":"You are Claude Code."},{"type":"text","text":"House rules."}]`,
		"one block":  `[{"type":"text","text":"` + line + `\nYou are Claude Code.\nHouse rules."}]`,
		"one string": `"` + line + `\r\nYou are Claude Code.\nHouse rules."`,
	}
	accounts := map[string]*Account{
		"OpenAI": rawGPT56ResponsesAPIKeyAccount("gpt-5.6", "gpt-5.6"),
		"chat only": {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1,
			Credentials: map[string]any{"api_key": "k", "base_url": "https://chat.example.com"}, Extra: map[string]any{"openai_responses_mode": "force_chat_completions"}},
		"Gemini":      {ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}},
		"Antigravity": newAntigravityCompatAccount(AccountTypeOAuth),
	}
	for name, account := range accounts {
		for form, system := range forms {
			t.Run(name+"/"+form, func(t *testing.T) {
				model := map[string]string{PlatformOpenAI: "gpt-5.6", PlatformGemini: "gemini-3.8-flash", PlatformAntigravity: "gemini-3.1-pro-high"}[account.Platform]
				body := []byte(`{"model":"` + model + `","max_tokens":100,"system":` + system + `,"messages":[{"role":"user","content":"hi"}]}`)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
				upstream := &partsUpstream{}

				var err error
				switch account.Platform {
				case PlatformGemini:
					_, err = (&GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}).Forward(context.Background(), c, account, body)
				case PlatformAntigravity:
					_, err = newAntigravityCompatService(config.GatewayConfig{}, upstream).Forward(context.Background(), c, account, body, false)
				default:
					_, err = (&OpenAIGatewayService{httpUpstream: upstream, cfg: rawChatCompletionsTestConfig()}).ForwardAsAnthropic(context.Background(), c, account, body, "", "")
				}
				require.NoError(t, err)
				require.NotContains(t, string(upstream.body), "x-anthropic-billing-header")
				require.Contains(t, string(upstream.body), "House rules.")
			})
		}
	}
}
