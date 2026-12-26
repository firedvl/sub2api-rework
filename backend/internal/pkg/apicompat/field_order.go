package apicompat

import (
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// KeepFieldOrder puts the fields of tools and answer formats back into the order that the
// client chose. A model writes them in the order in which it reads them: a reason before
// the verdict, the old text before the new one. Every step that decodes a request into
// Go's maps sorts them by name instead.
func KeepFieldOrder(request, client []byte) []byte {
	orders := fieldOrders{}
	gjson.ParseBytes(client).ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "tools", "functions", "text", "response_format", "output_config", "output_format":
			orders.learn(value)
		case "input": // Codex also adds tools inside the chat
			if strings.Contains(value.Raw, `"additional_tools"`) {
				orders.learn(value.Get("#.tools"))
			}
		}
		return true
	})
	if len(orders) == 0 {
		return request
	}

	restored := map[string]string{}
	gjson.ParseBytes(request).ForEach(func(key, value gjson.Result) bool {
		if key.Str == "tools" || key.Str == "text" {
			if raw, changed := orders.restore(value); changed {
				restored[key.Str] = raw
			}
		}
		return true
	})
	for key, raw := range restored {
		request = setRaw(request, key, raw)
	}
	return request
}

// fieldOrders has the names of each group of fields in the client's order. Its key is the
// same names sorted, because tools may get another name or place on the way.
type fieldOrders map[string][]string

func sortedKey(names []string) string {
	names = slices.Clone(names)
	slices.Sort(names)
	return strings.Join(names, "\x00")
}

// learn remembers groups that are not sorted by name anyway.
func (o fieldOrders) learn(node gjson.Result) {
	node.ForEach(func(key, value gjson.Result) bool {
		if !strings.Contains(value.Raw, `"properties"`) && key.Str != "properties" {
			return true
		}
		if key.Str == "properties" && value.IsObject() {
			var names []string
			value.ForEach(func(name, _ gjson.Result) bool {
				names = append(names, name.Str)
				return true
			})
			if !slices.IsSorted(names) {
				if sorted := sortedKey(names); o[sorted] == nil {
					o[sorted] = names
				}
			}
		}
		o.learn(value)
		return true
	})
}

func (o fieldOrders) restore(node gjson.Result) (raw string, changed bool) {
	if !strings.Contains(node.Raw, `"properties"`) || !node.IsObject() && !node.IsArray() {
		return node.Raw, false
	}
	var names, members []string
	node.ForEach(func(key, value gjson.Result) bool {
		member, memberChanged := o.restore(value)
		if key.Str == "properties" && value.IsObject() {
			if sorted, ok := o.sort(gjson.Parse(member)); ok {
				member, memberChanged = sorted, true
			}
		}
		changed = changed || memberChanged
		names, members = append(names, key.Raw), append(members, member)
		return true
	})
	if !changed {
		return node.Raw, false
	}
	return written(names, members, node.IsArray()), true
}

// sort returns the fields in the client's order, or false if they need no change.
func (o fieldOrders) sort(fields gjson.Result) (string, bool) {
	var names []string
	raws := map[string]string{}
	fields.ForEach(func(name, field gjson.Result) bool {
		names = append(names, name.Str)
		raws[name.Str] = field.Raw
		return true
	})
	wanted := o[sortedKey(names)]
	if wanted == nil || slices.Equal(wanted, names) || len(raws) != len(wanted) {
		return "", false
	}
	var keys, members []string
	for _, name := range wanted {
		keys, members = append(keys, jsonString(name)), append(members, raws[name])
	}
	return written(keys, members, false), true
}

func written(keys, values []string, isList bool) string {
	var out strings.Builder
	brackets := "{}"
	if isList {
		brackets = "[]"
	}
	_ = out.WriteByte(brackets[0])
	for i, value := range values {
		if i > 0 {
			_ = out.WriteByte(',')
		}
		if !isList {
			_, _ = out.WriteString(keys[i])
			_ = out.WriteByte(':')
		}
		_, _ = out.WriteString(value)
	}
	_ = out.WriteByte(brackets[1])
	return out.String()
}
