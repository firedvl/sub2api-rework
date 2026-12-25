//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// responsesModel keeps track of what the model sees. OpenAI refuses to continue an
// answer that was sent with store=false. Relays may keep such answers or drop the field.
type responsesModel struct {
	keepsAnswers, dropsField bool

	requests int
	answers  map[string][]json.RawMessage
	sees     string
}

func (m *responsesModel) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	m.requests++
	var input []json.RawMessage
	if err := json.Unmarshal([]byte(gjson.GetBytes(body, "input").Raw), &input); err != nil {
		return nil, err
	}
	if id := gjson.GetBytes(body, "previous_response_id").String(); id != "" && !m.dropsField {
		before, known := m.answers[id]
		if !known {
			return &http.Response{
				StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"error":{"message":"Previous response with id '` + id + `' not found.","type":"invalid_request_error","param":"previous_response_id","code":"previous_response_not_found"}}`)),
			}, nil
		}
		input = append(append([]json.RawMessage{}, before...), input...)
	}
	id := fmt.Sprintf("resp_%d", m.requests)
	if m.keepsAnswers || gjson.GetBytes(body, "store").Bool() {
		m.answers[id] = input
	}
	seen, err := json.Marshal(input)
	m.sees = string(seen)
	return openAICompatSSECompletedResponse(id, "gpt-5.6"), err
}

func (m *responsesModel) DoWithTLS(req *http.Request, proxy string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return m.Do(req, proxy, accountID, concurrency)
}

// Claude Code sends the whole chat every time. GPT must see all of it and nothing else.
func TestClaudeCodeChatReachesGPTWhole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, model := range map[string]*responsesModel{
		"OpenAI":                     {},
		"relay that keeps answers":   {keepsAnswers: true},
		"relay that drops the field": {dropsField: true},
	} {
		t.Run(name, func(t *testing.T) {
			model.answers = map[string][]json.RawMessage{}
			gateway := &OpenAIGatewayService{httpUpstream: model, cfg: &config.Config{}}
			account := rawGPT56ResponsesAPIKeyAccount("gpt-5.6", "gpt-5.6")
			send := func(messages ...string) {
				t.Helper()
				// Subagents have the same session ID as the main chat.
				body := []byte(`{"model":"claude-opus-5-6","max_tokens":64000,"stream":true,` +
					`"metadata":{"user_id":"{\"device_id\":\"` + strings.Repeat("a", 64) + `\",\"account_uuid\":\"\",\"session_id\":\"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa\"}"},` +
					`"system":[{"type":"text","text":"You are Claude Code."}],"tools":[{"name":"Bash","input_schema":{"type":"object"}}],"messages":[` + strings.Join(messages, ",") + `]}`)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
				_, err := gateway.ForwardAsAnthropic(context.Background(), c, account, body, "", "gpt-5.6")
				require.NoError(t, err)
			}

			chat := []string{`{"role":"user","content":[{"type":"text","text":"TASK: migrate the database"}]}`}
			const steps = 30
			for step := 1; step <= steps; step++ {
				send(chat...)
				require.Contains(t, model.sees, "TASK: migrate the database", "step %d", step)
				require.Equal(t, step-1, strings.Count(model.sees, `"function_call_output"`), "step %d", step)
				id := fmt.Sprintf("toolu_%d", step)
				chat = append(chat,
					`{"role":"assistant","content":[{"type":"tool_use","id":"`+id+`","name":"Bash","input":{"command":"step"}}]}`,
					`{"role":"user","content":[{"type":"tool_result","tool_use_id":"`+id+`","content":"output"}]}`)
			}
			require.Equal(t, steps, model.requests, "every request is sent once")

			send(`{"role":"user","content":[{"type":"text","text":"SUBAGENT: find the config"}]}`)
			require.NotContains(t, model.sees, "TASK: migrate the database", "a subagent has its own chat")

			send(`{"role":"user","content":[{"type":"text","text":"SUMMARY of the chat so far"}]}`)
			require.NotContains(t, model.sees, "function_call_output", "/compact replaced the old messages")
		})
	}
}
