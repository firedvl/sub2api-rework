//go:build unit

package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// cacheMarks lists the marked parts of a request in the order Claude reads them.
func cacheMarks(t *testing.T, body []byte) []string {
	t.Helper()
	var marks []string
	add := func(path string, block gjson.Result) {
		if mark := block.Get("cache_control"); mark.Exists() {
			require.JSONEq(t, `{"type":"ephemeral"}`, mark.Raw)
			marks = append(marks, path)
		}
	}
	for i, tool := range gjson.GetBytes(body, "tools").Array() {
		add("tool "+string(rune('0'+i)), tool)
	}
	for _, block := range gjson.GetBytes(body, "system").Array() {
		add("system", block)
	}
	for i, message := range gjson.GetBytes(body, "messages").Array() {
		for _, block := range message.Get("content").Array() {
			add("message "+string(rune('0'+i))+" "+block.Get("type").String(), block)
		}
	}
	return marks
}

func TestMarkForCaching(t *testing.T) {
	const (
		tools    = `"tools":[{"name":"read","input_schema":{"type":"object"}},{"name":"shell","input_schema":{"type":"object"}}],`
		system   = `"system":"Be brief.",`
		question = `{"role":"user","content":"What does this do?"}`
		answer   = `{"role":"assistant","content":[{"type":"text","text":"It sorts."}]}`
		call     = `{"role":"assistant","content":[{"type":"thinking","thinking":"hm","signature":"s"},{"type":"tool_use","id":"t1","name":"shell","input":{}},{"type":"tool_use","id":"t2","name":"shell","input":{}}]}`
		result   = `{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"a"},{"type":"tool_result","tool_use_id":"t2","content":"b"}]}`
		thought  = `{"role":"assistant","content":[{"type":"text","text":"So far"},{"type":"thinking","thinking":"hm","signature":"s"},{"type":"redacted_thinking","data":"x"}]}`
	)
	for _, tt := range []struct {
		name, body string
		want       []string
	}{
		{"single question", system + `"messages":[` + question + `]`, []string{"system"}},
		{"single question with tools", tools + system + `"messages":[` + question + `]`, []string{"tool 1", "system", "message 0 text"}},
		{"first tool results", tools + system + `"messages":[` + question + `,` + call + `,` + result + `]`, []string{"tool 1", "system", "message 0 text", "message 2 tool_result"}},
		{"later tool results", tools + system + `"messages":[` + question + `,` + call + `,` + result + `,` + call + `,` + result + `]`, []string{"tool 1", "system", "message 2 tool_result", "message 4 tool_result"}},
		{"chat", `"messages":[` + question + `,` + answer + `,` + question + `]`, []string{"message 0 text", "message 2 text"}},
		{"answer to continue", `"messages":[` + question + `,` + answer + `]`, []string{"message 0 text", "message 1 text"}},
		{"thinking cannot be marked", `"messages":[` + question + `,` + thought + `]`, []string{"message 0 text", "message 1 text"}},
		{"nothing to mark", `"messages":[]`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"model":"claude-opus-5-6","max_tokens":1,` + tt.body + `}`
			var request AnthropicRequest
			require.NoError(t, json.Unmarshal([]byte(body), &request))
			before, err := json.Marshal(request)
			require.NoError(t, err)

			request.MarkForCaching()
			marked, err := json.Marshal(request)

			require.NoError(t, err)
			require.Equal(t, tt.want, cacheMarks(t, marked))
			require.Equal(t, contentOf(t, before), contentOf(t, marked), "only the marks may change")
		})
	}
}

// contentOf returns a request without its marks, with every text as a list of blocks.
func contentOf(t *testing.T, body []byte) AnthropicRequest {
	t.Helper()
	var request AnthropicRequest
	require.NoError(t, json.Unmarshal(body, &request))
	blocks := func(content json.RawMessage) json.RawMessage {
		list := parseContentBlocks(content)
		for i := range list {
			list[i].CacheControl = nil
		}
		out, err := json.Marshal(list)
		require.NoError(t, err)
		return out
	}
	for i := range request.Tools {
		request.Tools[i].CacheControl = nil
	}
	request.System = blocks(request.System)
	for i := range request.Messages {
		request.Messages[i].Content = blocks(request.Messages[i].Content)
	}
	return request
}
