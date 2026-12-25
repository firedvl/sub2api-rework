package gemini

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestResolveSchemaRefs(t *testing.T) {
	for name, test := range map[string]struct{ in, want string }{
		"definition": {
			in:   `{"properties":{"a":{"$ref":"#/$defs/A","description":"mine"},"b":{"type":"array","items":{"$ref":"#/definitions/B"}}},"$defs":{"A":{"type":"object","description":"theirs","properties":{"x":{"type":"integer","enum":[1]}}}},"definitions":{"B":{"$ref":"#/$defs/A"}}}`,
			want: `{"properties":{"a":{"type":"object","description":"mine","properties":{"x":{"type":"integer","enum":[1]}}},"b":{"type":"array","items":{"type":"object","description":"theirs","properties":{"x":{"type":"integer","enum":[1]}}}}}}`,
		},
		"another property, as zod writes it": {
			in:   `{"properties":{"from":{"type":"object","properties":{"day~/ 1":{"type":"string"}}},"to":{"$ref":"#/properties/from"},"day":{"$ref":"#/properties/from/properties/day~0~1%201"}},"anyOf":[{"$ref":"#/anyOf/1"},{"required":["to"]}]}`,
			want: `{"properties":{"from":{"type":"object","properties":{"day~/ 1":{"type":"string"}}},"to":{"type":"object","properties":{"day~/ 1":{"type":"string"}}},"day":{"type":"string"}},"anyOf":[{"required":["to"]},{"required":["to"]}]}`,
		},
		"unknown target": {
			in:   `{"properties":{"a":{"$ref":"https://x.example/schema.json","description":"d"},"b":{"$ref":"#/items/9"}},"items":[]}`,
			want: `{"properties":{"a":{"description":"d"},"b":{}},"items":[]}`,
		},
		"properties with the names of keywords": {
			in:   `{"properties":{"$ref":{"type":"string"},"definitions":{"type":"string"},"properties":{"type":"string"}},"required":["definitions"]}`,
			want: `{"properties":{"$ref":{"type":"string"},"definitions":{"type":"string"},"properties":{"type":"string"}},"required":["definitions"]}`,
		},
		"tree with an optional list": {
			in: `{"properties":{"root":{"$ref":"#/$defs/N"}},"$defs":{"N":{"properties":{"name":{"type":"string"},"sub":{"type":"array","items":{"$ref":"#/$defs/N"}}},"required":["name"]}}}`,
			want: `{"properties":{"root":{"properties":{"name":{"type":"string"},"sub":{"type":"array","items":
				{"properties":{"name":{"type":"string"},"sub":{"type":"array","items":
				{"properties":{"name":{"type":"string"}},"required":["name"]}}},"required":["name"]}}},"required":["name"]}}}`,
		},
		"tree with a list that must be there": {
			in: `{"properties":{"root":{"$ref":"#/$defs/N"}},"$defs":{"N":{"properties":{"sub":{"type":"array","items":{"$ref":"#/$defs/N"}}},"required":["sub"]}}}`,
			want: `{"properties":{"root":{"properties":{"sub":{"type":"array","items":{"properties":{"sub":{"type":"array","items":
				{"properties":{"sub":{"type":"array","items":{"type":"string"},"description":"Leave this list empty."}},"required":["sub"]}}},"required":["sub"]}}},"required":["sub"]}}}`,
		},
		"expression that must end with a value": {
			in: `{"properties":{"e":{"$ref":"#/$defs/E"}},"$defs":{"E":{"anyOf":[{"type":"string"},{"properties":{"not":{"$ref":"#/$defs/E"}},"required":["not"]}]}}}`,
			want: `{"properties":{"e":{"anyOf":[{"type":"string"},{"properties":{"not":
				{"anyOf":[{"type":"string"},{"properties":{"not":{"anyOf":[{"type":"string"}]}},"required":["not"]}]}},"required":["not"]}]}}}`,
		},
		"types without any end": {
			in:   `{"properties":{"a":{"$ref":"#/$defs/A"},"b":{"$ref":"#/$defs/B"},"c":{"type":"string"}},"required":["a","b","c"],"$defs":{"A":{"$ref":"#/$defs/A"},"B":{"properties":{"next":{"$ref":"#/$defs/B"}},"required":["next"]}}}`,
			want: `{"properties":{"c":{"type":"string"}},"required":["c"]}`,
		},
		"the whole schema inside itself": {
			in:   `{"properties":{"and":{"type":"array","items":{"$ref":"#"}},"is":{"type":"string"}},"$defs":{}}`,
			want: `{"properties":{"is":{"type":"string"},"and":{"type":"array","items":{"properties":{"is":{"type":"string"},"and":{"type":"array","items":{"properties":{"is":{"type":"string"},"and":{"type":"array","items":{"properties":{"is":{"type":"string"}}}}}}}}}}}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var schema map[string]any
			require.NoError(t, json.Unmarshal([]byte(test.in), &schema))
			got, err := json.Marshal(ResolveSchemaRefs(schema))
			require.NoError(t, err)
			require.JSONEq(t, test.want, string(got))

			unchanged, err := json.Marshal(schema)
			require.NoError(t, err)
			require.JSONEq(t, test.in, string(unchanged), "the original must stay as it is")
		})
	}
}

// A wide type is written out fewer times, and a small schema can never grow without end.
func TestResolveSchemaRefsStaysSmall(t *testing.T) {
	resolve := func(schema string) (string, time.Duration) {
		var decoded map[string]any
		require.NoError(t, json.Unmarshal([]byte(schema), &decoded))
		start := time.Now()
		out, err := json.Marshal(ResolveSchemaRefs(decoded))
		require.NoError(t, err)
		require.NotContains(t, string(out), "$ref")
		return string(out), time.Since(start)
	}

	var kinds []string
	for i := range 10 {
		kinds = append(kinds, fmt.Sprintf(`"kind%d":{"type":"object","properties":{"text":{"type":"string"},"children":{"type":"array","items":{"$ref":"#/$defs/Block"}}}}`, i))
	}
	blocks, _ := resolve(`{"properties":{"block":{"$ref":"#/$defs/Block"}},"$defs":{"Block":{"properties":{` + strings.Join(kinds, ",") + `}}}}`)
	require.Equal(t, 1+10, strings.Count(blocks, `"kind7"`), "a block and one level inside of it")

	var doubling []string
	for i := range 60 {
		doubling = append(doubling, fmt.Sprintf(`"D%d":{"properties":{"a":{"$ref":"#/$defs/D%d"},"b":{"$ref":"#/$defs/D%d"}}}`, i, i+1, i+1))
	}
	bomb, took := resolve(`{"properties":{"x":{"$ref":"#/$defs/D0"},"y":{"type":"string"}},"$defs":{` + strings.Join(doubling, ",") + `,"D60":{}}}`)
	require.Less(t, len(bomb), 2_000_000)
	require.Less(t, took, 5*time.Second)
	require.Contains(t, bomb, `"y":{"type":"string"}`)

	wide := make([]string, 30000)
	for i := range wide {
		wide[i] = fmt.Sprintf(`"p%d":{"type":"string"}`, i)
	}
	plain := `{"properties":{` + strings.Join(wide, ",") + `}}`
	kept, _ := resolve(plain)
	require.JSONEq(t, plain, kept, "a large schema without references stays complete")
}
