package apicompat

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ProviderReads says which parts of a Claude chat a provider can take as they are.
type ProviderReads struct {
	PDF            bool // PDF files that are sent with the chat
	URLs           bool // pictures and PDFs that the provider has to download
	SystemMessages bool // system messages between the turns
	OutputFormat   bool // a JSON Schema for the answer
}

// PlainClaudeRequest rewrites a /v1/messages request for a provider that is not Claude.
//
// Claude's API keeps gaining parts that no other provider knows. The converters skip
// what they do not know, so the model would never learn of it. Here these parts become
// text, tools and settings that every converter handles:
//
//   - A tool found by searching, a search result and a text document become text.
//   - A PDF, picture or stored file that the provider cannot open becomes a note that
//     says so. Without it the model guesses what the file contains.
//   - A system message inside the chat is dropped once it has expired. For a provider
//     without such messages it becomes a <system-reminder>, as Claude Code writes it.
//   - Tools that the chat adds, takes away or still hides change the list of tools.
//     Tools that run on Anthropic's servers are left out.
//   - An effort that changes during the chat becomes the effort of the request.
//   - A format for the answer becomes an instruction if the provider cannot enforce it.
//
// A request without any of this is returned unchanged.
func PlainClaudeRequest(body []byte, reads ProviderReads) []byte {
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body
	}
	p := plainClaude{reads: reads, offered: map[string]bool{}}

	var kept []string
	var expiring []int // system messages that the next user message ends
	changed := false
	messages.ForEach(func(_, message gjson.Result) bool {
		raw := message.Raw
		switch message.Get("role").Str {
		case "assistant":
			p.lastTurn = message
		case "system":
			raw = p.systemMessage(message)
			if message.Get("clear_at").Str == "next_user_message" {
				expiring = append(expiring, len(kept))
			}
		default:
			p.lastTurn = message
			raw = p.userMessage(message)
			for _, i := range expiring {
				kept[i] = ""
				changed = true
			}
			expiring = nil
		}
		kept = append(kept, raw)
		changed = changed || raw != message.Raw
		return true
	})

	out := body
	if changed {
		out = setRaw(out, "messages", jsonArray(kept))
	}
	if p.effort != "" {
		if updated, err := sjson.SetBytes(out, "output_config.effort", p.effort); err == nil {
			out = updated
		}
	}
	return p.applyFormat(p.applyTools(out))
}

func (p *plainClaude) applyFormat(body []byte) []byte {
	format, isOld := gjson.GetBytes(body, "output_config.format"), false
	if !format.Exists() {
		format, isOld = gjson.GetBytes(body, "output_format"), true // its name in the beta
	}
	switch {
	case !format.IsObject():
		return body
	case !p.reads.OutputFormat:
		system := addInstruction(json.RawMessage(gjson.GetBytes(body, "system").Raw), formatInstruction(format))
		body = setRaw(body, "system", string(system))
	case isOld:
		body = setRaw(body, "output_config.format", format.Raw)
	default:
		return body
	}
	if isOld {
		return deleteKeys(body, "output_format")
	}
	return deleteKeys(body, "output_config.format")
}

type plainClaude struct {
	reads ProviderReads

	// offered tells for every tool that the chat names whether the model may use it now.
	offered map[string]bool
	defined []gjson.Result // tools whose definition is inside the chat

	lastTurn   gjson.Result // the last message that is not a system message
	effort     string       // the effort of the next answer, if the chat changes it
	nextEffort string       // starts with the next new input
}

func (p *plainClaude) userMessage(message gjson.Result) string {
	if p.nextEffort != "" && hasNewInput(message) {
		p.effort, p.nextEffort = p.nextEffort, ""
	}
	if !mayHoldClaudeParts(message.Raw) {
		return message.Raw
	}
	content := message.Get("content")
	blocks := p.blocks(content)
	if blocks == content.Raw {
		return message.Raw
	}
	return string(setRaw([]byte(message.Raw), "content", blocks))
}

// mayHoldClaudeParts is a quick look that saves reading long tool results.
func mayHoldClaudeParts(message string) bool {
	for _, kind := range []string{`"tool_reference"`, `"image"`, `"document"`, `"search_result"`} {
		if strings.Contains(message, kind) {
			return true
		}
	}
	return false
}

// hasNewInput tells whether a turn is from the user and holds more than tool results.
func hasNewInput(turn gjson.Result) bool {
	if turn.Get("role").Str != "user" {
		return false
	}
	content := turn.Get("content")
	if !content.IsArray() {
		return true
	}
	newInput := false
	content.ForEach(func(_, block gjson.Result) bool {
		newInput = block.Get("type").Str != "tool_result"
		return !newInput
	})
	return newInput
}

func (p *plainClaude) systemMessage(message gjson.Result) string {
	if effort := message.Get("output_config.effort").Str; effort != "" {
		if hasNewInput(p.lastTurn) {
			p.effort, p.nextEffort = effort, ""
		} else {
			p.nextEffort = effort
		}
	}

	content := message.Get("content")
	blocks := p.blocks(content)
	if content.IsArray() && blocks == "[]" || content.Str == "" && !content.IsArray() {
		return ""
	}
	if p.reads.SystemMessages {
		if blocks == content.Raw {
			return message.Raw
		}
		return string(setRaw([]byte(message.Raw), "content", blocks))
	}

	text := content.Str
	if content.IsArray() {
		var texts []string
		gjson.Get(blocks, "#.text").ForEach(func(_, t gjson.Result) bool {
			if t.Str != "" {
				texts = append(texts, t.Str)
			}
			return true
		})
		text = strings.Join(texts, "\n\n")
	}
	if text == "" {
		return ""
	}
	if !strings.HasPrefix(text, "<system-reminder>") {
		text = "<system-reminder>\n" + text + "\n</system-reminder>"
	}
	return `{"role":"user","content":` + jsonString(text) + `}`
}

// blocks returns the content of a message or of a tool result with plain blocks only.
func (p *plainClaude) blocks(content gjson.Result) string {
	if !content.IsArray() {
		return content.Raw
	}
	var list, found []string
	changed := false
	addFound := func() {
		if len(found) > 0 {
			list = append(list, textBlock("Tools loaded and ready to use: "+strings.Join(found, ", ")))
			found = nil
		}
	}
	content.ForEach(func(_, block gjson.Result) bool {
		kind := block.Get("type").Str
		if kind == "tool_reference" {
			if name := block.Get("tool_name").Str; name != "" {
				p.offered[name] = true
				found = append(found, name)
			}
			changed = true
			return true
		}
		addFound()
		plain := []string{block.Raw}
		switch kind {
		case "tool_result":
			result := block.Get("content")
			if blocks := labelMedia(p.blocks(result)); blocks != result.Raw {
				plain[0] = string(setRaw([]byte(block.Raw), "content", blocks))
			}
		case "search_result":
			plain[0] = textBlock(tagged("search_result", joinedText(block.Get("content")), block, "title", "source"))
		case "document":
			plain = p.document(block)
		case "image":
			plain[0] = p.image(block)
		case "tool_addition", "tool_removal":
			p.changeTool(kind == "tool_addition", block.Get("tool"))
			plain = nil
		}
		changed = changed || len(plain) != 1 || plain[0] != block.Raw
		list = append(list, plain...)
		return true
	})
	addFound()
	if !changed {
		return content.Raw
	}
	return jsonArray(list)
}

func (p *plainClaude) document(block gjson.Result) []string {
	source := block.Get("source")
	switch source.Get("type").Str {
	case "text":
		return []string{textBlock(tagged("document", source.Get("data").Str, block, "title", "context"))}
	case "content":
		content := source.Get("content")
		if !content.IsArray() {
			return []string{textBlock(tagged("document", content.Str, block, "title", "context"))}
		}
		parts := []string{textBlock(openTag("document", block, "title", "context"))}
		content.ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").Str == "image" {
				parts = append(parts, p.image(part))
			} else {
				parts = append(parts, part.Raw)
			}
			return true
		})
		return append(parts, textBlock("</document>"))
	case "base64":
		if !p.reads.PDF {
			return []string{textBlock("[" + strings.TrimSpace("PDF "+quoted(block.Get("title").Str)) +
				" is not shown: this model cannot read PDF files here. Use its text, or pictures of its pages, instead.]")}
		}
		if block.Get("context").Str != "" {
			file := string(deleteKeys([]byte(block.Raw), "context"))
			return []string{textBlock(openTag("document", block, "title", "context")), file, textBlock("</document>")}
		}
	case "url":
		if !p.reads.PDF || !p.reads.URLs {
			return []string{textBlock("[PDF at " + source.Get("url").Str + " is not shown: this model cannot open it from here.]")}
		}
	case "file":
		return []string{storedFile(source)}
	}
	return []string{block.Raw}
}

func (p *plainClaude) image(block gjson.Result) string {
	source := block.Get("source")
	switch source.Get("type").Str {
	case "url":
		if !p.reads.URLs {
			return textBlock("[Picture at " + source.Get("url").Str + " is not shown: this model cannot open it from here.]")
		}
	case "file":
		return storedFile(source)
	}
	return block.Raw
}

// labelMedia adds a text to a tool result that has only pictures or files. The
// converters put these behind the result, which would look empty by itself.
func labelMedia(content string) string {
	hasText, hasMedia := false, false
	if strings.HasPrefix(content, "[") {
		gjson.Parse(content).ForEach(func(_, block gjson.Result) bool {
			hasText = block.Get("text").Str != ""
			hasMedia = true
			return !hasText
		})
	}
	if hasText || !hasMedia {
		return content
	}
	return "[" + textBlock("(see attachment)") + "," + content[1:]
}

// storedFile stands for a file that the client uploaded to Anthropic.
func storedFile(source gjson.Result) string {
	return textBlock("[File " + source.Get("file_id").Str + " is not shown: it is stored at Anthropic, and this model cannot open it.]")
}

func (p *plainClaude) changeTool(add bool, tool gjson.Result) {
	if definition := tool.Get("definition"); add && definition.IsObject() {
		p.defined = append(p.defined, definition)
		p.offered[definition.Get("name").Str] = !definition.Get("defer_loading").Bool()
		return
	}
	name := tool.Get("name").Str
	if tool.Type == gjson.String {
		name = tool.Str
	}
	p.offered[name] = add
}

// applyTools leaves the tools that the model may use now.
func (p *plainClaude) applyTools(body []byte) []byte {
	declared := gjson.GetBytes(body, "tools")
	tools := declared.Array()
	for _, definition := range p.defined {
		name, known := definition.Get("name").Str, false
		for i := range tools {
			if tools[i].Get("name").Str == name {
				tools[i], known = definition, true
			}
		}
		if !known {
			tools = append(tools, definition)
		}
	}

	// With Anthropic's own tool search the model finds hidden tools on their servers.
	// No other provider has that search, so it needs all tools at once.
	searchable := true
	for _, tool := range tools {
		searchable = searchable && !strings.HasPrefix(tool.Get("type").Str, "tool_search_tool_")
	}
	var kept []string
	names := map[string]bool{}
	changed := len(p.defined) > 0
	for _, tool := range tools {
		name, hidden := tool.Get("name").Str, tool.Get("defer_loading").Bool()
		offered, named := p.offered[name]
		if !named {
			offered = !searchable || !hidden
		}
		if !offered || runsAtAnthropic(tool.Get("type").Str) {
			changed = true
			continue
		}
		raw := tool.Raw
		if hidden {
			raw = string(deleteKeys([]byte(raw), "defer_loading"))
			changed = true
		}
		kept = append(kept, raw)
		names[name] = true
	}
	if changed {
		if len(kept) == 0 {
			return deleteKeys(body, "tools", "tool_choice")
		}
		body = setRaw(body, "tools", jsonArray(kept))
	}
	if choice := gjson.GetBytes(body, "tool_choice"); choice.Get("type").Str == "tool" && !names[choice.Get("name").Str] {
		body = deleteKeys(body, "tool_choice")
	}
	return body
}

// runsAtAnthropic tells whether a tool works only on Anthropic's servers. Web search
// is missing here, because the converters use the provider's own search for it.
func runsAtAnthropic(toolType string) bool {
	for _, prefix := range []string{"web_fetch_", "code_execution_", "tool_search_tool_", "advisor_", "mcp_toolset"} {
		if strings.HasPrefix(toolType, prefix) {
			return true
		}
	}
	return false
}

// joinedText returns the text of a string or of text blocks.
func joinedText(content gjson.Result) string {
	if !content.IsArray() {
		return content.Str
	}
	var texts []string
	content.ForEach(func(_, block gjson.Result) bool {
		if text := block.Get("text").Str; text != "" {
			texts = append(texts, text)
		}
		return true
	})
	return strings.Join(texts, "\n")
}

func tagged(name, text string, block gjson.Result, attributes ...string) string {
	return openTag(name, block, attributes...) + "\n" + text + "\n</" + name + ">"
}

func openTag(name string, block gjson.Result, attributes ...string) string {
	tag := "<" + name
	for _, attribute := range attributes {
		if value := block.Get(attribute).Str; value != "" {
			tag += " " + attribute + "=" + quoted(value)
		}
	}
	return tag + ">"
}

func quoted(text string) string {
	if text == "" {
		return ""
	}
	return `"` + strings.ReplaceAll(text, `"`, "'") + `"`
}

// pdfFileName returns the name under which a PDF is sent. OpenAI requires one that
// ends in .pdf.
func pdfFileName(title string) string {
	name := path.Base(strings.TrimSpace(title))
	if name == "." || name == "/" {
		return "document.pdf"
	}
	if !strings.EqualFold(path.Ext(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

func textBlock(text string) string {
	return `{"type":"text","text":` + jsonString(text) + `}`
}

func jsonString(text string) string {
	return string(gjson.AppendJSONString(nil, text))
}

// jsonArray leaves out empty values.
func jsonArray(values []string) string {
	size := 2
	for _, value := range values {
		size += len(value) + 1
	}
	var array strings.Builder
	array.Grow(size)
	_ = array.WriteByte('[')
	for _, value := range values {
		if value == "" {
			continue
		}
		if array.Len() > 1 {
			_ = array.WriteByte(',')
		}
		_, _ = array.WriteString(value)
	}
	_ = array.WriteByte(']')
	return array.String()
}

func setRaw(body []byte, key, value string) []byte {
	updated, err := sjson.SetRawBytes(body, key, []byte(value))
	if err != nil {
		return body
	}
	return updated
}

func deleteKeys(body []byte, keys ...string) []byte {
	for _, key := range keys {
		if updated, err := sjson.DeleteBytes(body, key); err == nil {
			body = updated
		}
	}
	return body
}
