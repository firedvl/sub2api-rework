package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Claude Code lists the pages of a search for the model, which then names them.
func TestClaudeClientsSeeTheSourcesOfASearch(t *testing.T) {
	const (
		leo = `{"type":"web_search_result","url":"https://zoo.example/leo?a=1","title":"zoo.example","encrypted_content":""}`
		cat = `{"type":"web_search_result","url":"https://cats.example/","title":"cats.example","encrypted_content":""}`
	)
	for name, test := range map[string]struct{ action, query, results string }{
		"search":              {`{"type":"search","query":"Leo","sources":[{"type":"url","url":"https://zoo.example/leo?a=1"},{"type":"url","url":"https://cats.example/"},{"type":"url","url":"https://cats.example/"}]}`, "Leo", `[` + leo + `,` + cat + `]`},
		"several queries":     {`{"type":"search","queries":["Leo","Leo food"],"sources":[{"type":"url","url":"https://cats.example/"}]}`, "Leo, Leo food", `[` + cat + `]`},
		"opened page":         {`{"type":"open_page","url":"https://zoo.example/leo?a=1"}`, "", `[` + leo + `]`},
		"no sources":          {`{"type":"search","query":"Leo"}`, "Leo", `[]`},
		"sources without URL": {`{"type":"search","query":"Leo","sources":[{"type":"api","name":"oai-weather"},{"url":"not a page"}]}`, "Leo", `[]`},
		"no action":           {`null`, "", `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			item := `{"type":"web_search_call","id":"ws_1","status":"completed","action":` + test.action + `}`
			check := func(blocks []AnthropicContentBlock) {
				t.Helper()
				require.Len(t, blocks, 2)
				require.JSONEq(t, `{"query":"`+test.query+`"}`, string(blocks[0].Input))
				require.Equal(t, blocks[0].ID, blocks[1].ToolUseID)
				require.JSONEq(t, test.results, string(blocks[1].Content))
			}

			var response ResponsesResponse
			require.NoError(t, json.Unmarshal([]byte(`{"id":"resp_1","status":"completed","output":[`+item+`]}`), &response))
			check(ResponsesToAnthropic(&response, "gpt-5.4").Content)

			var event ResponsesStreamEvent
			require.NoError(t, json.Unmarshal([]byte(`{"type":"response.output_item.done","output_index":0,"item":`+item+`}`), &event))
			var streamed []AnthropicContentBlock
			for _, sent := range ResponsesEventToAnthropicEvents(&event, NewResponsesEventToAnthropicState()) {
				if sent.ContentBlock != nil {
					streamed = append(streamed, *sent.ContentBlock)
				}
			}
			check(streamed)
		})
	}
}

func TestSourcesAreOnlyAskedForWithASearch(t *testing.T) {
	const sources = "web_search_call.action.sources"
	request := &AnthropicRequest{Model: "gpt-5.4", Messages: []AnthropicMessage{{Role: "user", Content: json.RawMessage(`"Hi"`)}}, Tools: []AnthropicTool{{Name: "look_up"}}}

	sent, err := AnthropicToResponses(request)
	require.NoError(t, err)
	require.NotContains(t, sent.Include, sources)

	request.Tools = append(request.Tools, AnthropicTool{Type: "web_search_20250305", Name: "web_search"})
	sent, err = AnthropicToResponses(request)
	require.NoError(t, err)
	require.Contains(t, sent.Include, sources)
}
