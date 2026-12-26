package gemini

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Tools as clients send them: the first ones are Claude Code's own, the others follow
// what pydantic, zod and hand-written MCP servers produce.
var toolSchemas = map[string]string{
	"AskUserQuestion": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"required":["questions"],"properties":{
		"answers":{"type":"object","description":"User answers","additionalProperties":{"type":"string"},"propertyNames":{"type":"string"}},
		"questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["question","multiSelect"],"properties":{"question":{"type":"string"},"multiSelect":{"type":"boolean","default":false}}}}}}`,
	"Read":     `{"type":"object","additionalProperties":false,"required":["file_path"],"properties":{"file_path":{"type":"string"},"limit":{"type":"integer","exclusiveMinimum":0,"maximum":9007199254740991}}}`,
	"WebFetch": `{"type":"object","required":["url"],"properties":{"url":{"type":"string","format":"uri"}}}`,
	"Workflow": `{"type":"object","properties":{"args":{"description":"Any JSON value."},"run":{"type":"string","pattern":"^wf_[a-z0-9-]{6,}$"}}}`,

	"optional field of pydantic": `{"type":"object","title":"searchArguments","properties":{"query":{"anyOf":[{"type":"string"},{"type":"null"}],"default":null,"title":"Query","description":"Words"}}}`,
	"optional model of pydantic": `{"type":"object","properties":{"filter":{"anyOf":[{"$ref":"#/$defs/Filter"},{"type":"null"}],"default":null,"description":"Rows"}},
		"$defs":{"Filter":{"type":"object","title":"Filter","description":"What to look for","properties":{"op":{"enum":["eq","lt"],"type":"string"}}}}}`,
	"optional map and list of pydantic": `{"type":"object","properties":{"env":{"anyOf":[{"type":"object","additionalProperties":{"type":"string"}},{"type":"null"}],"description":"Variables"},
		"ids":{"type":"array","items":{"anyOf":[{"type":"null"},{"type":"string"},{"type":"integer"}]}}}}`,
	"optional choice of zod": `{"anyOf":[{"type":"object","properties":{"id":{"description":7,"anyOf":[{"description":8,"anyOf":[{"type":"string"},{"type":"number"}]},{"type":"null"}]}}},{"type":"null"}]}`,
	"optional word of zod":   `{"type":"object","properties":{"unit":{"oneOf":[{"type":"string","enum":["C","F"]},{"type":"null"}]},"any":{"anyOf":[{},{"type":"null"}]}}}`,
	"models of pydantic": `{"type":"object","required":["filter"],"properties":{"filter":{"allOf":[{"$ref":"#/$defs/Filter"}],"description":"Rows"},"by_name":{"type":"object","additionalProperties":{"$ref":"#/$defs/Filter"}}},
		"$defs":{"Filter":{"type":"object","title":"Filter","required":["op"],"properties":{"op":{"enum":["eq","lt"],"type":"string"}}}}}`,
	"tree of pydantic": `{"type":"object","required":["root"],"properties":{"root":{"$ref":"#/$defs/Node"}},"$defs":{"Node":{"type":"object","required":["name","children"],"properties":{"name":{"type":"string"},"children":{"type":"array","items":{"$ref":"#/$defs/Node"}}}}}}`,
	"union of zod":     `{"type":"object","properties":{"step":{"description":"One step","anyOf":[{"type":"object","properties":{"action":{"type":"string","const":"click"}},"required":["action"]},{"type":"object","properties":{"action":{"type":"string","const":"wait"},"ms":{"type":"integer"}},"required":["action","ms"]}]}}}`,
	"any JSON of zod":  `{"type":"object","properties":{"value":{"$ref":"#/definitions/J"}},"required":["value"],"definitions":{"J":{"anyOf":[{"type":["string","number","boolean","null"]},{"type":"array","items":{"$ref":"#/definitions/J"}},{"type":"object","additionalProperties":{"$ref":"#/definitions/J"}}]}}}`,

	"places in a list, draft 7":     `{"type":"object","properties":{"point":{"type":"array","items":[{"type":"number"},{"type":"number"}],"additionalItems":false,"minItems":2}}}`,
	"places in a list, 2020-12":     `{"type":"object","properties":{"rgb":{"type":"array","prefixItems":[{"type":"integer"},{"type":"integer"}],"items":false}}}`,
	"limits of draft 4":             `{"type":"object","properties":{"n":{"type":"number","minimum":0,"exclusiveMinimum":true,"maximum":9,"exclusiveMaximum":false}}}`,
	"either one or the other":       `{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}},"anyOf":[{"required":["id"]},{"required":["name"]}]}`,
	"required without a definition": `{"type":"object","properties":{"city":{"type":"string"}},"required":["city","zip"]}`,
	"no type at all":                `{}`,
	"list without items":            `{"type":"object","properties":{"batch":{"type":"array"}}}`,
	"twenty objects deep":           strings.Repeat(`{"type":"object","required":["a"],"properties":{"a":`, 20) + `{"type":"string"}` + strings.Repeat(`}}`, 20),
}

func TestToolParametersPassGooglesRules(t *testing.T) {
	for name, text := range toolSchemas {
		t.Run(name, func(t *testing.T) {
			var schema map[string]any
			require.NoError(t, json.Unmarshal([]byte(text), &schema))
			got := ToolParameters(schema)
			require.Equal(t, "object", got["type"])
			require.Empty(t, refusedByGoogle(got, 1))
		})
	}
	require.Equal(t, map[string]any{"type": "object"}, ToolParameters(nil))
}

// refusedByGoogle names the first thing for which Google refuses a request with this
// parametersJsonSchema. Others measured these rules against the live API:
// https://github.com/anomalyco/opencode/pull/51009, https://github.com/crmne/ruby_llm/pull/1282,
// https://github.com/earendil-works/pi/issues/11504 (null, since Gemini 4)
func refusedByGoogle(schema map[string]any, level int) string {
	if schema["type"] == "null" {
		return "null is not a type of its own"
	}
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, value := range required {
		name, ok := value.(string)
		if !ok {
			return "required contains a non-string name"
		}
		if _, ok := properties[name]; !ok {
			return "required names a property that is not there: " + name
		}
	}
	for key, value := range schema {
		switch {
		case key == "$ref":
			return "reference that leads nowhere"
		case strings.HasPrefix(key, "exclusive"):
			if _, ok := value.(bool); ok {
				return key + " must be a number"
			}
		case key == "items":
			if _, ok := value.([]any); ok {
				return "items must be a boolean or an object"
			}
		}
		if refused := refusedInside(key, value, level); refused != "" {
			return refused
		}
	}
	return ""
}

func refusedInside(key string, value any, level int) string {
	var inside []any
	switch v := value.(type) {
	case []any:
		inside = v
	case map[string]any:
		if !slices.Contains([]string{"properties", "patternProperties"}, key) {
			return refusedByGoogle(v, level+1)
		}
		for _, schema := range v {
			inside = append(inside, schema)
		}
	default:
		return ""
	}
	if level+1 > 32 {
		return "deeper than 32 levels: " + strconv.Itoa(level+1)
	}
	for _, entry := range inside {
		if schema, ok := entry.(map[string]any); ok {
			if level+2 > 32 {
				return "deeper than 32 levels: " + strconv.Itoa(level+2)
			}
			if refused := refusedByGoogle(schema, level+2); refused != "" {
				return refused
			}
		}
	}
	return ""
}

func TestToolParameters(t *testing.T) {
	for name, want := range map[string]string{
		// what the model must know about a map is also in its description
		"AskUserQuestion": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"required":["questions"],"properties":{
			"answers":{"type":"object","description":"User answers [Constraint: {\"additionalProperties\":{\"type\":\"string\"},\"propertyNames\":{\"type\":\"string\"}}]","additionalProperties":{"type":"string"},"propertyNames":{"type":"string"}},
			"questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["question","multiSelect"],"properties":{"question":{"type":"string"},"multiSelect":{"type":"boolean","default":false}}}}}}`,
		"Read":                       toolSchemas["Read"],
		"Workflow":                   toolSchemas["Workflow"],
		"optional field of pydantic": `{"type":"object","title":"searchArguments","properties":{"query":{"type":["string","null"],"default":null,"title":"Query","description":"Words"}}}`,
		"optional model of pydantic": `{"type":"object","properties":{"filter":{"type":["object","null"],"title":"Filter","default":null,"description":"Rows What to look for","properties":{"op":{"enum":["eq","lt"],"type":"string"}}}}}`,
		"optional map and list of pydantic": `{"type":"object","properties":{
			"env":{"type":["object","null"],"additionalProperties":{"type":"string"},"description":"Variables [Constraint: {\"additionalProperties\":{\"type\":\"string\"}}]"},
			"ids":{"type":"array","items":{"anyOf":[{"type":["string","null"]},{"type":"integer"}]}}}}`,
		"optional choice of zod": `{"type":"object","properties":{"id":{"description":"7 8","anyOf":[{"type":["string","null"]},{"type":"number"}]}}}`,
		"optional word of zod":   `{"type":"object","properties":{"unit":{"type":["string","null"],"enum":["C","F"]},"any":{}}}`,
		"models of pydantic": `{"type":"object","required":["filter"],"properties":{
			"filter":{"allOf":[{"type":"object","title":"Filter","required":["op"],"properties":{"op":{"enum":["eq","lt"],"type":"string"}}}],"description":"Rows"},
			"by_name":{"type":"object","additionalProperties":{"type":"object","title":"Filter","required":["op"],"properties":{"op":{"enum":["eq","lt"],"type":"string"}}},
				"description":"[Constraint: {\"additionalProperties\":{\"properties\":{\"op\":{\"enum\":[\"eq\",\"lt\"],\"type\":\"string\"}},\"required\":[\"op\"],\"title\":\"Filter\",\"type\":\"object\"}}]"}}}`,
		"union of zod":                  `{"type":"object","properties":{"step":{"description":"One step","anyOf":[{"type":"object","properties":{"action":{"type":"string","enum":["click"]}},"required":["action"]},{"type":"object","properties":{"action":{"type":"string","enum":["wait"]},"ms":{"type":"integer"}},"required":["action","ms"]}]}}}`,
		"places in a list, draft 7":     `{"type":"object","properties":{"point":{"type":"array","prefixItems":[{"type":"number"},{"type":"number"}],"items":false,"minItems":2}}}`,
		"limits of draft 4":             `{"type":"object","properties":{"n":{"type":"number","exclusiveMinimum":0,"maximum":9}}}`,
		"either one or the other":       `{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}},"anyOf":[{"description":"[Constraint: {\"required\":[\"id\"]}]"},{"description":"[Constraint: {\"required\":[\"name\"]}]"}]}`,
		"required without a definition": `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			var schema map[string]any
			require.NoError(t, json.Unmarshal([]byte(toolSchemas[name]), &schema))
			got, err := json.Marshal(ToolParameters(schema))
			require.NoError(t, err)
			require.JSONEq(t, want, string(got))

			unchanged, err := json.Marshal(schema)
			require.NoError(t, err)
			require.JSONEq(t, toolSchemas[name], string(unchanged), "the original must stay as it is")
		})
	}
}
