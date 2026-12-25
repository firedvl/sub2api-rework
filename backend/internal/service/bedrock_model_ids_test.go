package service

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/stretchr/testify/require"
)

// bedrockProfiles lists the Claude models of Amazon Bedrock with the prefixes of
// their inference profiles, as published in December 2026:
// https://platform.claude.com/docs/en/build-with-claude/claude-on-amazon-bedrock-legacy#api-model-ids
// https://docs.aws.amazon.com/bedrock/latest/userguide/model-cards-anthropic.html
var bedrockProfiles = map[string]string{
	"anthropic.claude-fable-5-2":                "global us eu",
	"anthropic.claude-fable-5-1":                "global us",
	"anthropic.claude-fable-5":                  "global us",
	"anthropic.claude-opus-5-5":                 "global us eu au jp",
	"anthropic.claude-opus-5":                   "global us eu au in",
	"anthropic.claude-opus-4-8":                 "global us eu jp au",
	"anthropic.claude-opus-4-7":                 "global us eu jp au",
	"anthropic.claude-opus-4-6-v1":              "global us eu au",
	"anthropic.claude-opus-4-5-20251101-v1:0":   "global us eu",
	"anthropic.claude-opus-4-1-20250805-v1:0":   "us",
	"anthropic.claude-sonnet-5-5":               "global us ca eu au jp",
	"anthropic.claude-sonnet-5":                 "global us eu au in",
	"anthropic.claude-sonnet-4-6":               "global us eu au jp",
	"anthropic.claude-sonnet-4-5-20250929-v1:0": "global us eu au jp",
	"anthropic.claude-haiku-5-5":                "global us ca eu au jp in",
	"anthropic.claude-haiku-4-5-20251001-v1:0":  "global us eu au jp in",
}

func bedrockAccountIn(region string, forceGlobal bool, mapping map[string]any) *Account {
	account := &Account{
		Platform:    PlatformAnthropic,
		Type:        AccountTypeBedrock,
		Credentials: map[string]any{"aws_region": region},
	}
	if forceGlobal {
		account.Credentials["aws_force_global"] = "true"
	}
	if mapping != nil {
		account.Credentials["model_mapping"] = mapping
	}
	return account
}

func bedrockProfileExists(modelID string) bool {
	prefix, base, _ := strings.Cut(modelID, ".")
	return strings.Contains(" "+bedrockProfiles[base]+" ", " "+prefix+" ")
}

// A model that Amazon offers in the account's region has to be requested under
// an ID that exists there.
func TestDefaultBedrockModelsExistAtAmazon(t *testing.T) {
	regions := map[string]string{
		"us-east-1": "us", "us-west-2": "us", "ca-central-1": "us", "ca-west-1": "us",
		"eu-west-1": "eu", "eu-central-1": "eu",
		"ap-northeast-1": "jp", "ap-northeast-3": "jp",
		"ap-southeast-2": "au", "ap-southeast-4": "au",
		"ap-south-1": "in", "ap-south-2": "in",
	}
	for name, mapped := range domain.DefaultBedrockModelMapping {
		if name == "claude-opus-4-20250514" || name == "claude-sonnet-4-20250514" {
			continue // retired, no longer in Amazon's list
		}
		_, base, _ := strings.Cut(mapped, ".")
		require.Contains(t, bedrockProfiles, base, name)

		for region, prefix := range regions {
			if !bedrockProfileExists(prefix + "." + base) {
				continue // Amazon has no regional profile, only Force Global helps
			}
			modelID, ok := ResolveBedrockModelID(bedrockAccountIn(region, false, nil), name)
			require.True(t, ok, "%s in %s", name, region)
			require.True(t, bedrockProfileExists(modelID), "%s in %s became %s", name, region, modelID)
		}
		if bedrockProfileExists("global." + base) {
			modelID, ok := ResolveBedrockModelID(bedrockAccountIn("ap-southeast-1", true, nil), name)
			require.True(t, ok, name)
			require.Equal(t, "global."+base, modelID)
		}
	}
}

// The console's presets used to save IDs that Amazon does not know. Accounts that
// still have them must work without being edited.
func TestSavedBedrockPresetsAreRepaired(t *testing.T) {
	for _, saved := range []string{
		"us.anthropic.claude-opus-4-7-v1",
		"us.anthropic.claude-opus-4-8-v1",
		"us.anthropic.claude-opus-5-v1",
		"us.anthropic.claude-sonnet-5-v1",
		"anthropic.claude-fable-5",
		"anthropic.claude-fable-5-1",
		"anthropic.claude-fable-5-2",
	} {
		t.Run(saved, func(t *testing.T) {
			mapping := map[string]any{"my-model": saved}
			for _, forceGlobal := range []bool{false, true} {
				modelID, ok := ResolveBedrockModelID(bedrockAccountIn("us-east-1", forceGlobal, mapping), "my-model")
				require.True(t, ok)
				require.True(t, bedrockProfileExists(modelID), modelID)
			}
		})
	}
}

// Profile IDs an operator copies from Amazon are accepted, and the model behind
// them is recognized.
func TestBedrockProfilePrefixesAreKnown(t *testing.T) {
	for base, prefixes := range bedrockProfiles {
		for _, prefix := range strings.Fields(prefixes) {
			modelID := prefix + "." + base
			_, ok := ResolveBedrockModelID(bedrockAccountIn("us-east-1", false, map[string]any{"my-model": modelID}), "my-model")
			require.True(t, ok, modelID)
			require.Equal(t, claude.EffortLevelsForModel(base), claude.EffortLevelsForModel(modelID), modelID)
		}
	}
}
