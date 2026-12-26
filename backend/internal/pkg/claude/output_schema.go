package claude

import (
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// Schemas for Claude 5.5 and earlier are limited. AWS allows 12 optional fields, Anthropic 24.
const (
	maxOptionalFields = 12
	maxUnionFields    = 16
)

var (
	outputStringFormats = []string{"date-time", "time", "date", "duration", "email", "hostname", "uri", "ipv4", "ipv6", "uuid"}

	// Lookaround, word boundaries, backreferences and large repetitions.
	unsupportedPatternRe = regexp.MustCompile(`\(\?[=!<]|\\[bB1-9]|[{,]\d{3,}`)
)

// EnforcesOutputFormat tells whether a Claude model knows output_config.format.
func EnforcesOutputFormat(model string) bool {
	_, version, isClaude := modelVersion(model)
	return isClaude && version >= 405
}

// OutputSchema writes a JSON Schema in the subset that Claude can enforce for its answer
// (output_config.format). Rules outside of it move into the description, as Anthropic's
// SDKs do. The order of the fields stays, because Claude writes them in this order.
//
// It returns false if the model or the subset cannot express the schema. Anthropic would
// refuse the request, or always leave an object empty whose keys the schema does not name.
//
// https://platform.claude.com/docs/en/build-with-claude/structured-outputs/schema-rules
func OutputSchema(model, schema string) (string, bool) {
	if !EnforcesOutputFormat(model) {
		return "", false
	}
	s := outputSchema{uses: map[string][]string{}}
	out := s.node(gjson.Parse(schema))
	if s.failed || s.recursive("", nil) {
		return "", false
	}
	if _, version, _ := modelVersion(model); version <= 505 && (s.optional > maxOptionalFields || s.unions > maxUnionFields) {
		return "", false
	}
	return out, true
}

type outputSchema struct {
	definition       string              // the definition that is being read, "" for the schema itself
	uses             map[string][]string // the definitions that each one refers to
	optional, unions int
	failed           bool
}

func (s *outputSchema) recursive(definition string, above []string) bool {
	if slices.Contains(above, definition) {
		return true
	}
	return slices.ContainsFunc(s.uses[definition], func(used string) bool {
		return s.recursive(used, append(above[:len(above):len(above)], definition))
	})
}

func (s *outputSchema) node(node gjson.Result) string {
	if !node.IsObject() {
		s.failed = true // "anything" or "nothing"
		return "{}"
	}
	if ref := node.Get("$ref"); ref.Exists() {
		return s.reference(ref.Str, node)
	}

	var kept, rules []string // members of the schema and of the note in its description
	keep := func(key, raw string) { kept = append(kept, member(key, raw)) }
	types := typeNames(node)
	choices := node.Get("anyOf")
	if !choices.Exists() {
		choices = node.Get("oneOf")
	}
	if len(types) == 0 && !choices.Exists() {
		s.failed = true
	}
	named := 0

	node.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "title", "default":
			keep(key.Str, value.Raw)
		case "description", "type", "nullable", "required", "additionalProperties", "$schema", "$id", "$comment":
			// written below, or not needed
		case "$defs", "definitions":
			keep(key.Str, s.definitions(value))
		case "enum", "const":
			if slices.ContainsFunc(value.Array(), func(v gjson.Result) bool { return v.Type == gjson.JSON }) {
				s.failed = true
			}
			keep(key.Str, value.Raw)
		case "anyOf", "oneOf":
			keep("anyOf", s.list(value))
		case "properties":
			named = len(value.Map())
			keep(key.Str, s.members(value))
		case "items":
			keep(key.Str, s.node(value))
		case "minItems":
			if value.Raw == "0" || value.Raw == "1" {
				keep(key.Str, value.Raw)
				break
			}
			rules = append(rules, member(key.Str, value.Raw))
		case "format":
			if slices.Contains(outputStringFormats, value.Str) {
				keep(key.Str, value.Raw)
				break
			}
			rules = append(rules, member(key.Str, value.Raw))
		case "pattern":
			if !unsupportedPatternRe.MatchString(value.Str) {
				keep(key.Str, value.Raw)
				break
			}
			rules = append(rules, member(key.Str, value.Raw))
		case "allOf", "patternProperties", "prefixItems":
			s.failed = true
		default:
			rules = append(rules, member(key.Str, value.Raw))
		}
		return true
	})

	if choices.Exists() {
		s.unions++
		// Claude takes a choice only by itself. A type around it says nothing new if
		// every branch has one.
		untyped := slices.ContainsFunc(choices.Array(), func(c gjson.Result) bool { return len(typeNames(c)) == 0 && !c.Get("$ref").Exists() })
		if untyped || node.Get("properties").Exists() || node.Get("items").Exists() || node.Get("enum").Exists() || node.Get("const").Exists() ||
			node.Get("anyOf").Exists() && node.Get("oneOf").Exists() {
			s.failed = true
		}
	} else {
		if len(types) > 1 {
			s.unions++
			keep("type", `["`+strings.Join(types, `","`)+`"]`)
		} else if len(types) == 1 {
			keep("type", `"`+types[0]+`"`)
		}
		if slices.Contains(types, "object") {
			others := node.Get("additionalProperties")
			if others.IsObject() && others.Raw != "{}" || named == 0 && others.Type != gjson.False {
				s.failed = true // a map with keys that only the answer names
			}
			var required []string
			node.Get("required").ForEach(func(_, name gjson.Result) bool {
				if node.Get("properties").Get(gjson.Escape(name.Str)).Exists() {
					required = append(required, name.Raw)
				}
				return true
			})
			s.optional += named - len(required)
			keep("required", "["+strings.Join(required, ",")+"]")
			keep("additionalProperties", "false")
		}
		if slices.Contains(types, "array") && !node.Get("items").Exists() {
			s.failed = true
		}
	}

	description := node.Get("description").Str
	if len(rules) > 0 {
		description = strings.TrimSpace(description + "\n\n{" + strings.Join(rules, ",") + "}")
	}
	if description != "" {
		kept = append([]string{member("description", string(gjson.AppendJSONString(nil, description)))}, kept...)
	}
	return "{" + strings.Join(kept, ",") + "}"
}

// reference keeps only the reference. Claude takes those to the schema's own definitions.
func (s *outputSchema) reference(ref string, node gjson.Result) string {
	list, name := "$defs", strings.TrimPrefix(ref, "#/$defs/")
	if name == ref {
		list, name = "definitions", strings.TrimPrefix(ref, "#/definitions/")
	}
	if name == ref || strings.ContainsAny(name, "/~%") {
		s.failed = true
		return "{}"
	}
	s.uses[s.definition] = append(s.uses[s.definition], name)
	kept := member("$ref", string(gjson.AppendJSONString(nil, ref)))
	if definitions := node.Get(list); definitions.Exists() {
		kept += "," + member(list, s.definitions(definitions))
	}
	return "{" + kept + "}"
}

func (s *outputSchema) definitions(list gjson.Result) string {
	inside := s.definition
	defer func() { s.definition = inside }()
	var kept []string
	list.ForEach(func(name, node gjson.Result) bool {
		s.definition = name.Str
		kept = append(kept, member(name.Str, s.node(node)))
		return true
	})
	return "{" + strings.Join(kept, ",") + "}"
}

func (s *outputSchema) members(list gjson.Result) string {
	var kept []string
	list.ForEach(func(name, node gjson.Result) bool {
		kept = append(kept, member(name.Str, s.node(node)))
		return true
	})
	return "{" + strings.Join(kept, ",") + "}"
}

func (s *outputSchema) list(list gjson.Result) string {
	var kept []string
	list.ForEach(func(_, node gjson.Result) bool {
		kept = append(kept, s.node(node))
		return true
	})
	return "[" + strings.Join(kept, ",") + "]"
}

func member(key, raw string) string {
	return string(gjson.AppendJSONString(nil, key)) + ":" + raw
}

// typeNames returns the types that a schema allows, also if only its values tell them.
func typeNames(node gjson.Result) []string {
	var types []string
	node.Get("type").ForEach(func(_, name gjson.Result) bool {
		types = append(types, name.Str)
		return true
	})
	if len(types) == 0 {
		switch values := append(node.Get("enum").Array(), node.Get("const")); {
		case node.Get("properties").IsObject():
			types = []string{"object"}
		case node.Get("items").IsObject():
			types = []string{"array"}
		case len(values) > 1 || node.Get("const").Exists():
			isText := func(v gjson.Result) bool { return v.Type == gjson.String || !v.Exists() }
			if slices.ContainsFunc(values, func(v gjson.Result) bool { return !isText(v) }) {
				return nil
			}
			types = []string{"string"}
		}
	}
	if len(types) > 0 && node.Get("nullable").Bool() && !slices.Contains(types, "null") {
		types = append(types, "null")
	}
	return types
}
