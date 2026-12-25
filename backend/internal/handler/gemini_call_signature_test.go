//go:build unit

package handler

import (
	"encoding/json"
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

const noSignature = "skip_thought_signature_validator"

// googleParts answers with these parts, each in a chunk of its own when streaming.
type googleParts struct {
	service.HTTPUpstream
	parts   []string
	refuses string // a signature that Google does not accept
	bodies  []string
}

func (u *googleParts) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.bodies = append(u.bodies, string(body))
	if u.refuses != "" && strings.Contains(string(body), u.refuses) {
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"code":400,"message":"Corrupted thought signature.","status":"INVALID_ARGUMENT"}}`))}, nil
	}

	chunk := func(parts, finish string) string {
		return `{"candidates":[{"content":{"role":"model","parts":[` + parts + `]}` + finish + `}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":7}}`
	}
	const finish = `,"finishReason":"STOP"`
	contentType, answer := "application/json", chunk(strings.Join(u.parts, ","), finish)
	antigravity := strings.Contains(req.URL.Path, "v1internal")
	if antigravity || strings.Contains(req.URL.Path, ":streamGenerateContent") {
		contentType, answer = "text/event-stream", ""
		for i, part := range u.parts {
			data := chunk(part, "")
			if i == len(u.parts)-1 {
				data = chunk(part, finish)
			}
			if antigravity {
				data = `{"response":` + data + `}`
			}
			answer += "data: " + data + "\r\n\r\n"
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(answer))}, nil
}

func (u *googleParts) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// callSignatures returns the signatures of all tool calls in the last request.
func (u *googleParts) callSignatures() []string {
	var signatures []string
	body := gjson.Parse(u.bodies[len(u.bodies)-1])
	if wrapped := body.Get("request"); wrapped.Exists() {
		body = wrapped
	}
	for _, content := range body.Get("contents").Array() {
		for _, part := range content.Get("parts").Array() {
			if part.Get("functionCall").Exists() {
				signatures = append(signatures, part.Get("thoughtSignature").Str)
			}
		}
	}
	return signatures
}

// claudeContent puts the content blocks of an answer together as Anthropic's SDK does.
func claudeContent(t *testing.T, answer string) []map[string]any {
	t.Helper()
	var message struct{ Content []map[string]any }
	if json.Unmarshal([]byte(answer), &message) == nil {
		return message.Content
	}
	var blocks []map[string]any
	inputs := map[int]string{}
	open := -1
	for _, line := range strings.Split(answer, "\n") {
		event := gjson.Parse(strings.TrimPrefix(line, "data: "))
		index := int(event.Get("index").Int())
		switch event.Get("type").Str {
		case "content_block_start":
			require.Equal(t, -1, open, "a block starts inside another")
			require.Equal(t, len(blocks), index)
			blocks, open = append(blocks, event.Get("content_block").Value().(map[string]any)), index
		case "content_block_delta":
			require.Equal(t, open, index)
			delta := event.Get("delta")
			switch delta.Get("type").Str {
			case "text_delta":
				blocks[index]["text"] = fmt.Sprint(blocks[index]["text"], delta.Get("text").Str)
			case "thinking_delta":
				blocks[index]["thinking"] = fmt.Sprint(blocks[index]["thinking"], delta.Get("thinking").Str)
			case "signature_delta":
				require.Empty(t, blocks[index]["signature"], "a block has one signature")
				blocks[index]["signature"] = delta.Get("signature").Str
			case "input_json_delta":
				inputs[index] += delta.Get("partial_json").Str
			}
		case "content_block_stop":
			require.Equal(t, open, index)
			open = -1
		}
	}
	for index, input := range inputs {
		blocks[index]["input"] = gjson.Parse(input).Value()
	}
	return blocks
}

func types(blocks []map[string]any) (types []string) {
	for _, block := range blocks {
		types = append(types, block["type"].(string))
	}
	return types
}

// claudeCodeTurn is the next request after an answer. Claude Code sends thinking blocks
// back unchanged, but only these four fields of a tool call.
func claudeCodeTurn(t *testing.T, first string, answer []map[string]any) string {
	t.Helper()
	var results []any
	for i, block := range answer {
		if block["type"] == "tool_use" {
			answer[i] = map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": block["input"]}
			results = append(results, map[string]any{"type": "tool_result", "tool_use_id": block["id"], "content": "fish"})
		}
	}
	var request map[string]any
	require.NoError(t, json.Unmarshal([]byte(first), &request))
	request["messages"] = append(request["messages"].([]any),
		map[string]any{"role": "assistant", "content": answer}, map[string]any{"role": "user", "content": results})
	next, err := json.Marshal(request)
	require.NoError(t, err)
	return string(next)
}

func geminiCall(name, signature string) string {
	if signature != "" {
		signature = `,"thoughtSignature":"` + signature + `"`
	}
	return `{"functionCall":{"name":"` + name + `","args":{"animal":"Leo"}}` + signature + `}`
}

const (
	geminiThought = `{"text":"I look it up.","thought":true}`
	geminiText    = `{"text":"One moment."}`

	leoRequest = `{"model":"gemini-3-flash","max_tokens":100,"thinking":{"type":"adaptive"},
		"tools":[{"name":"look_up","input_schema":{"type":"object","properties":{"animal":{"type":"string"}}}},{"name":"ask","input_schema":{"type":"object","properties":{"animal":{"type":"string"}}}}],
		"messages":[{"role":"user","content":"What does Leo eat?"}]`
)

// Google continues its reasoning after a tool call with the signature of that call.
// Claude Code drops every extra field of a call, so the thinking block before it has to
// carry the signature.
func TestClaudeCodeKeepsTheReasoningOfGemini(t *testing.T) {
	for name, test := range map[string]struct {
		parts      []string
		blocks     []string
		signatures []string
	}{
		"after a thought":   {[]string{geminiThought, geminiCall("look_up", "sigA")}, []string{"thinking", "tool_use"}, []string{"sigA"}},
		"after a text":      {[]string{geminiThought, geminiText, geminiCall("look_up", "sigA")}, []string{"thinking", "text", "thinking", "tool_use"}, []string{"sigA"}},
		"without a thought": {[]string{geminiCall("look_up", "sigA")}, []string{"thinking", "tool_use"}, []string{"sigA"}},
		"parallel calls":    {[]string{geminiThought, geminiCall("look_up", "sigA"), geminiCall("ask", "")}, []string{"thinking", "tool_use", "tool_use"}, []string{"sigA", noSignature}},
		"two signed calls":  {[]string{geminiCall("look_up", "sigA"), geminiCall("ask", "sigB")}, []string{"thinking", "tool_use", "thinking", "tool_use"}, []string{"sigA", "sigB"}},
	} {
		for _, kind := range []string{"Gemini", "Antigravity"} {
			for _, stream := range []string{"true", "false"} {
				t.Run(kind+"/stream="+stream+"/"+name, func(t *testing.T) {
					upstream := &googleParts{parts: test.parts}
					send := func(request string) string {
						rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages", request, upstream, geminiGroupAccounts()[kind])
						require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
						return rec.Body.String()
					}
					first := leoRequest + `,"stream":` + stream + `}`

					answer := claudeContent(t, send(first))
					require.Equal(t, test.blocks, types(answer))
					send(claudeCodeTurn(t, first, answer))

					require.Equal(t, test.signatures, upstream.callSignatures())
				})
			}
		}
	}
}

// A client that did not turn thinking on gets no thinking blocks.
func TestClientsWithoutThinkingGetNoSignatures(t *testing.T) {
	for _, kind := range []string{"Gemini", "Antigravity"} {
		for _, stream := range []string{"true", "false"} {
			t.Run(kind+"/stream="+stream, func(t *testing.T) {
				request := strings.Replace(leoRequest, `"thinking":{"type":"adaptive"},`, "", 1) + `,"stream":` + stream + `}`

				rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages", request, &googleParts{parts: []string{geminiCall("look_up", "sigA")}}, geminiGroupAccounts()[kind])

				require.Equal(t, []string{"tool_use"}, types(claudeContent(t, rec.Body.String())), rec.Body.String())
			})
		}
	}
}

// Google may refuse a signature, for example after the account got another key. One more
// request without it answers the client, and the model still thinks.
func TestRefusedCallSignatureIsReplaced(t *testing.T) {
	for _, kind := range []string{"Gemini", "Antigravity"} {
		t.Run(kind, func(t *testing.T) {
			upstream := &googleParts{parts: []string{geminiThought, geminiCall("look_up", "sigA")}}
			send := func(request string) string {
				rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages", request, upstream, geminiGroupAccounts()[kind])
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				return rec.Body.String()
			}
			first := leoRequest + `}`
			next := claudeCodeTurn(t, first, claudeContent(t, send(first)))
			upstream.refuses, upstream.bodies = "sigA", nil

			send(next)

			require.Len(t, upstream.bodies, 2)
			require.Equal(t, []string{noSignature}, upstream.callSignatures())
			for _, body := range upstream.bodies {
				require.Contains(t, body, `"includeThoughts":true`)
			}
		})
	}
}

// Claude refuses thinking that it did not sign. A chat may have begun with another model.
func TestClaudeAccountsOnlySeeTheirOwnThinking(t *testing.T) {
	first := leoRequest + `}`
	rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1/messages", first, &googleParts{parts: []string{geminiThought, geminiText, geminiCall("look_up", "sigA")}}, geminiGroupAccounts()["Gemini"])
	next := claudeCodeTurn(t, first, claudeContent(t, rec.Body.String()))
	require.Contains(t, next, "sigA")
	for kind, account := range map[string]service.Account{
		"API key": {Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "k"}},
		"Bedrock": {Type: service.AccountTypeBedrock, Credentials: map[string]any{"auth_mode": "apikey", "api_key": "k", "aws_region": "us-east-1", "model_mapping": map[string]any{
			"claude-sonnet-4-6": "us.anthropic.claude-sonnet-4-6", "claude-opus-5-5": "us.anthropic.claude-opus-5-5"}}},
	} {
		for _, model := range []string{"claude-sonnet-4-6", "claude-opus-5-5"} {
			t.Run(kind+"/"+model, func(t *testing.T) {
				account.Platform = service.PlatformAnthropic
				upstream := &googleOrRelay{}

				rec := serveClaudeHandler(t, "/v1/messages", strings.Replace(next, "gemini-3-flash", model, 1), upstream, account)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Contains(t, upstream.body, "look_up")
				require.NotContains(t, upstream.body, `"type":"thinking"`)
			})
		}
	}
}
