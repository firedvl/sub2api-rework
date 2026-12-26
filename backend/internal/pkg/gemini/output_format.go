package gemini

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// TakesOutputFormat tells whether a request may ask for an answer in JSON. Before Gemini 3
// Google refuses that together with tools.
func TakesOutputFormat(model string, withTools bool) bool {
	rules, known := thinkingRulesOf(model)
	return known && (rules.levels != nil || !withTools)
}

// OutputFormat turns the output_config.format of a Claude request into the settings of a
// generationConfig.
func OutputFormat(format gjson.Result) map[string]any {
	config := map[string]any{"responseMimeType": "application/json"}
	if schema, ok := orderedSchema(format.Get("schema")).(map[string]any); ok {
		config["responseJsonSchema"] = resolveSchema(schema, rewriteForGemini)
	}
	return config
}

// orderedSchema decodes a schema and notes the order of its fields, which a map loses.
// Gemini writes them in this order.
func orderedSchema(schema gjson.Result) any {
	if !schema.IsObject() {
		return decoded(schema)
	}
	out := map[string]any{}
	schema.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "properties", "$defs", "definitions":
			var names []any
			schemas := map[string]any{}
			value.ForEach(func(name, field gjson.Result) bool {
				names = append(names, name.Str)
				schemas[name.Str] = orderedSchema(field)
				return true
			})
			out[key.Str] = schemas
			if key.Str == "properties" && len(names) > 1 {
				out["propertyOrdering"] = names
			}
		case "items", "additionalProperties":
			out[key.Str] = orderedSchema(value)
		case "anyOf", "oneOf", "allOf", "prefixItems":
			schemas := []any{}
			value.ForEach(func(_, choice gjson.Result) bool {
				schemas = append(schemas, orderedSchema(choice))
				return true
			})
			out[key.Str] = schemas
		default:
			out[key.Str] = decoded(value)
		}
		return true
	})
	return out
}

func decoded(value gjson.Result) (out any) {
	decoder := json.NewDecoder(bytes.NewReader([]byte(value.Raw)))
	decoder.UseNumber()
	_ = decoder.Decode(&out)
	return out
}
