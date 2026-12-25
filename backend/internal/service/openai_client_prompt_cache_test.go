//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func promptCacheSettings(t *testing.T, on bool) *SettingService {
	t.Helper()
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	t.Cleanup(func() { gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{}) })
	return NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
		SettingKeyRewriteMessageCacheControl: fmt.Sprint(on),
	}}, &config.Config{})
}

// agentRequest is a coding agent's request after some rounds of parallel tool calls.
func agentRequest(chat bool, model string, rounds int) []byte {
	var history []string
	for round := 0; round < rounds; round++ {
		var calls, results []string
		for i := 0; i <= round%3; i++ {
			id := fmt.Sprintf("call_%d_%d", round, i)
			if chat {
				calls = append(calls, `{"id":"`+id+`","type":"function","function":{"name":"shell","arguments":"{}"}}`)
				results = append(results, `{"role":"tool","tool_call_id":"`+id+`","content":"output of `+id+`"}`)
			} else {
				calls = append(calls, `{"type":"function_call","call_id":"`+id+`","name":"shell","arguments":"{}"}`)
				results = append(results, `{"type":"function_call_output","call_id":"`+id+`","output":"output of `+id+`"}`)
			}
		}
		if chat {
			calls = []string{`{"role":"assistant","content":null,"tool_calls":[` + strings.Join(calls, ",") + `]}`}
		}
		history = append(history, append(calls, results...)...)
	}
	comma := ""
	if rounds > 0 {
		comma = ","
	}
	if chat {
		return []byte(`{"model":"` + model + `","messages":[{"role":"system","content":"Work carefully."},{"role":"user","content":"Fix the bug."}` + comma + strings.Join(history, ",") + `],
			"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{}}}},{"type":"function","function":{"name":"shell","parameters":{"type":"object","properties":{}}}}]}`)
	}
	return []byte(`{"model":"` + model + `","instructions":"Work carefully.","input":[{"role":"user","content":"Fix the bug."}` + comma + strings.Join(history, ",") + `],
		"tools":[{"type":"function","name":"read","parameters":{"type":"object","properties":{}}},{"type":"function","name":"shell","parameters":{"type":"object","properties":{}}}]}`)
}

// markedPrefixes returns what each mark of a Claude request covers: everything up to and
// including the marked block, in the order tools, system, messages.
func markedPrefixes(t *testing.T, body []byte) (kinds, prefixes []string) {
	t.Helper()
	var prefix strings.Builder
	add := func(kind string, block gjson.Result) {
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(block.Raw), &fields))
		delete(fields, "cache_control")
		plain, err := json.Marshal(fields)
		require.NoError(t, err)
		prefix.WriteString(kind + string(plain) + "\n")
		if block.Get("cache_control").Exists() {
			require.Equal(t, "ephemeral", block.Get("cache_control.type").String())
			kinds, prefixes = append(kinds, kind), append(prefixes, prefix.String())
		}
	}
	text := func(content gjson.Result) []gjson.Result {
		if content.IsArray() {
			return content.Array()
		}
		return []gjson.Result{gjson.Parse(`{"type":"text","text":` + content.Raw + `}`)}
	}
	for _, tool := range gjson.GetBytes(body, "tools").Array() {
		add("tool", tool)
	}
	if system := gjson.GetBytes(body, "system"); system.Exists() {
		for _, block := range text(system) {
			add("system", block)
		}
	}
	for _, message := range gjson.GetBytes(body, "messages").Array() {
		for _, block := range text(message.Get("content")) {
			add(message.Get("role").String()+" "+block.Get("type").String(), block)
		}
	}
	return kinds, prefixes
}

// sendAsOpenAIClient returns the request that reaches the provider.
func sendAsOpenAIClient(t *testing.T, account *Account, settings *SettingService, chat bool, body []byte) []byte {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	upstream := &anthropicHTTPUpstreamRecorder{resp: nativeAnthropicStreamResponse()}
	if account.IsBedrock() {
		upstream.resp = bedrockStreamOf(append(append([][]byte{}, bedrockAnswerStart...), bedrockAnswerEnd...)...)
	}
	var err error
	if account.IsOpenAICompatible() {
		s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream, settingService: settings}
		if chat {
			_, err = s.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
		} else {
			_, err = s.Forward(context.Background(), c, account, body)
		}
	} else {
		s := &GatewayService{
			cfg: &config.Config{}, httpUpstream: upstream, settingService: settings,
			claudeTokenProvider: &ClaudeTokenProvider{tokenCache: &fakeGeminiTokenCache{token: "google-access-token"}},
		}
		if chat {
			_, err = s.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
		} else {
			_, err = s.ForwardAsResponses(context.Background(), c, account, body, nil)
		}
	}
	require.NoError(t, err)
	require.NotNil(t, upstream.lastReq)
	if len(upstream.lastBody) > 0 {
		return upstream.lastBody
	}
	sent, err := io.ReadAll(upstream.lastReq.Body)
	require.NoError(t, err)
	return sent
}

func claudeAccountKinds() map[string]*Account {
	return map[string]*Account{
		"API key":       {ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key"}},
		"sign-in":       {ID: 2, Platform: PlatformAnthropic, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "fixture-token"}},
		"Bedrock":       bedrockTestAccount("key", nil),
		"OpenCode Zen":  openCodeMappedTestAccount(),
		"Google Cloud":  {ID: 4, Platform: PlatformAnthropic, Type: AccountTypeServiceAccount, Credentials: map[string]any{"project_id": "example", "location": "global", "service_account_json": `{"client_email":"gateway@example.iam.gserviceaccount.com","private_key":"unused","project_id":"example"}`}},
		"sign-in token": {ID: 5, Platform: PlatformAnthropic, Type: AccountTypeSetupToken, Credentials: map[string]any{"access_token": "fixture-token"}},
	}
}

// Claude reads from its cache what an earlier request wrote at one of its marks. So every
// request has to mark the place where the one before ended.
func TestClaudeCachesConversationsOfOpenAIClients(t *testing.T) {
	const model = "claude-opus-4-8"
	for name, account := range claudeAccountKinds() {
		for _, chat := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s chat=%v", name, chat), func(t *testing.T) {
				settings := promptCacheSettings(t, true)
				var written string
				for rounds := 0; rounds < 6; rounds++ {
					sent := sendAsOpenAIClient(t, account, settings, chat, agentRequest(chat, model, rounds))
					kinds, prefixes := markedPrefixes(t, sent)

					require.LessOrEqual(t, len(kinds), maxCacheControlBlocks)
					require.Contains(t, kinds, "system")
					require.Contains(t, prefixes[len(prefixes)-1], "Work carefully.")
					if rounds > 0 {
						require.Contains(t, prefixes, written, "round %d cannot read what round %d cached", rounds, rounds-1)
						require.Equal(t, "user tool_result", kinds[len(kinds)-1])
					}
					written = prefixes[len(prefixes)-1]
				}
			})
		}
	}
}

// Another task with the same instructions finds them in the cache as well.
func TestClaudeCachesTheInstructionsOfOpenAIClients(t *testing.T) {
	for name, account := range claudeAccountKinds() {
		t.Run(name, func(t *testing.T) {
			sent := sendAsOpenAIClient(t, account, promptCacheSettings(t, true), false, agentRequest(false, "claude-opus-4-8", 4))
			_, prefixes := markedPrefixes(t, sent)
			require.Condition(t, func() bool {
				for _, prefix := range prefixes {
					if strings.Contains(prefix, "Work carefully.") && !strings.Contains(prefix, "Fix the bug.") {
						return true
					}
				}
				return false
			})
		})
	}
}

func TestPromptsAreOnlyMarkedWhenAskedAndForClaude(t *testing.T) {
	for name, account := range claudeAccountKinds() {
		for _, chat := range []bool{false, true} {
			t.Run(fmt.Sprintf("off, %s chat=%v", name, chat), func(t *testing.T) {
				kinds, _ := markedPrefixes(t, sendAsOpenAIClient(t, account, promptCacheSettings(t, false), chat, agentRequest(chat, "claude-opus-4-8", 3)))
				if account.IsOAuth() {
					// The gateway marks its own Claude Code prompt and the tools.
					require.Equal(t, []string{"tool", "system"}, kinds)
				} else {
					require.Empty(t, kinds)
				}
			})
		}
	}

	other := &Account{ID: 6, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://api.example.com/anthropic"}}
	kinds, _ := markedPrefixes(t, sendAsOpenAIClient(t, other, promptCacheSettings(t, true), true, agentRequest(true, "glm-5.3", 3)))
	require.Empty(t, kinds, "other vendors' models")
}

// Claude's cache belongs to one account, so the turns of a chat must not be spread.
func TestChatStaysOnOneAccountWhileTheGatewayCaches(t *testing.T) {
	const start = `{"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":[{"type":"text","text":"hello"}]}`
	turns := []string{
		start + `]}`,
		start + `,{"role":"assistant","content":"Hi!"},{"role":"user","content":"How are you?"}]}`,
		start + `,{"role":"assistant","content":"Hi!"},{"role":"user","content":"How are you?"},{"role":"assistant","content":"Well."},{"role":"user","content":"A joke"}]}`,
	}
	other := strings.Replace(turns[0], "hello", "good morning", 1)
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("on=%v", on), func(t *testing.T) {
			s := &GatewayService{settingService: promptCacheSettings(t, on)}
			hash := func(body string) string {
				parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(body)), "chat_completions")
				require.NoError(t, err)
				parsed.SessionContext = &SessionContext{ClientIP: "1.2.3.4", UserAgent: "test", APIKeyID: 1}
				return s.GenerateSessionHash(parsed)
			}
			first := hash(turns[0])
			require.NotEmpty(t, first)
			require.Equal(t, on, first == hash(turns[1]))
			require.Equal(t, on, first == hash(turns[2]))
			require.NotEqual(t, first, hash(other))
		})
	}
}
