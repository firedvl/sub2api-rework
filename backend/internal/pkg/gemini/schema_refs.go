package gemini

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	// recursiveSchemaNodes limits what types that contain themselves add to one tool.
	recursiveSchemaNodes = 2000
	// maxSchemaNodes stops definitions that name each other over and over.
	maxSchemaNodes = 20000
	// maxSchemaLevel is how deep a schema may stand. Google refuses more than 32
	// objects and lists inside each other, and a schema may hold lists of words.
	maxSchemaLevel = 31
)

// ResolveSchemaRefs returns a copy of a tool's JSON Schema in which every $ref is
// replaced by what it points to. Google's function declarations have no references.
//
// A type that contains itself, such as a tree or a nested filter, has no end. It is
// written out up to three levels deep. The last level has no field that leads deeper,
// so the model still gets a complete description of everything it may send.
func ResolveSchemaRefs(schema map[string]any) map[string]any {
	return resolveSchema(schema, func(map[string]any) {})
}

// resolveSchema calls finish for every schema inside, after its references are gone.
func resolveSchema(schema map[string]any, finish func(map[string]any)) map[string]any {
	for levels := 3; ; levels-- {
		r := refResolver{root: schema, finish: finish, levels: levels, left: recursiveSchemaNodes, open: map[string]int{}}
		if levels == 1 {
			r.left = maxSchemaNodes
		}
		if resolved, _ := r.schema(schema); r.left >= 0 || levels == 1 {
			return resolved
		}
	}
}

type refResolver struct {
	root   map[string]any
	finish func(map[string]any)
	levels int            // how often a type may contain itself
	left   int            // nodes that references may still add
	open   map[string]int // references that are being written out
	depth  int            // how many of them
	level  int            // objects and lists around the current schema
}

// schema returns false if the node cannot be written out without going too deep.
func (r *refResolver) schema(node map[string]any) (map[string]any, bool) {
	if r.depth > 0 {
		r.left--
	}
	if ref, ok := node["$ref"].(string); ok {
		if target := r.target(ref); target != nil {
			if r.open[ref] == r.levels || r.left < 0 {
				return nil, false
			}
			r.open[ref]++
			r.depth++
			defer func() { r.open[ref]--; r.depth-- }()

			merged := maps.Clone(target)
			delete(merged, "$ref")
			if next, ok := target["$ref"]; ok {
				merged["$ref"] = next
			}
			for key, value := range node {
				if key != "$ref" {
					merged[key] = value // what stands beside a reference is more specific
				}
			}
			return r.schema(merged)
		}
	}

	r.level++
	defer func() { r.level-- }()
	if r.level > maxSchemaLevel {
		return nil, false
	}
	out := make(map[string]any, len(node))
	for key, value := range node {
		ok := true
		switch key {
		case "$ref", "$defs", "definitions":
			continue
		case "properties":
			value, ok = r.properties(value, node["required"])
		case "items", "prefixItems", "anyOf", "oneOf", "allOf":
			value, ok = r.schemas(value)
		case "additionalProperties", "patternProperties", "propertyNames", "additionalItems", "contains",
			"not", "if", "then", "else", "dependentSchemas", "unevaluatedItems", "unevaluatedProperties":
			if key == "patternProperties" || key == "dependentSchemas" {
				value, ok = r.properties(value, nil)
			} else {
				value, ok = r.schemas(value)
			}
			if !ok {
				continue // without the rule, everything is allowed
			}
		default:
			value = r.copy(value)
		}
		if !ok {
			return nil, false
		}
		out[key] = value
	}
	if properties, ok := out["properties"].(map[string]any); ok {
		if required, ok := out["required"].([]any); ok {
			out["required"] = slices.DeleteFunc(required, func(name any) bool {
				text, _ := name.(string)
				return properties[text] == nil
			})
		}
	}
	r.finish(out)
	return out, true
}

// schemas resolves one schema or a list. Entries that go too deep are left out.
func (r *refResolver) schemas(value any) (any, bool) {
	switch v := value.(type) {
	case map[string]any:
		return r.schema(v)
	case []any:
		r.level++
		defer func() { r.level-- }()
		out := make([]any, 0, len(v))
		for _, entry := range v {
			if resolved, ok := r.schemas(entry); ok {
				out = append(out, resolved)
			}
		}
		return out, len(out) > 0 || len(v) == 0
	default:
		return value, true
	}
}

func (r *refResolver) properties(value, required any) (any, bool) {
	properties, ok := value.(map[string]any)
	if !ok {
		return value, true
	}
	r.level++
	defer func() { r.level-- }()
	names, _ := required.([]any)
	out := make(map[string]any, len(properties))
	for name, property := range properties {
		resolved, ok := r.schemas(property)
		if !ok && slices.Contains(names, any(name)) {
			if schema, _ := property.(map[string]any); schema["type"] == "array" {
				resolved, ok = map[string]any{
					"type": "array", "items": map[string]any{"type": "string"}, "description": "Leave this list empty.",
				}, true
			} else if r.depth > 0 {
				return nil, false
			}
		}
		if ok {
			out[name] = resolved
		}
	}
	return out, true
}

// copy duplicates a plain value, because the callers change schemas in place.
func (r *refResolver) copy(value any) any {
	if r.depth > 0 {
		r.left--
	}
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, entry := range v {
			out[key] = r.copy(entry)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, entry := range v {
			out[i] = r.copy(entry)
		}
		return out
	default:
		return value
	}
}

// target finds what a reference points to: "#/$defs/Node", "#/properties/a" or "#".
func (r *refResolver) target(ref string) map[string]any {
	if path, ok := strings.CutPrefix(ref, "#"); ok {
		var node any = r.root
		for _, step := range strings.Split(path, "/")[1:] {
			if plain, err := url.PathUnescape(step); err == nil {
				step = plain
			}
			step = strings.NewReplacer("~1", "/", "~0", "~").Replace(step)
			switch v := node.(type) {
			case map[string]any:
				node = v[step]
			case []any:
				node = nil
				if i, err := strconv.Atoi(step); err == nil && i >= 0 && i < len(v) {
					node = v[i]
				}
			default:
				node = nil
			}
		}
		if target, ok := node.(map[string]any); ok {
			return target
		}
	}
	// Some tools write only the name or a path that is no longer right.
	name := ref[strings.LastIndex(ref, "/")+1:]
	for _, key := range []string{"$defs", "definitions"} {
		definitions, _ := r.root[key].(map[string]any)
		if target, ok := definitions[name].(map[string]any); ok {
			return target
		}
	}
	return nil
}
