package gemini

import (
	"encoding/json"
	"strings"
)

// maxRepeatedRules is the longest text that is added to a description.
const maxRepeatedRules = 2000

// ToolParameters prepares the input schema of a tool for parametersJsonSchema, the field
// in which Gemini takes JSON Schema. Google refuses only a few shapes there, but it then
// refuses the whole request. These are rewritten. Rules that Gemini accepts but does not
// follow are repeated in the description, which it does follow.
func ToolParameters(schema map[string]any) map[string]any {
	out := resolveSchema(schema, rewriteForGemini)
	if out["type"] == nil {
		out["type"] = "object"
	}
	return out
}

func rewriteForGemini(schema map[string]any) {
	rules := map[string]any{}

	// Older drafts wrote "more than 0" as {"minimum": 0, "exclusiveMinimum": true}.
	for exclusive, plain := range map[string]string{"exclusiveMinimum": "minimum", "exclusiveMaximum": "maximum"} {
		if is, ok := schema[exclusive].(bool); ok {
			delete(schema, exclusive)
			if bound, ok := schema[plain]; ok && is {
				delete(schema, plain)
				schema[exclusive] = bound
			}
		}
	}
	// They wrote a list with a schema for each place as "items": [...].
	if places, ok := schema["items"].([]any); ok {
		delete(schema, "items")
		schema["prefixItems"] = places
		if others, ok := schema["additionalItems"]; ok {
			schema["items"] = others
		}
	}
	delete(schema, "additionalItems")

	// "Either a or b is required" has branches that name properties of the schema around them.
	if required, ok := schema["required"].([]any); ok && schema["properties"] == nil {
		delete(schema, "required")
		if len(required) > 0 {
			rules["required"] = required
		}
	}
	if value, ok := schema["const"]; ok {
		switch value.(type) {
		case string, float64, json.Number:
			if schema["enum"] == nil {
				delete(schema, "const")
				schema["enum"] = []any{value}
			}
		default:
			rules["const"] = value
		}
	}
	for _, key := range []string{"additionalProperties", "patternProperties", "propertyNames", "if", "then", "else"} {
		if rule, ok := schema[key].(map[string]any); ok && len(rule) > 0 {
			rules[key] = rule
		}
	}

	if len(rules) == 0 {
		return
	}
	var text strings.Builder
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(rules); err != nil || text.Len() > maxRepeatedRules {
		return
	}
	description, _ := schema["description"].(string)
	schema["description"] = strings.TrimSpace(description + " [Constraint: " + strings.TrimSpace(text.String()) + "]")
}
