package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIChatInputChecks(t *testing.T) {
	for _, tc := range []struct {
		name, body              string
		responses, tools, calls bool
	}{
		{"empty", "", false, false, false},
		{"lenient prefix", `prefix{"input":"hi"}`, true, false, false},
		{"null input", `{"input":null}`, true, false, false},
		{"messages win", `{"messages":null,"input":[{}]}`, false, false, false},
		{"escaped messages", `{"input":{},"mess\u0061ges":[]}`, false, false, false},
		{"first input wins", `{"input":null,"input":[{"type":"tool_call"}]}`, true, false, false},
		{"plain words", `{"messages":[{"content":"type tools function tool_use"}]}`, false, false, false},
		{"null tool", `{"tools":[null]}`, false, true, true},
		{"malformed tool", `{"tools":[NaN]}`, false, false, false},
		{"non-array tools", `{"tools":{"name":"f"}}`, false, false, false},
		{"escaped tools", `{"t\u006fols":[{}]}`, false, true, true},
		{"additional tools", `{"input":{"type":" additional_tools ","tools":[{}]}}`, true, true, true},
		{"shell call", `{"input":[{"type":"local_shell_call"}]}`, true, false, true},
		{"object content", `{"messages":{"content":{"type":"server_tool_use"}}}`, false, false, true},
		{"escaped role", `{"messages":[{"role":"t\u006fol"}]}`, false, false, true},
		{"scalar functions", `{"functions":false}`, false, false, true},
		{"null functions", `{"functions":null}`, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.Equal(t, tc.responses, openAIChatHasResponsesShape(body))
			require.Equal(t, tc.tools, openAIRequestBodyHasTools(body))
			require.Equal(t, tc.calls, gpt61ChatRequestHasToolCalls(body))
			require.Equal(t, tc.body, string(body))
		})
	}
}

func BenchmarkOpenAIChatInputChecks(b *testing.B) {
	text := strings.Repeat("a", 1<<20)
	message := `{"role":"user","content":"hello"}`
	for _, tc := range []struct {
		name, body              string
		responses, tools, calls bool
	}{
		{"messages", `{"messages":[{"role":"user","content":"` + text + `"}]}`, false, false, false},
		{"input", `{"input":[{"role":"user","content":"` + text + `"}]}`, true, false, false},
		{"history", `{"messages":[` + strings.Repeat(message+",", 4095) + message + `]}`, false, false, false},
		{"tool", `{"messages":[{"role":"tool","content":"` + text + `"}]}`, false, false, true},
		{"tools", `{"tools":[{"name":"f","description":"` + text + `"}]}`, false, true, true},
	} {
		body := []byte(tc.body)
		for _, check := range []struct {
			name string
			fn   func([]byte) bool
			want bool
		}{
			{"shape", openAIChatHasResponsesShape, tc.responses},
			{"tools", openAIRequestBodyHasTools, tc.tools},
			{"calls", gpt61ChatRequestHasToolCalls, tc.calls},
		} {
			b.Run(tc.name+"/"+check.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if check.fn(body) != check.want {
						b.Fatal("unexpected request classification")
					}
				}
			})
		}
	}
}
