package claude

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOutputSchemaIsWhatClaudeTakes(t *testing.T) {
	object := func(fields, required string) string {
		return `{"properties":{` + fields + `},"type":"object","required":[` + required + `],"additionalProperties":false}`
	}
	for name, test := range map[string]struct{ schema, want string }{
		"fields keep their order":    {`{"type":"object","properties":{"why":{"type":"string"},"answer":{"type":"string","enum":["yes","no"]}},"required":["why","answer"],"additionalProperties":false}`, object(`"why":{"type":"string"},"answer":{"enum":["yes","no"],"type":"string"}`, `"why","answer"`)},
		"other fields are forbidden": {`{"$schema":"x","type":"object","properties":{"a":{"type":"integer"}},"required":["a","b"]}`, object(`"a":{"type":"integer"}`, `"a"`)},
		"limits become words":        {`{"type":"integer","description":"Stars.","minimum":1,"maximum":5}`, `{"description":"Stars.\n\n{\"minimum\":1,\"maximum\":5}","type":"integer"}`},
		"limits of a list":           {`{"type":"array","items":{"type":"string","minLength":2},"minItems":1,"maxItems":3}`, `{"description":"{\"maxItems\":3}","items":{"description":"{\"minLength\":2}","type":"string"},"minItems":1,"type":"array"}`},
		"longer lists":               {`{"type":"array","items":{"type":"number"},"minItems":2}`, `{"description":"{\"minItems\":2}","items":{"type":"number"},"type":"array"}`},
		"formats":                    {`{"type":"string","format":"date"}`, `{"format":"date","type":"string"}`},
		"unknown formats":            {`{"type":"string","format":"iban"}`, `{"description":"{\"format\":\"iban\"}","type":"string"}`},
		"patterns":                   {`{"type":"string","pattern":"^[A-Z]{2}\\d+$"}`, `{"pattern":"^[A-Z]{2}\\d+$","type":"string"}`},
		"patterns that look ahead":   {`{"type":"string","pattern":"^(?=a)"}`, `{"description":"{\"pattern\":\"^(?=a)\"}","type":"string"}`},
		"one of":                     {`{"oneOf":[{"type":"string"},{"type":"null"}]}`, `{"anyOf":[{"type":"string"},{"type":"null"}]}`},
		"a type around a choice":     {`{"type":["string","null"],"title":"T","anyOf":[{"type":"string"},{"type":"null"}]}`, `{"title":"T","anyOf":[{"type":"string"},{"type":"null"}]}`},
		"nullable":                   {`{"type":"string","nullable":true}`, `{"type":["string","null"]}`},
		"values without a type":      {`{"enum":["a","b"]}`, `{"enum":["a","b"],"type":"string"}`},
		"a value without a type":     {`{"const":"a"}`, `{"const":"a","type":"string"}`},
		"definitions":                {`{"type":"object","properties":{"a":{"$ref":"#/$defs/A","description":"x"}},"required":["a"],"$defs":{"A":{"type":"string"}}}`, `{"properties":{"a":{"$ref":"#/$defs/A"}},"$defs":{"A":{"type":"string"}},"type":"object","required":["a"],"additionalProperties":false}`},
		"a definition at the root":   {`{"$ref":"#/definitions/A","definitions":{"A":{"type":"string"}}}`, `{"$ref":"#/definitions/A","definitions":{"A":{"type":"string"}}}`},
		"an empty object":            {`{"type":"object","additionalProperties":false}`, `{"type":"object","required":[],"additionalProperties":false}`},

		"a map":                 {`{"type":"object","additionalProperties":{"type":"string"}}`, ""},
		"an object of any kind": {`{"type":"object"}`, ""},
		"anything":              {`{"type":"object","properties":{"a":{}}}`, ""},
		"true":                  {`true`, ""},
		"a list of anything":    {`{"type":"array"}`, ""},
		"a tree":                {`{"$ref":"#/$defs/N","$defs":{"N":{"type":"object","properties":{"kids":{"type":"array","items":{"$ref":"#/$defs/N"}}}}}}`, ""},
		"itself":                {`{"type":"object","properties":{"a":{"$ref":"#"}}}`, ""},
		"another file":          {`{"$ref":"https://example.com/a.json"}`, ""},
		"all of":                {`{"allOf":[{"type":"string"},{"minLength":2}]}`, ""},
		"objects as values":     {`{"enum":[{"a":1}]}`, ""},
		"no JSON":               {`nonsense`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := OutputSchema("claude-opus-5-6", test.schema)
			require.Equal(t, test.want, got)
			require.Equal(t, test.want != "", ok)
		})
	}
}

func TestOutputSchemaKnowsTheLimitsOfEachModel(t *testing.T) {
	object := func(fields int, field string, required bool) string {
		var members, names []string
		for i := range fields {
			members = append(members, fmt.Sprintf(`"f%d":%s`, i, field))
			if required {
				names = append(names, fmt.Sprintf(`"f%d"`, i))
			}
		}
		return `{"type":"object","properties":{` + strings.Join(members, ",") + `},"required":[` + strings.Join(names, ",") + `]}`
	}
	const text, textOrNull = `{"type":"string"}`, `{"type":["string","null"]}`
	for _, test := range []struct {
		model, schema string
		ok            bool
	}{
		{"claude-haiku-4-5", object(12, text, false), true},
		{"claude-haiku-4-5", object(13, text, false), false},
		{"claude-haiku-4-5", object(200, text, true), true},
		{"claude-haiku-5-5", object(16, textOrNull, true), true},
		{"claude-fable-5-2", object(17, textOrNull, true), false},
		{"claude-opus-5-6", object(200, textOrNull, false), true},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", object(1, text, false), true},
		{"claude-opus-4-1", object(1, text, false), false},
		{"claude-sonnet-4-20250514", object(1, text, false), false},
		{"claude-next", object(1, text, false), true},
		{"deepseek-chat", object(1, text, false), false},
		{"", object(1, text, false), false},
	} {
		_, ok := OutputSchema(test.model, test.schema)
		require.Equal(t, test.ok, ok, test.model)
	}
}
