//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	geminiHello = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":7}}`

	claudeHello = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":7}}`

	claudeHelloStart = "event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n" +
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}` + "\n\n"

	claudeHelloEnd = "event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n" +
		"event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}` + "\n\n" +
		"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"
)

// googleOrRelay answers in the format of the address that was asked and refuses a
// request in another format, as the real services do.
type googleOrRelay struct {
	service.HTTPUpstream
	refusal string // answers every request with this error
	breaks  bool   // a relay's stream ends after its first words

	url, body string
}

func (u *googleOrRelay) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.url, u.body = req.URL.String(), string(sent)

	var answer, question string
	var streamed bool
	switch {
	case strings.Contains(u.url, "v1internal"):
		streamed, question, answer = true, "request.contents.0.parts.0.text", `data: {"response":`+geminiHello+"}\n\n"
	case strings.Contains(u.url, ":streamGenerateContent"):
		streamed, question, answer = true, "contents.0.parts.0.text", "data: "+geminiHello+"\n\n"
	case strings.Contains(u.url, ":generateContent"):
		question, answer = "contents.0.parts.0.text", geminiHello
	case gjson.Get(u.body, "stream").Bool():
		streamed, question, answer = true, "messages.0.content", claudeHelloStart+claudeHelloEnd
	default:
		question, answer = "messages.0.content", claudeHello
	}

	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}}
	switch {
	case u.refusal != "":
		response.StatusCode, answer = http.StatusBadRequest, u.refusal
	case !gjson.Get(u.body, question).Exists():
		response.StatusCode, answer = http.StatusBadRequest, `{"error":{"code":400,"message":"Unknown name \"messages\": Cannot find field.","status":"INVALID_ARGUMENT"}}`
	case streamed:
		response.Header.Set("Content-Type", "text/event-stream")
	}
	response.Body = io.NopCloser(strings.NewReader(answer))
	if u.breaks {
		response.Body = io.NopCloser(io.MultiReader(strings.NewReader(claudeHelloStart), failingReader{}))
	}
	return response, nil
}

func (u *googleOrRelay) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// A Gemini group may also hold Antigravity accounts (mixed scheduling).
func geminiGroupAccounts() map[string]service.Account {
	mixed := map[string]any{"mixed_scheduling": true}
	relay := map[string]any{"api_key": "sk-test", "base_url": "https://relay.example"}
	return map[string]service.Account{
		"Gemini": {Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "k"}},
		"Antigravity": {Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth, Extra: mixed, Credentials: map[string]any{
			"access_token": "t", "project_id": "p", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
		}},
		"Antigravity relay":           {Platform: service.PlatformAntigravity, Type: service.AccountTypeAPIKey, Extra: mixed, Credentials: relay},
		"Antigravity relay, imported": {Platform: service.PlatformAntigravity, Type: service.AccountTypeUpstream, Extra: mixed, Credentials: relay},
	}
}

func TestClaudeClientsReachEveryAccountOfAGeminiGroup(t *testing.T) {
	for name, account := range geminiGroupAccounts() {
		for _, stream := range []string{"true", "false"} {
			t.Run(name+"/stream="+stream, func(t *testing.T) {
				upstream := &googleOrRelay{}

				rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages",
					`{"model":"gemini-3.1-pro-high","max_tokens":100,"stream":`+stream+`,"system":"Be brief.","messages":[{"role":"user","content":"What does Leo eat?"}]}`, upstream, account)

				require.Contains(t, upstream.body, "What does Leo eat?")
				require.Contains(t, upstream.body, "Be brief.")
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				if stream == "false" {
					require.Equal(t, "Hello", gjson.Get(rec.Body.String(), `content.#(type=="text").text`).Str, rec.Body.String())
					return
				}
				seen, reported := readAsSDK(t, "/v1/messages", rec.Body.String())
				require.Empty(t, reported)
				require.Contains(t, seen, "content_block_delta")
				require.Equal(t, "message_stop", seen[len(seen)-1])
			})
		}
	}
}

// Claude Code shortens a chat only if the error names the reason.
func TestClaudeCodeLearnsThatAChatIsTooLongForAnAntigravityAccount(t *testing.T) {
	upstream := &googleOrRelay{refusal: `{"error":{"code":400,"message":"Prompt is too long","status":"INVALID_ARGUMENT"}}`}

	rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages",
		`{"model":"gemini-3.1-pro-high","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`, upstream, geminiGroupAccounts()["Antigravity"])

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "invalid_request_error", gjson.Get(rec.Body.String(), "error.type").Str, rec.Body.String())
	require.Contains(t, strings.ToLower(gjson.Get(rec.Body.String(), "error.message").Str), "prompt is too long")
}

func TestTokensOfABrokenRelayAnswerAreRecordedInAGeminiGroup(t *testing.T) {
	usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 1)}

	rec := testGroup{platform: service.PlatformGemini, usage: usage}.serve(t, "/v1/messages",
		`{"model":"gemini-3.1-pro-high","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, &googleOrRelay{breaks: true}, geminiGroupAccounts()["Antigravity relay"])

	_, reported := readAsSDK(t, "/v1/messages", rec.Body.String())
	require.NotEmpty(t, reported)
	select {
	case row := <-usage.created:
		require.Equal(t, 10, row.InputTokens)
	case <-time.After(2 * time.Second):
		t.Fatal("the tokens were lost")
	}
}

// A channel can give a model another name for a whole group. Claude clients of a
// Gemini group got the model they asked for instead, unlike all other clients.
func TestClaudeClientsOfAGeminiGroupGetTheModelOfTheChannel(t *testing.T) {
	const operatorsChoice = "gemini-3-flash"
	for name, account := range geminiGroupAccounts() {
		t.Run(name, func(t *testing.T) {
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 1)}
			channels := service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
				channels: []service.Channel{{ID: 74, Status: service.StatusActive, GroupIDs: []int64{70},
					ModelMapping: map[string]map[string]string{service.PlatformGemini: {"gemini-3.1-pro-high": operatorsChoice}}}},
				groupPlatforms: map[int64]string{70: service.PlatformGemini},
			}, nil, nil, nil, nil)
			upstream := &googleOrRelay{}

			rec := testGroup{service.PlatformGemini, usage, channels}.serve(t, "/v1/messages",
				`{"model":"gemini-3.1-pro-high","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`, upstream, account)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, upstream.url+gjson.Get(upstream.body, "model").Str, operatorsChoice)
			require.Equal(t, "gemini-3.1-pro-high", (<-usage.created).RequestedModel)
		})
	}
}
