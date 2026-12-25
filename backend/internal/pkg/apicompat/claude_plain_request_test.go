package apicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPlainClaudeRequest(t *testing.T) {
	everything := ProviderReads{PDF: true, URLs: true, SystemMessages: true}
	user := func(blocks string) string { return `{"messages":[{"role":"user","content":[` + blocks + `]}]}` }
	result := func(blocks string) string {
		return user(`{"type":"tool_result","tool_use_id":"t","content":[` + blocks + `]}`)
	}
	text := func(s string) string {
		quoted, err := json.Marshal(s)
		require.NoError(t, err)
		return `{"type":"text","text":` + string(quoted) + `}`
	}
	const (
		pdf   = `{"type":"document","title":"Q3 \"final\"","source":{"type":"base64","media_type":"application/pdf","data":"UERG"}}`
		image = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"UE5H"}}`
	)

	for name, test := range map[string]struct {
		reads    ProviderReads
		in, want string
	}{
		"found tools": {
			in:   result(`{"type":"tool_reference","tool_name":"a"},{"type":"tool_reference","tool_name":"b"},` + text("done")),
			want: result(text("Tools loaded and ready to use: a, b") + "," + text("done")),
		},
		"search result": {
			in:   result(`{"type":"search_result","title":"Docs","source":"https://x.example/a","content":[{"type":"text","text":"one"},{"type":"text","text":"two"}],"citations":{"enabled":true}}`),
			want: result(text("<search_result title=\"Docs\" source=\"https://x.example/a\">\none\ntwo\n</search_result>")),
		},
		"text document": {
			in:   user(`{"type":"document","title":"Notes","context":"from May","source":{"type":"text","media_type":"text/plain","data":"Line \"1\""}}`),
			want: user(text("<document title=\"Notes\" context=\"from May\">\nLine \"1\"\n</document>")),
		},
		"document made of blocks": {
			in:   user(`{"type":"document","source":{"type":"content","content":[{"type":"text","text":"chunk"},` + image + `]}}`),
			want: user(text("<document>") + `,{"type":"text","text":"chunk"},` + image + "," + text("</document>")),
		},
		"PDF that the provider reads": {reads: everything, in: user(pdf), want: user(pdf)},
		"PDF with context": {
			reads: everything,
			in:    user(`{"type":"document","context":"draft","source":{"type":"base64","media_type":"application/pdf","data":"UERG"}}`),
			want:  user(text(`<document context="draft">`) + `,{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"UERG"}},` + text("</document>")),
		},
		"PDF that the provider cannot read": {
			in:   user(pdf),
			want: user(text(`[PDF "Q3 'final'" is not shown: this model cannot read PDF files here. Use its text, or pictures of its pages, instead.]`)),
		},
		"addresses that the provider opens": {
			reads: everything,
			in:    user(`{"type":"image","source":{"type":"url","url":"https://x.example/a.png"}},{"type":"document","source":{"type":"url","url":"https://x.example/a.pdf"}}`),
			want:  user(`{"type":"image","source":{"type":"url","url":"https://x.example/a.png"}},{"type":"document","source":{"type":"url","url":"https://x.example/a.pdf"}}`),
		},
		"addresses that the provider cannot open": {
			reads: ProviderReads{PDF: true},
			in:    user(`{"type":"image","source":{"type":"url","url":"https://x.example/a.png"}},{"type":"document","source":{"type":"url","url":"https://x.example/a.pdf"}}`),
			want: user(text("[Picture at https://x.example/a.png is not shown: this model cannot open it from here.]") + "," +
				text("[PDF at https://x.example/a.pdf is not shown: this model cannot open it from here.]")),
		},
		"files stored at Anthropic": {
			reads: everything,
			in:    user(`{"type":"document","source":{"type":"file","file_id":"file_1"}}`),
			want:  user(text("[File file_1 is not shown: it is stored at Anthropic, and this model cannot open it.]")),
		},
		"tool result with a picture only": {in: result(image), want: result(text("(see attachment)") + "," + image)},
		"system message between the turns": {
			in:   `{"messages":[{"role":"user","content":"a"},{"role":"system","content":[{"type":"text","text":"b"},{"type":"text","text":"c"}]},{"role":"assistant","content":"d"}]}`,
			want: `{"messages":[{"role":"user","content":"a"},{"role":"user","content":"<system-reminder>\nb\n\nc\n</system-reminder>"},{"role":"assistant","content":"d"}]}`,
		},
		"system message that the provider knows": {
			reads: everything,
			in:    `{"messages":[{"role":"user","content":"a"},{"role":"system","content":"b"}]}`,
			want:  `{"messages":[{"role":"user","content":"a"},{"role":"system","content":"b"}]}`,
		},
		"system message without content": {
			reads: everything,
			in:    `{"messages":[{"role":"user","content":"a"},{"role":"system","content":[]},{"role":"system","content":""}]}`,
			want:  `{"messages":[{"role":"user","content":"a"}]}`,
		},
		"expired and current reminders": {
			reads: everything,
			in: `{"messages":[{"role":"user","content":"a"},{"role":"system","clear_at":"next_user_message","content":"old"},{"role":"assistant","content":"b"},` +
				`{"role":"user","content":"c"},{"role":"system","clear_at":"next_user_message","content":"new"}]}`,
			want: `{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},` +
				`{"role":"user","content":"c"},{"role":"system","clear_at":"next_user_message","content":"new"}]}`,
		},
		"hidden tools stay hidden until they are found": {
			in:   `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"tool_reference","tool_name":"b"}]}]}],"tools":[{"name":"a"},{"name":"b","defer_loading":true},{"name":"c","defer_loading":true}]}`,
			want: `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[` + text("Tools loaded and ready to use: b") + `]}]}],"tools":[{"name":"a"},{"name":"b"}]}`,
		},
		"hidden tools that only Anthropic's search finds": {
			in:   `{"messages":[{"role":"user","content":"x"}],"tools":[{"type":"tool_search_tool_regex_20251119","name":"tool_search_tool_regex"},{"name":"b","defer_loading":true}]}`,
			want: `{"messages":[{"role":"user","content":"x"}],"tools":[{"name":"b"}]}`,
		},
		"tools that the chat changes": {
			reads: everything,
			in: `{"messages":[{"role":"user","content":"x"},{"role":"system","content":[` +
				`{"type":"tool_removal","tool":{"type":"tool_reference","name":"a"}},` +
				`{"type":"tool_addition","tool":{"type":"tool_reference","name":"b"}},` +
				`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"c","description":"new"}}},` +
				`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"d"}}}]}],` +
				`"tools":[{"name":"a"},{"name":"b","defer_loading":true},{"name":"c","description":"old"}]}`,
			want: `{"messages":[{"role":"user","content":"x"}],"tools":[{"name":"b"},{"name":"c","description":"new"},{"name":"d"}]}`,
		},
		"tool that comes back": {
			reads: everything,
			in: `{"messages":[{"role":"user","content":"x"},{"role":"system","content":[{"type":"tool_removal","tool":{"name":"a"}}]},{"role":"assistant","content":"y"},` +
				`{"role":"user","content":"z"},{"role":"system","content":[{"type":"tool_addition","tool":"a"}]}],"tools":[{"name":"a"}]}`,
			want: `{"messages":[{"role":"user","content":"x"},{"role":"assistant","content":"y"},{"role":"user","content":"z"}],"tools":[{"name":"a"}]}`,
		},
		"tools that run at Anthropic": {
			in:   `{"messages":[],"tool_choice":{"type":"tool","name":"web_fetch"},"tools":[{"name":"a"},{"type":"web_search_20260318","name":"web_search"},{"type":"web_fetch_20260318","name":"web_fetch"},{"type":"code_execution_20260521","name":"code_execution"},{"type":"mcp_toolset","mcp_server_name":"m"}]}`,
			want: `{"messages":[],"tools":[{"name":"a"},{"type":"web_search_20260318","name":"web_search"}]}`,
		},
		"nothing but tools that run at Anthropic": {
			in:   `{"messages":[],"tool_choice":{"type":"auto"},"tools":[{"type":"web_fetch_20260318","name":"web_fetch"}]}`,
			want: `{"messages":[]}`,
		},
		"forced tool that exists": {
			in:   `{"messages":[],"tool_choice":{"type":"tool","name":"a"},"tools":[{"name":"a"}]}`,
			want: `{"messages":[],"tool_choice":{"type":"tool","name":"a"},"tools":[{"name":"a"}]}`,
		},
		"effort after new input": {
			reads: everything,
			in:    `{"output_config":{"effort":"high"},"messages":[{"role":"user","content":"x"},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`,
			want:  `{"output_config":{"effort":"low"},"messages":[{"role":"user","content":"x"}]}`,
		},
		"effort for the next input": {
			reads: everything,
			in:    `{"messages":[{"role":"user","content":"x"},{"role":"assistant","content":"y"},{"role":"system","content":[],"output_config":{"effort":"max"}},{"role":"user","content":[{"type":"text","text":"z"}]}]}`,
			want:  `{"messages":[{"role":"user","content":"x"},{"role":"assistant","content":"y"},{"role":"user","content":[{"type":"text","text":"z"}]}],"output_config":{"effort":"max"}}`,
		},
		"effort during a task waits for new input": {
			reads: everything,
			in:    `{"output_config":{"effort":"high"},"messages":[{"role":"user","content":"x"},{"role":"assistant","content":"y"},{"role":"user","content":[{"type":"tool_result","content":"r"}]},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`,
			want:  `{"output_config":{"effort":"high"},"messages":[{"role":"user","content":"x"},{"role":"assistant","content":"y"},{"role":"user","content":[{"type":"tool_result","content":"r"}]}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := PlainClaudeRequest([]byte(test.in), test.reads)
			require.JSONEq(t, test.want, string(got))
			require.Equal(t, string(got), string(PlainClaudeRequest(got, test.reads)), "a second pass must not change anything")
		})
	}
}

// Most requests have nothing to rewrite. They must keep every byte: key order and long
// numbers in tool calls matter for prompt caching.
func TestPlainClaudeRequestLeavesPlainRequestsAlone(t *testing.T) {
	body := []byte(` { "messages": [ {"role":"user","content":"hi"},
		{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"a","input":{"z":1.0,"a":12345678901234567890}}]},
		{"content":[{"type":"tool_result","tool_use_id":"t","content":"ok"},{"type":"text","text":"tool_reference"}],"role":"user"} ],
		"tools":[{"name":"a","input_schema":{}}], "unknown": 1 }`)
	require.Equal(t, string(body), string(PlainClaudeRequest(body, ProviderReads{})))

	for _, invalid := range []string{``, `{}`, `{"messages":"x"}`, `{"messages":[1,null,"x",{"role":"system"}]}`, `not json`} {
		require.NotPanics(t, func() { PlainClaudeRequest([]byte(invalid), ProviderReads{}) }, invalid)
	}

	mixed := PlainClaudeRequest([]byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","input":{"z":1.0,"a":12345678901234567890}}]},{"role":"system","content":"x"}]}`), ProviderReads{})
	require.Contains(t, string(mixed), `{"z":1.0,"a":12345678901234567890}`)
}

func TestPDFFileName(t *testing.T) {
	for title, want := range map[string]string{"": "document.pdf", "Report": "Report.pdf", "a/b.PDF": "b.PDF", " / ": "document.pdf"} {
		require.Equal(t, want, pdfFileName(title), title)
	}
}

func BenchmarkPlainClaudeRequest(b *testing.B) {
	output := strings.Repeat(`line of output with \"quotes\"\n`, 200)
	var chat []string
	for range 300 {
		chat = append(chat, `{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"ls"}}]}`,
			`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"`+output+`"}]}]}`)
	}
	plain := []byte(`{"model":"m","messages":[` + strings.Join(chat, ",") + `],"tools":[{"name":"Bash"}]}`)
	chat[1] = `{"role":"user","content":[{"type":"tool_result","content":[{"type":"tool_reference","tool_name":"Bash"}]}]}`
	changed := []byte(`{"model":"m","messages":[` + strings.Join(chat, ",") + `],"tools":[{"name":"Bash"}]}`)
	require.True(b, gjson.ValidBytes(changed))
	for name, body := range map[string][]byte{"plain": plain, "changed": changed} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				PlainClaudeRequest(body, ProviderReads{})
			}
		})
	}
	b.Run("reading it as a request", func(b *testing.B) {
		b.SetBytes(int64(len(plain)))
		for b.Loop() {
			var request AnthropicRequest
			if json.Unmarshal(plain, &request) != nil {
				b.Fatal("invalid request")
			}
			if _, err := AnthropicToResponses(&request); err != nil {
				b.Fatal(err)
			}
		}
	})
}
