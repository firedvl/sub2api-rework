package gemini

import (
	"slices"
	"strconv"
	"strings"
)

// efforts are the names that Claude and OpenAI use, lowest first. Google's thinking
// levels have the same names.
var efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// effortBudgets has the thinking tokens for Gemini 2.5, which knows no levels. Google's
// own OpenAI endpoint uses the same numbers:
// https://ai.google.dev/gemini-api/docs/openai#thinking
var effortBudgets = map[string]float64{"none": 0, "minimal": 1024, "low": 1024, "medium": 8192, "high": 24576, "xhigh": 32768, "max": 32768}

// thinkingRules is what a model takes. Google answers 400 to any other value.
type thinkingRules struct {
	levels               []string // lowest first, since Gemini 3
	minBudget, maxBudget float64  // tokens, on Gemini 2.5
	canStop              bool     // a budget of 0 turns thinking off
	offByDefault         bool     // thinks only with a budget
	openEnd              bool     // above maxBudget the model decides itself
}

// ThinkingConfig turns Claude's thinking and output_config.effort into the thinkingConfig
// of a Gemini model. It is nil if the client leaves the choice to the model, and for a
// model without known rules.
func ThinkingConfig(model string, thinking, outputConfig any) map[string]any {
	rules, known := thinkingRulesOf(model)
	if !known {
		return nil
	}
	setting, _ := thinking.(map[string]any)
	output, _ := outputConfig.(map[string]any)
	kind, _ := setting["type"].(string)
	budget, _ := setting["budget_tokens"].(float64)
	effort, _ := output["effort"].(string)
	wanted := kind == "enabled" || kind == "adaptive"
	if kind == "disabled" || kind == "between_tools" {
		effort = "none"
	}
	if !slices.Contains(efforts, effort) {
		effort = ""
	}

	config := map[string]any{}
	if rules.levels != nil {
		if effort == "" && wanted {
			effort = effortOfBudget(budget)
		}
		// A name like gemini-3.1-pro-low, which Antigravity uses, is a choice too. Claude
		// Code always sends an effort, so the lower one of both counts.
		if named := model[strings.LastIndex(model, "-")+1:]; slices.Contains(efforts, named) &&
			(effort == "" && wanted || slices.Index(efforts, named) < slices.Index(efforts, effort)) {
			effort = named
		}
		if effort != "" {
			config["thinkingLevel"] = rules.level(effort)
		}
	} else if effort != "" || wanted && budget > 0 {
		if effort != "" {
			budget = effortBudgets[effort]
		}
		switch {
		case rules.openEnd && budget > rules.maxBudget:
			budget = -1
		case effort != "none" || !rules.canStop:
			budget = max(rules.minBudget, min(budget, rules.maxBudget))
		}
		config["thinkingBudget"] = int(budget)
	}
	if wanted && effort != "none" && setting["display"] != "omitted" && (len(config) > 0 || !rules.offByDefault) {
		config["includeThoughts"] = true
	}
	if len(config) == 0 {
		return nil
	}
	return config
}

// effortOfBudget returns the effort that stands for a budget.
func effortOfBudget(budget float64) string {
	switch {
	case budget > effortBudgets["medium"]:
		return "high"
	case budget > effortBudgets["low"]:
		return "medium"
	case budget > 0:
		return "low"
	}
	return ""
}

// level returns the lowest level that is not below the effort, or else the highest.
func (r thinkingRules) level(effort string) string {
	for _, level := range r.levels {
		if slices.Index(efforts, level) >= slices.Index(efforts, effort) {
			return level
		}
	}
	return r.levels[len(r.levels)-1]
}

// thinkingRulesOf knows the models of December 2026:
// https://ai.google.dev/gemini-api/docs/thinking
func thinkingRulesOf(model string) (rules thinkingRules, known bool) {
	name, isGemini := strings.CutPrefix(strings.TrimPrefix(strings.ToLower(model), "models/"), "gemini-")
	if !isGemini {
		return rules, false
	}
	for _, kind := range []string{"image", "tts", "audio", "live", "embedding"} {
		if strings.Contains(name, kind) {
			return rules, false
		}
	}
	is := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
	}
	switch {
	case is("2.5-pro"):
		return thinkingRules{minBudget: 128, maxBudget: 32768}, true
	case is("2.5-flash-lite"):
		return thinkingRules{minBudget: 512, maxBudget: 24576, canStop: true, offByDefault: true}, true
	case is("2.5-flash"):
		return thinkingRules{minBudget: 1, maxBudget: 24576, canStop: true}, true
	case is("pro-agent"):
		// Gemini 3.1 Pro (High) on Antigravity. Its app sends budgets: 1001 for low, 10001 for high.
		return thinkingRules{minBudget: 1001, maxBudget: 8192, openEnd: true}, true
	case is("3-pro"):
		return thinkingRules{levels: []string{"low", "high"}}, true
	case is("3-flash", "3.1-flash", "3.5-flash", "3.6-flash"):
		return thinkingRules{levels: []string{"minimal", "low", "medium", "high"}}, true
	case is("4-neon", "4-hydrogen"):
		return thinkingRules{levels: []string{"low", "medium", "high", "xhigh"}}, true
	case is("helium"):
		return thinkingRules{levels: []string{"minimal", "low", "medium", "high", "xhigh"}}, true
	case is("pro-latest", "flash-latest", "flash-lite-latest"), generation(name) >= 3:
		// All others take these three, so a newer model probably does too.
		return thinkingRules{levels: []string{"low", "medium", "high"}}, true
	}
	return rules, false
}

// generation returns the 3 of "3.1-pro-preview", or 0.
func generation(name string) int {
	version, _, _ := strings.Cut(name, "-")
	major, _, _ := strings.Cut(version, ".")
	n, _ := strconv.Atoi(major)
	return n
}
