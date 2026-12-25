package gemini

import "slices"

// ToolMode translates Claude's tool_choice: the mode for function calls and the functions
// that it is limited to. The mode is empty if the model may decide for itself. That is
// also the case for a forced web search, because Google offers no way to force its own.
func ToolMode(toolChoice any, functions []string) (mode string, only []string) {
	choice, _ := toolChoice.(map[string]any)
	switch choice["type"] {
	case "none":
		return "NONE", nil
	case "any":
		if len(functions) > 0 {
			return "ANY", nil
		}
	case "tool":
		if name, _ := choice["name"].(string); slices.Contains(functions, name) {
			return "ANY", []string{name}
		}
	}
	return "", nil
}
