package httputil

import (
	"bytes"
	"errors"
)

// MaxJSONDepth is the limit of encoding/json. The gateway also reads requests with
// gjson, which calls itself for every level and has no limit of its own. A few
// megabytes of "[" overflow the stack, and that ends the whole process.
const MaxJSONDepth = 10000

// ErrJSONTooDeep is the read error of a request that is nested deeper than MaxJSONDepth.
var ErrJSONTooDeep = errors.New("JSON is nested too deeply")

// JSONTooDeep tells whether a text is JSON that is nested deeper than MaxJSONDepth.
func JSONTooDeep(text []byte) bool {
	start := bytes.TrimLeft(text, "\ufeff \t\r\n")
	if len(start) == 0 || start[0] != '{' && start[0] != '[' {
		return false // a form with files, for example
	}
	// Most requests have too few brackets to look any closer.
	if bytes.Count(text, []byte{'{'})+bytes.Count(text, []byte{'['}) <= MaxJSONDepth {
		return false
	}
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{', '[':
			depth++
			if depth > MaxJSONDepth {
				return true
			}
		case '}', ']':
			depth--
		case '"':
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		}
	}
	return false
}
