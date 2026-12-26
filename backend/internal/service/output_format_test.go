//go:build unit

package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// The reason comes first on purpose. A model that has to answer first gives a worse one.
const (
	verdictSchema = `{"type":"object","properties":{"why":{"type":"string"},"answer":{"type":"string","enum":["yes","no"]}},"required":["why","answer"],"additionalProperties":false}`

	claudeWantsJSON = `{"model":"MODEL","max_tokens":1000,"system":"Be brief.","output_config":{"format":{"type":"json_schema","schema":` + verdictSchema + `}},"messages":[{"role":"user","content":"Is Leo a cat?"}]}`
	chatWantsJSON   = `{"model":"MODEL","max_tokens":1000,"response_format":{"type":"json_schema","json_schema":{"name":"verdict","strict":true,"schema":` + verdictSchema + `}},"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Is Leo a cat?"}]}`
	codexWantsJSON  = `{"model":"MODEL","max_output_tokens":1000,"text":{"format":{"type":"json_schema","name":"verdict","strict":true,"schema":` + verdictSchema + `}},"instructions":"Be brief.","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Is Leo a cat?"}]}]}`
)

// A program that asks for JSON breaks if it gets prose. The provider has to know the
// format, in its own words or as an instruction.
func TestEveryProviderKnowsTheFormatOfTheAnswer(t *testing.T) {
	ctx := context.Background()
	openAI := func(account *Account, chat bool) func(string, HTTPUpstream) {
		return func(body string, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", []byte(body))
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			if chat {
				_, _ = svc.ForwardAsChatCompletions(ctx, c, account, []byte(body), "", "")
				return
			}
			_, _ = svc.ForwardAsAnthropic(ctx, c, account, []byte(body), "", "")
		}
	}
	claude := func(account *Account, chat bool) func(string, HTTPUpstream) {
		return func(body string, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/responses", []byte(body))
			svc := newMinimalGatewayService()
			svc.httpUpstream = upstream
			if chat {
				_, _ = svc.ForwardAsChatCompletions(ctx, c, account, []byte(body), nil)
				return
			}
			_, _ = svc.ForwardAsResponses(ctx, c, account, []byte(body), nil)
		}
	}
	antigravityService := func(upstream HTTPUpstream) *AntigravityGatewayService {
		return newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream)
	}
	signIn := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "t", "chatgpt_account_id": "a"}}
	openAIKey := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}, Extra: map[string]any{"openai_responses_mode": "force_responses"}}
	grok := &Account{ID: 1, Platform: PlatformGrok, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}
	chatOnly := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k", "base_url": "https://api.example.com/v1"}, Extra: map[string]any{"openai_responses_mode": "force_chat_completions"}}
	claudeKey := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "k"}}
	bedrock := bedrockTestAccount("key", nil)
	gemini := &GeminiMessagesCompatService{cfg: &config.Config{}}

	const (
		openAIFormat = "text.format"
		claudeFormat = "output_config.format"
		geminiFormat = "generationConfig.responseJsonSchema"
		words        = "" // an instruction
	)
	for name, test := range map[string]struct {
		request, model string
		send           func(string, HTTPUpstream)
		want           string
	}{
		"Claude client, ChatGPT sign-in": {claudeWantsJSON, "gpt-5.4", openAI(signIn, false), openAIFormat},
		"Claude client, OpenAI key":      {claudeWantsJSON, "gpt-5.4", openAI(openAIKey, false), openAIFormat},
		"Claude client, Grok":            {claudeWantsJSON, "grok-4.6", openAI(grok, false), openAIFormat},
		"Claude client, chat only":       {claudeWantsJSON, "deepseek-chat", openAI(chatOnly, false), words},
		"Claude client, Gemini": {claudeWantsJSON, "gemini-3.1-pro-preview", func(body string, upstream HTTPUpstream) {
			gemini.httpUpstream = upstream
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", []byte(body))
			_, _ = gemini.Forward(ctx, c, geminiSignalTestAccount(), []byte(body))
		}, geminiFormat},
		"Claude client, Antigravity": {claudeWantsJSON, "gemini-3.1-pro-high", func(body string, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", []byte(body))
			_, _ = antigravityService(upstream).Forward(ctx, c, newAntigravityCompatAccount(AccountTypeOAuth), []byte(body), false)
		}, words},
		"Chat client, Claude key":    {chatWantsJSON, "claude-opus-5-6", claude(claudeKey, true), claudeFormat},
		"Codex, Claude key":          {codexWantsJSON, "claude-opus-5-6", claude(claudeKey, false), claudeFormat},
		"Codex, an old Claude model": {codexWantsJSON, "claude-opus-4-1", claude(claudeKey, false), words},
		"Chat client, Bedrock":       {chatWantsJSON, "claude-sonnet-4-6", claude(bedrock, true), claudeFormat},
		"Codex, Bedrock":             {codexWantsJSON, "claude-sonnet-4-6", claude(bedrock, false), claudeFormat},
		"Codex, a Claude look-alike": {codexWantsJSON, "kimi-k3", claude(claudeKey, false), words},
		"Chat client, Gemini": {chatWantsJSON, "gemini-3.1-pro-preview", func(body string, upstream HTTPUpstream) {
			gemini.httpUpstream = upstream
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", []byte(body))
			_, _ = gemini.ForwardAsChatCompletions(ctx, c, geminiSignalTestAccount(), []byte(body))
		}, geminiFormat},
		"Chat client, Antigravity, Gemini": {chatWantsJSON, "gemini-3.1-pro-high", func(body string, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", []byte(body))
			_, _ = antigravityService(upstream).ForwardAsChatCompletions(ctx, c, newAntigravityCompatAccount(AccountTypeOAuth), []byte(body), nil)
		}, words},
		"Codex, Antigravity, Claude": {codexWantsJSON, "claude-opus-4-6-thinking", func(body string, upstream HTTPUpstream) {
			c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/responses", []byte(body))
			_, _ = antigravityService(upstream).ForwardAsResponses(ctx, c, newAntigravityCompatAccount(AccountTypeOAuth), []byte(body), nil)
		}, words},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &partsUpstream{}

			test.send(strings.Replace(test.request, "MODEL", test.model, 1), upstream)

			require.NotEmpty(t, upstream.body)
			sent := gjson.ParseBytes(upstream.body)
			require.Contains(t, sent.Raw, "Be brief.")
			if test.want == words {
				require.Contains(t, sent.Raw, "Write your final answer as JSON only")
				require.Contains(t, sent.Raw, `\"why\":`)
				require.False(t, sent.Get("output_config.format").Exists())
				return
			}
			require.NotContains(t, sent.Raw, "Write your final answer as JSON only")
			format := sent.Get(test.want)
			require.True(t, format.Exists(), sent.Raw)
			schema := format.Get("schema")
			if test.want == geminiFormat {
				schema = format
				require.Equal(t, "application/json", sent.Get("generationConfig.responseMimeType").Str)
				require.JSONEq(t, `["why","answer"]`, schema.Get("propertyOrdering").Raw)
			} else {
				require.Equal(t, "json_schema", format.Get("type").Str)
			}
			require.JSONEq(t, `["yes","no"]`, schema.Get("properties.answer.enum").Raw)
			if test.want == openAIFormat {
				require.True(t, format.Get("strict").Bool())
			}
		})
	}
}
