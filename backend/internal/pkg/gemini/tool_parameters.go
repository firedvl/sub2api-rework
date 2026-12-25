package gemini

import (
	"encoding/json"
	"fmt"
	"slices"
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
	out["type"] = "object" // the input as a whole is never anything else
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
	repeatInDescription(schema, rules)
	dropNullChoice(schema)
}

func repeatInDescription(schema, rules map[string]any) {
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

// dropNullChoice writes "text or null" as "type": ["string", "null"]. The usual form, a
// choice between {"type": "string"} and {"type": "null"}, is refused since Gemini 4.
func dropNullChoice(schema map[string]any) {
	for _, key := range []string{"anyOf", "oneOf"} {
		choices, _ := schema[key].([]any)
		others := slices.DeleteFunc(choices, func(choice any) bool {
			is, _ := choice.(map[string]any)
			return is["type"] == "null"
		})
		if len(others) == len(choices) {
			continue
		}
		schema[key] = others
		if len(others) < 2 {
			delete(schema, key)
		}
		if len(others) == 1 {
			only, _ := others[0].(map[string]any)
			for name, value := range only {
				if own, taken := schema[name]; !taken {
					schema[name] = value
				} else if name == "description" {
					schema[name] = fmt.Sprint(own, " ", value)
				}
			}
		}
		allowNull(schema)
	}
}

// allowNull adds null to the types of a schema, or to those of its first choice that has some.
func allowNull(schema map[string]any) bool {
	switch kind := schema["type"].(type) {
	case string:
		schema["type"] = []any{kind, "null"}
		return true
	case []any:
		if !slices.Contains(kind, any("null")) {
			schema["type"] = append(kind, "null")
		}
		return true
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		choices, _ := schema[key].([]any)
		for _, choice := range choices {
			if choice, ok := choice.(map[string]any); ok && allowNull(choice) {
				return true
			}
		}
	}
	return false
}
