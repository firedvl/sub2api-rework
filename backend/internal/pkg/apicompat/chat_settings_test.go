package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// What a Chat client may ask for and Claude has under another name.
func TestChatSettingsReachClaude(t *testing.T) {
	const (
		tools = `"tools":[{"type":"function","function":{"name":"a","parameters":{"type":"object","properties":{}}}},{"type":"function","function":{"name":"b","parameters":{"type":"object","properties":{}}}},{"type":"web_search"}]`
	)
	for name, test := range map[string]struct {
		settings string
		stops    []string
		choice   string
		tools    []string
	}{
		"nothing":                 {tools, nil, ``, []string{"a", "b", "web_search"}},
		"one stop text":           {`"stop":"END"`, []string{"END"}, ``, nil},
		"several stop texts":      {`"stop":["END","\n\n","STOP"]`, []string{"END", "STOP"}, ``, nil}, // Claude refuses blank ones
		"only blank stop texts":   {`"stop":["\n"]`, nil, ``, nil},
		"no stop text":            {`"stop":null`, nil, ``, nil},
		"one tool call at a time": {tools + `,"parallel_tool_calls":false`, nil, `{"type":"auto","disable_parallel_tool_use":true}`, []string{"a", "b", "web_search"}},
		"one forced call":         {tools + `,"parallel_tool_calls":false,"tool_choice":"required"`, nil, `{"type":"any","disable_parallel_tool_use":true}`, []string{"a", "b", "web_search"}},
		"no tools, no parallel":   {`"parallel_tool_calls":false`, nil, ``, nil},
		"no tool may be called":   {tools + `,"parallel_tool_calls":false,"tool_choice":"none"`, nil, `{"type":"none"}`, []string{"a", "b", "web_search"}},
		"only some tools":         {tools + `,` + `"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"auto","tools":[{"type":"function","function":{"name":"b"}}]}}`, nil, `{"type":"auto"}`, []string{"b"}},
		"one of some tools":       {tools + `,` + `"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"type":"function","function":{"name":"b"}},{"type":"web_search"}]}}`, nil, `{"type":"any"}`, []string{"b", "web_search"}},
		"a search":                {tools + `,"tool_choice":{"type":"web_search"}`, nil, `{"type":"tool","name":"web_search"}`, []string{"a", "b", "web_search"}},
	} {
		t.Run(name, func(t *testing.T) {
			var chat ChatCompletionsRequest
			require.NoError(t, json.Unmarshal([]byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"Hi"}],`+test.settings+`}`), &chat))
			responses, err := ChatCompletionsToResponses(&chat)
			require.NoError(t, err)

			sent, err := ResponsesToAnthropicRequest(responses)

			require.NoError(t, err)
			require.Equal(t, test.stops, sent.StopSeqs)
			if test.choice == "" {
				require.Empty(t, sent.ToolChoice)
			} else {
				require.JSONEq(t, test.choice, string(sent.ToolChoice))
			}
			var names []string
			for _, tool := range sent.Tools {
				names = append(names, tool.Name)
			}
			require.Equal(t, test.tools, names)
		})
	}
}

// The other direction: Claude clients say it inside tool_choice.
func TestOneToolCallAtATimeReachesOpenAI(t *testing.T) {
	request := &AnthropicRequest{
		Model: "gpt-5.4", Messages: []AnthropicMessage{{Role: "user", Content: json.RawMessage(`"Hi"`)}}, Tools: []AnthropicTool{{Name: "a"}},
		ToolChoice: json.RawMessage(`{"type":"auto","disable_parallel_tool_use":true}`),
	}

	responses, err := AnthropicToResponses(request)
	require.NoError(t, err)
	require.False(t, *responses.ParallelToolCalls)

	chat, err := AnthropicToChatCompletionsRequest(request)
	require.NoError(t, err)
	require.False(t, *chat.ParallelToolCalls)
}
