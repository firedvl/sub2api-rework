package apicompat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// sortedByName does what every step does that decodes a request into maps.
func sortedByName(t testing.TB, request string) []byte {
	t.Helper()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(request), &decoded))
	sorted, err := json.Marshal(decoded)
	require.NoError(t, err)
	return sorted
}

func TestKeepFieldOrder(t *testing.T) {
	const (
		edit   = `{"properties":{"path":{"type":"string"},"old":{"type":"string"},"new":{"type":"string"}},"type":"object"}`
		nested = `{"properties":{"why":{"type":"string"},"items":{"items":` + edit + `,"type":"array"},"a":{"type":"string"}},"type":"object"}`
	)
	for name, test := range map[string]struct{ client, want string }{
		"tools of a Claude client": {`{"tools":[{"name":"x","input_schema":{"type":"object"}},{"name":"edit","input_schema":` + edit + `}]}`, `{"input":"tools","tools":[{"name":"other name","parameters":` + edit + `}]}`},
		"tools of a Chat client":   {`{"tools":[{"type":"function","function":{"name":"edit","parameters":` + edit + `}}]}`, `{"tools":[{"name":"edit","parameters":` + edit + `}]}`},
		"tools inside tools":       {`{"tools":[{"type":"namespace","tools":[{"name":"edit","parameters":` + nested + `}]}]}`, `{"tools":[{"tools":[{"name":"edit","parameters":` + nested + `}],"type":"namespace"}]}`},
		"an answer format":         {`{"response_format":{"type":"json_schema","json_schema":{"schema":` + nested + `}}}`, `{"text":{"format":{"schema":` + nested + `,"type":"json_schema"}}}`},
		"a field named properties": {`{"tools":[{"input_schema":{"type":"object","properties":{"z":{"type":"string"},"properties":` + edit + `}}}]}`, `{"tools":[{"parameters":{"properties":{"z":{"type":"string"},"properties":` + edit + `},"type":"object"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.want, string(KeepFieldOrder(sortedByName(t, test.want), []byte(test.client))))
		})
	}

	t.Run("a field that a step removed", func(t *testing.T) {
		request := sortedByName(t, `{"tools":[{"parameters":{"properties":{"path":{},"new":{}}}}]}`)
		require.Equal(t, string(request), string(KeepFieldOrder(request, []byte(`{"tools":[{"input_schema":`+edit+`}]}`))))
	})
	t.Run("the chat itself stays as it is", func(t *testing.T) {
		request := []byte(`{ "input":[{"properties":{"b":1,"a":2}}], "tools":[{"parameters":` + edit + `}] }`)
		require.Equal(t, string(request), string(KeepFieldOrder(request, []byte(`{"tools":[{"input_schema":`+edit+`}]}`))))
	})
	t.Run("no JSON", func(t *testing.T) {
		require.Equal(t, "x", string(KeepFieldOrder([]byte("x"), []byte("y"))))
	})
}

// 40 tools with 100 kB of definitions are what Claude Code sends with a few MCP servers.
func BenchmarkKeepFieldOrder(b *testing.B) {
	var tools []string
	for i := range 40 {
		var fields []string
		for j := range 8 {
			fields = append(fields, fmt.Sprintf(`"f%d_%d":{"type":"string","description":%q}`, 9-j, i, strings.Repeat("Words. ", 40)))
		}
		tools = append(tools, fmt.Sprintf(`{"name":"tool_%d","description":"d","parameters":{"type":"object","properties":{%s}}}`, i, strings.Join(fields, ",")))
	}
	client := `{"messages":[{"role":"user","content":"` + strings.Repeat("Hello. ", 300000) + `"}],"tools":[` + strings.Join(tools, ",") + `]}`
	request := sortedByName(b, client)
	b.SetBytes(int64(len(request)))
	for b.Loop() {
		KeepFieldOrder(request, []byte(client))
	}
}
