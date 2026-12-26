package claude

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Thinking says how a Claude model is told to think.
type Thinking struct {
	// NeedsBudget: thinking takes a token budget (thinking.type "enabled").
	// Later models decide themselves how much to think ("adaptive") and, from
	// 4.7 on, answer a budget with a 400.
	NeedsBudget bool
	// OnByDefault: the model thinks unless the request turns it off.
	OnByDefault bool
	// AlwaysOn: thinking cannot be turned off.
	AlwaysOn bool
}

// modelVersionRe finds tier and version in claude-opus-4-8, claude-opus-4.8,
// claude-sonnet-4-20250514 (4.0) and claude-3-5-haiku-20241022.
var modelVersionRe = regexp.MustCompile(`claude-(?:([a-z]+)-)?(\d+)(?:[-.](\d{1,2}))?(?:\D|$)`)

// ThinkingFor returns the thinking rules of a Claude model, and false for models
// of other vendors. A Claude model it does not know is treated like the newest.
//
// https://platform.claude.com/docs/en/build-with-claude/thinking/reference/configuration#thinking-types-by-model
func ThinkingFor(model string) (Thinking, bool) {
	tier, version, isClaude := modelVersion(model)
	if !isClaude {
		return Thinking{}, false
	}
	return Thinking{
		NeedsBudget: version < 406,
		OnByDefault: version >= 500,
		AlwaysOn:    tier == "fable" || tier == "mythos" || (tier != "haiku" && version >= 505),
	}, true
}

// modelVersion returns "opus" and 505 for Claude Opus 5.5, and false for models of other
// vendors. A Claude model that it does not know counts as the newest.
func modelVersion(model string) (tier string, version int, isClaude bool) {
	id := normalizeEffortModelID(model)
	if !strings.HasPrefix(id, "claude-") {
		return "", 0, false
	}
	match := modelVersionRe.FindStringSubmatch(id)
	if match == nil {
		return "", math.MaxInt, true
	}
	major, _ := strconv.Atoi(match[2])
	minor, _ := strconv.Atoi(match[3])
	return match[1], major*100 + minor, true
}
