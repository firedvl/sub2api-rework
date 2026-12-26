//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// reasoningProvider answers like OpenAI and xAI. It refuses encrypted reasoning that it did
// not make, reasoning without a summary, and reasoning that leads to nothing.
type reasoningProvider struct {
	service.HTTPUpstream
	made     string   // the start of its own encrypted reasoning
	output   []string // the items of its answer
	requests []gjson.Result
}

func (u *reasoningProvider) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.requests = append(u.requests, gjson.ParseBytes(sent))
	refuse := func(message, code string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"message":"` + message + `","type":"invalid_request_error","code":"` + code + `"}}`))}, nil
	}
	input := gjson.GetBytes(sent, "input").Array()
	for i, item := range input {
		switch {
		case item.Get("type").Str != "reasoning":
		case !strings.HasPrefix(item.Get("encrypted_content").Str, u.made):
			return refuse("The encrypted content could not be verified.", "invalid_encrypted_content")
		case !item.Get("summary").IsArray():
			return refuse("Missing required parameter: 'input[1].summary'.", "missing_required_parameter")
		case i+1 == len(input) || input[i+1].Get("role").Str == "user":
			return refuse("Item of type 'reasoning' was provided without its required following item.", "")
		}
	}

	var stream strings.Builder
	event := func(kind, fields string) {
		_, _ = fmt.Fprintf(&stream, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, fields)
	}
	event("response.created", `"response":{"id":"resp_1","status":"in_progress","output":[]}`)
	for i, item := range u.output {
		event("response.output_item.added", fmt.Sprintf(`"output_index":%d,"item":%s`, i, item))
		if text := gjson.Get(item, "content.0.text"); text.Exists() {
			event("response.output_text.delta", fmt.Sprintf(`"output_index":%d,"content_index":0,"delta":%s`, i, text.Raw))
		}
		if arguments := gjson.Get(item, "arguments"); arguments.Exists() {
			event("response.function_call_arguments.delta", fmt.Sprintf(`"output_index":%d,"delta":%s`, i, arguments.Raw))
		}
		event("response.output_item.done", fmt.Sprintf(`"output_index":%d,"item":%s`, i, item))
	}
	event("response.completed", `"response":{"id":"resp_1","status":"completed","output":[`+strings.Join(u.output, ",")+`],"usage":{"input_tokens":10,"output_tokens":7,"total_tokens":17}}`)
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream.String()))}, nil
}

func (u *reasoningProvider) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// chat returns what the provider reads of the chat, without the gateway's own instructions.
func (u *reasoningProvider) chat() (items []string) {
	for _, item := range u.requests[len(u.requests)-1].Get("input").Array() {
		if item.Get("role").Str != "developer" {
			text := item.Get("content").Str + item.Get("content.0.text").Str // Grok gets a plain text
			items = append(items, item.Get("type").Str+" "+item.Get("encrypted_content").Str+text+item.Get("arguments").Str+item.Get("output").Str)
		}
	}
	return items
}

func reasoningAccounts() map[string]*reasoningProvider {
	return map[string]*reasoningProvider{"ChatGPT": {made: "gAAAA"}, "OpenAI API key": {made: "gAAAA"}, "Grok": {made: "xai-"}}
}

func reasoningAccount(name string, id int64) service.Account {
	account := responsesAPIAccount()
	switch name {
	case "ChatGPT":
		account = service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
			Credentials: map[string]any{"access_token": "token", "chatgpt_account_id": "account"}}
	case "Grok":
		account = apiKeyAccount(service.PlatformGrok, map[string]any{"model_mapping": map[string]any{"gpt-5.6": "grok-5"}}, nil)
	}
	account.ID = id
	return account
}

const leoAsksGPT = `{"model":"gpt-5.6","max_tokens":100,"stream":true,"thinking":{"type":"adaptive"},
	"tools":[{"name":"look_up","input_schema":{"type":"object","properties":{"animal":{"type":"string"}}}}],
	"messages":[{"role":"user","content":"What does Leo eat?"}]}`

// GPT and Grok reason before each tool call. They go on with it if the next request has it.
func TestReasoningGoesOnAfterAToolCall(t *testing.T) {
	for name, provider := range reasoningAccounts() {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, stream %t", name, stream), func(t *testing.T) {
				provider := &reasoningProvider{made: provider.made, output: []string{
					`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"` + provider.made + `one"}`,
					`{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"One moment."}]}`,
					`{"type":"reasoning","id":"rs_2","summary":[{"type":"summary_text","text":"I look it up."}],"encrypted_content":"` + provider.made + `two"}`,
					`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"look_up","arguments":"{\"animal\":\"Leo\"}","status":"completed"}`,
				}}
				request := strings.Replace(leoAsksGPT, `"stream":true`, fmt.Sprintf(`"stream":%t`, stream), 1)
				first := serveOpenAIAccounts(t, "/v1/messages", request, []service.Account{reasoningAccount(name, 1)}, provider, nil)
				require.Equal(t, http.StatusOK, first.Code, first.Body.String())
				request = claudeCodeTurn(t, request, claudeContent(t, first.Body.String()))

				second := serveOpenAIAccounts(t, "/v1/messages", request, []service.Account{reasoningAccount(name, 1)}, provider, nil)
				require.Equal(t, http.StatusOK, second.Code, second.Body.String())
				require.Equal(t, []string{
					"message What does Leo eat?", "reasoning " + provider.made + "one", "message One moment.",
					"reasoning " + provider.made + "two", `function_call {"animal":"Leo"}`, "function_call_output fish",
				}, provider.chat())

				// Another account cannot read it.
				third := serveOpenAIAccounts(t, "/v1/messages", request, []service.Account{reasoningAccount(name, 2)}, provider, nil)
				require.Equal(t, http.StatusOK, third.Code, third.Body.String())
				require.Equal(t, []string{"message What does Leo eat?", "message One moment.", `function_call {"animal":"Leo"}`, "function_call_output fish"}, provider.chat())
				require.Len(t, provider.requests, 3)
			})
		}
	}
}

// A chat can begin with another model, or with an older version of the gateway.
func TestReasoningOfAnotherProviderIsLeftOut(t *testing.T) {
	for name, provider := range reasoningAccounts() {
		for other, signature := range map[string]string{
			"Claude": "ErUBCkYIBxgC", "GPT": "gAAAAother", "Grok": "xai-other", "Gemini": "gemini-call:1:c2ln",
			"nothing": "responses-reasoning:1:" + provider.made + "late",
		} {
			t.Run(name+" after "+other, func(t *testing.T) {
				provider := &reasoningProvider{made: provider.made, output: []string{`{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Fish."}]}`}}
				thinking := map[string]any{"type": "thinking", "thinking": "Hm.", "signature": signature}
				content := []map[string]any{thinking, {"type": "tool_use", "id": "toolu_1", "name": "look_up", "input": map[string]any{"animal": "Leo"}}}
				if other == "nothing" { // its own reasoning, but the answer broke off there
					content[0], content[1] = content[1], content[0]
				}
				answer := serveOpenAIAccounts(t, "/v1/messages", claudeCodeTurn(t, leoAsksGPT, content), []service.Account{reasoningAccount(name, 1)}, provider, nil)
				require.Equal(t, http.StatusOK, answer.Code, answer.Body.String())
				require.Equal(t, []string{"message What does Leo eat?", `function_call {"animal":"Leo"}`, "function_call_output fish"}, provider.chat())
				require.Len(t, provider.requests, 1)
			})
		}
	}
}

// Claude refuses thinking that it did not sign.
func TestReasoningOfGPTDoesNotReachClaude(t *testing.T) {
	provider := &reasoningProvider{made: "gAAAA", output: []string{
		`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAAone"}`,
		`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"look_up","arguments":"{\"animal\":\"Leo\"}","status":"completed"}`,
	}}
	first := serveOpenAIAccounts(t, "/v1/messages", leoAsksGPT, []service.Account{reasoningAccount("ChatGPT", 1)}, provider, nil)
	request := strings.Replace(claudeCodeTurn(t, leoAsksGPT, claudeContent(t, first.Body.String())), "gpt-5.6", "claude-sonnet-5-6", 1)
	require.Contains(t, request, "gAAAAone")

	sent := sentToProvider(t, "/v1/messages", request, service.Account{Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"}})
	require.NotContains(t, sent.Raw, "gAAAAone")
	require.Contains(t, sent.Raw, "call_1")
}

// A relay can change the account behind it, and then refuses the reasoning of the old one.
func TestRefusedReasoningIsSentOnce(t *testing.T) {
	relay := &reasoningProvider{made: "gAAAA", output: []string{
		`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAAold"}`,
		`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"look_up","arguments":"{\"animal\":\"Leo\"}","status":"completed"}`,
	}}
	gateway := openAIRoutes(t, []service.Account{reasoningAccount("OpenAI API key", 1)}, relay, nil)
	first := send(gateway, "/v1/messages", leoAsksGPT)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())

	relay.made, relay.output[0] = "gAAAAnew", strings.Replace(relay.output[0], "gAAAAold", "gAAAAnew", 1)
	request := claudeCodeTurn(t, leoAsksGPT, claudeContent(t, first.Body.String()))
	second := send(gateway, "/v1/messages", request)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	require.Len(t, relay.requests, 3, "once with the reasoning and once without")
	require.NotContains(t, relay.chat(), "reasoning gAAAAold")

	third := send(gateway, "/v1/messages", claudeCodeTurn(t, request, claudeContent(t, second.Body.String())))
	require.Equal(t, http.StatusOK, third.Code, third.Body.String())
	require.Len(t, relay.requests, 4, "the gateway remembers what was refused")
	require.Contains(t, relay.chat(), "reasoning gAAAAnew")
}
