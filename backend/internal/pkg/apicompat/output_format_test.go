package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	formatWords = "Write your final answer as JSON only: no code fence, and no text before or after it."
	nameSchema  = `{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`
)

func TestClaudeFormatForOpenAI(t *testing.T) {
	for name, test := range map[string]struct {
		schema string
		strict string // "" if OpenAI would refuse the schema
	}{
		"every field required":     {nameSchema, "true"},
		"an optional field":        {`{"type":"object","properties":{"name":{"type":"string"},"age":{"type":"integer"}},"required":["name"],"additionalProperties":false}`, "false"},
		"an optional field inside": {`{"type":"object","properties":{"a":{"type":"array","items":{"type":"object","properties":{"b":{"type":"string"}},"additionalProperties":false}}},"required":["a"],"additionalProperties":false}`, "false"},
		"a keyword of its own":     {`{"type":"object","properties":{"name":{"type":"string","default":"x"}},"required":["name"],"additionalProperties":false}`, "false"},
		"a web address":            {`{"type":"object","properties":{"name":{"type":"string","format":"uri"}},"required":["name"],"additionalProperties":false}`, "false"},
		"definitions and choices":  {`{"type":"object","properties":{"name":{"anyOf":[{"$ref":"#/$defs/N"},{"type":"null"}]}},"required":["name"],"additionalProperties":false,"$defs":{"N":{"type":"string","minLength":1,"pattern":"^a"}}}`, "true"},
		"a list":                   {`{"type":"array","items":{"type":"string"}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			sent, err := AnthropicToResponses(&AnthropicRequest{
				Model: "gpt-5.4", System: json.RawMessage(`"Be brief."`), Messages: []AnthropicMessage{{Role: "user", Content: json.RawMessage(`"Hi"`)}},
				OutputConfig: &AnthropicOutputConfig{Format: json.RawMessage(`{"type":"json_schema","schema":` + test.schema + `}`)},
			})
			require.NoError(t, err)
			system := gjson.GetBytes(sent.Input, "0.content.0.text").Str
			if test.strict == "" {
				require.Nil(t, sent.Text.Format)
				require.Equal(t, "Be brief.\n\n"+formatWords+" It must follow this JSON Schema:\n"+test.schema, system)
				return
			}
			require.Equal(t, `{"type":"json_schema","name":"answer","strict":`+test.strict+`,"schema":`+test.schema+`}`, string(sent.Text.Format))
			require.Equal(t, "Be brief.", system)
		})
	}
}

func TestOpenAIFormatForClaude(t *testing.T) {
	for name, test := range map[string]struct{ model, format, claude, system string }{
		"schema":                    {"claude-opus-5-6", `{"type":"json_schema","name":"n","strict":true,"schema":` + nameSchema + `}`, `{"type":"json_schema","schema":` + nameSchema + `}`, "Be brief."},
		"description":               {"claude-opus-5-6", `{"type":"json_schema","name":"n","description":"A pet.","schema":` + nameSchema + `}`, `{"type":"json_schema","schema":{"description":"A pet.",` + nameSchema[1:] + `}`, "Be brief."},
		"any JSON object":           {"claude-opus-5-6", `{"type":"json_object"}`, "", "Be brief.\n\n" + formatWords + " It must be one JSON object."},
		"a map":                     {"claude-opus-5-6", `{"type":"json_schema","name":"n","schema":{"type":"object","additionalProperties":{"type":"string"}}}`, "", "Be brief.\n\n" + formatWords + " It must follow this JSON Schema:\n" + `{"type":"object","additionalProperties":{"type":"string"}}`},
		"another model":             {"glm-5", `{"type":"json_schema","name":"n","schema":` + nameSchema + `}`, "", "Be brief.\n\n" + formatWords + " It must follow this JSON Schema:\n" + nameSchema},
		"plain text":                {"claude-opus-5-6", `{"type":"text"}`, "", "Be brief."},
		"nothing":                   {"claude-opus-5-6", ``, "", "Be brief."},
		"a model with fixed effort": {"claude-sonnet-5-5", `{"type":"json_schema","name":"n","schema":` + nameSchema + `}`, `{"type":"json_schema","schema":` + nameSchema + `}`, "Be brief."},
	} {
		t.Run(name, func(t *testing.T) {
			sent, err := ResponsesToAnthropicRequest(&ResponsesRequest{
				Model: test.model, Instructions: "Be brief.", Input: json.RawMessage(`"Hi"`), Text: &ResponsesText{Format: json.RawMessage(test.format)},
			})
			require.NoError(t, err)
			got := ""
			if sent.OutputConfig != nil {
				got = string(sent.OutputConfig.Format)
			}
			if test.claude == "" {
				require.Empty(t, got)
			} else {
				require.JSONEq(t, test.claude, got)
			}
			system := gjson.ParseBytes(sent.System)
			require.Equal(t, test.system, system.Str+system.Get("0.text").Str)
		})
	}
}

func TestPlainClaudeRequestAsksForTheFormat(t *testing.T) {
	const format = `{"type":"json_schema","schema":` + nameSchema + `}`
	const words = formatWords + " It must follow this JSON Schema:\n" + nameSchema
	for name, test := range map[string]struct {
		request string
		reads   ProviderReads
		system  string
		format  string
	}{
		"an instruction":        {`{"system":"Be brief.","output_config":{"effort":"low","format":` + format + `},"messages":[]}`, ProviderReads{}, `"Be brief.\n\n` + words, ""},
		"after a list":          {`{"system":[{"type":"text","text":"Be brief."}],"output_config":{"format":` + format + `},"messages":[]}`, ProviderReads{}, `[{"type":"text","text":"Be brief."},{"type":"text","text":"` + words, ""},
		"without a system text": {`{"output_format":` + format + `,"messages":[]}`, ProviderReads{}, `"` + words, ""},
		"enforced":              {`{"output_config":{"format":` + format + `},"messages":[]}`, ProviderReads{OutputFormat: true}, "", format},
		"its name in the beta":  {`{"output_format":` + format + `,"messages":[]}`, ProviderReads{OutputFormat: true}, "", format},
	} {
		t.Run(name, func(t *testing.T) {
			got := PlainClaudeRequest([]byte(test.request), test.reads)

			require.Equal(t, test.format, gjson.GetBytes(got, "output_config.format").Raw)
			require.False(t, gjson.GetBytes(got, "output_format").Exists())
			require.Equal(t, gjson.Get(test.request, "output_config.effort").Str, gjson.GetBytes(got, "output_config.effort").Str)
			system := gjson.GetBytes(got, "system")
			if test.system == "" {
				require.False(t, system.Exists())
				return
			}
			want := []byte(test.system)
			require.Contains(t, system.Raw, string(want[:20]))
			require.Contains(t, system.String(), "Write your final answer")
		})
	}
}
