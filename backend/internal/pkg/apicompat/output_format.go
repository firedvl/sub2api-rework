package apicompat

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
)

// A client can ask for an answer in JSON: with output_config.format in Claude's API, with
// text.format and response_format in OpenAI's. Between the formats it travels as
// output_config.format, either {"type":"json_schema","schema":...} or, for any JSON
// object, {"type":"json_object"}, which only OpenAI and Gemini have. For a provider that
// cannot enforce the format, it becomes an instruction at the end of the system prompt.

// claudeFormat returns the output_config.format for OpenAI's text.format.
func claudeFormat(text *ResponsesText) json.RawMessage {
	if text == nil {
		return nil
	}
	format := gjson.ParseBytes(text.Format)
	schema := format.Get("schema")
	switch {
	case format.Get("type").Str == "json_object":
		return json.RawMessage(`{"type":"json_object"}`)
	case format.Get("type").Str != "json_schema" || !schema.Exists():
		return nil
	}
	raw := schema.Raw
	if about := format.Get("description").Str; about != "" && schema.IsObject() && !schema.Get("description").Exists() {
		raw = string(setRaw([]byte(raw), "description", jsonString(about)))
	}
	return json.RawMessage(`{"type":"json_schema","schema":` + raw + `}`)
}

// setOutputFormat asks a Claude model for the format of the answer.
func (r *AnthropicRequest) setOutputFormat(format json.RawMessage) {
	if len(format) == 0 {
		return
	}
	if schema, ok := claude.OutputSchema(r.Model, gjson.GetBytes(format, "schema").Raw); ok {
		if r.OutputConfig == nil {
			r.OutputConfig = &AnthropicOutputConfig{}
		}
		r.OutputConfig.Format = json.RawMessage(`{"type":"json_schema","schema":` + schema + `}`)
		return
	}
	r.System = addInstruction(r.System, formatInstruction(gjson.ParseBytes(format)))
}

// openAIFormat returns the text.format for an output_config.format, or nothing if OpenAI
// does not take it: the answer has to be an object.
func openAIFormat(format json.RawMessage) json.RawMessage {
	schema := gjson.GetBytes(format, "schema")
	if schema.Get("type").Str != "object" {
		return nil
	}
	strict := "false"
	if openAIEnforces(schema) {
		strict = "true"
	}
	return json.RawMessage(`{"type":"json_schema","name":"answer","strict":` + strict + `,"schema":` + schema.Raw + `}`)
}

// Keywords of OpenAI's strict mode. Any other one is a 400 there.
// https://developers.openai.com/api/docs/guides/structured-outputs#supported-schemas
var openAIStrictKeywords = []string{
	"type", "title", "description", "properties", "required", "additionalProperties", "items", "anyOf", "enum", "const", "$ref", "$defs", "definitions",
	"minLength", "maxLength", "pattern", "format", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf", "minItems", "maxItems",
}

var openAIStrictFormats = []string{"date-time", "time", "date", "duration", "email", "hostname", "ipv4", "ipv6", "uuid"}

var lookaroundRe = regexp.MustCompile(`\(\?[=!<]`)

// openAIEnforces tells whether OpenAI takes a schema in strict mode, in which every field
// is required. Without it GPT follows the schema too, but nothing guarantees that.
func openAIEnforces(schema gjson.Result) bool {
	ok := schema.IsObject()
	each := func(_, node gjson.Result) bool {
		ok = ok && openAIEnforces(node)
		return ok
	}
	schema.ForEach(func(key, value gjson.Result) bool {
		ok = ok && slices.Contains(openAIStrictKeywords, key.Str)
		switch key.Str {
		case "properties", "$defs", "definitions", "anyOf":
			value.ForEach(each)
		case "items":
			each(key, value)
		case "format":
			ok = ok && slices.Contains(openAIStrictFormats, value.Str)
		case "pattern":
			ok = ok && !lookaroundRe.MatchString(value.Str)
		}
		return ok
	})
	if fields := schema.Get("properties"); fields.Exists() || schema.Get("type").Str == "object" {
		required := schema.Get("required").Array()
		fields.ForEach(func(name, _ gjson.Result) bool {
			ok = ok && slices.ContainsFunc(required, func(r gjson.Result) bool { return r.Str == name.Str })
			return ok
		})
		ok = ok && schema.Get("additionalProperties").Type == gjson.False
	}
	return ok
}

// formatInstruction says in words what a provider cannot enforce.
func formatInstruction(format gjson.Result) string {
	const only = "Write your final answer as JSON only: no code fence, and no text before or after it."
	if schema := format.Get("schema"); schema.Exists() {
		return only + " It must follow this JSON Schema:\n" + schema.Raw
	}
	return only + " It must be one JSON object."
}

// addInstruction appends a text to a system prompt.
func addInstruction(system json.RawMessage, text string) json.RawMessage {
	prompt := gjson.ParseBytes(system)
	switch {
	case prompt.IsArray():
		updated, err := sjson.SetRawBytes(system, "-1", []byte(textBlock(text)))
		if err != nil {
			return system
		}
		return updated
	case strings.TrimSpace(prompt.Str) != "":
		text = prompt.Str + "\n\n" + text
	}
	return json.RawMessage(jsonString(text))
}
