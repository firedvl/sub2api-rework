package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
)

// runtimeExtraKeys and runtimeExtraKeyPrefixes name what the gateway itself records in
// extra: cooldowns, usage readings, probe results and synced model data.
//
// Not listed are settings with similar names (openai_compact_mode, openai_responses_mode)
// and values that a caller of UpdateAccount has just measured (drive_*).
var runtimeExtraKeys = func() map[string]struct{} {
	keys := map[string]struct{}{
		modelRateLimitsKey:                       {},
		QuotaRateLimitBlockExtraKey:              {},
		"codex_usage_updated_at":                 {},
		openaiQuotaCreditsKey:                    {},
		openaiQuotaResetCreditsKey:               {},
		openAIReferralSnapshotKey:                {},
		OpenAICodexManifestSnapshotExtraKey:      {},
		openai_compat.ExtraKeyResponsesSupported: {},
		"openai_compact_supported":               {},
		"openai_compact_checked_at":              {},
		"openai_compact_last_status":             {},
		"openai_compact_last_error":              {},
		UpstreamModelInventoryExtraKey:           {},
		UpstreamModelMetadataExtraKey:            {},
		grokQuotaSnapshotExtraKey:                {},
		grokBillingExtraKey:                      {},
		grokObservedModelsExtraKey:               {},
	}
	for _, provider := range []string{PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax, PlatformOpenCodeGo} {
		for _, suffix := range []string{
			cnExtraSuffix5hUsed, cnExtraSuffix5hReset,
			cnExtraSuffixWeeklyUsed, cnExtraSuffixWeeklyReset,
			cnExtraSuffixMonthlyUsed, cnExtraSuffixMonthlyReset,
			cnExtraSuffixUsageUpdated,
			cnBalanceExtraSuffixBalance, cnBalanceExtraSuffixCurrency, cnBalanceExtraSuffixAvailable,
			cnBalanceExtraSuffixUpdated, cnBalanceExtraSuffixBalances, cnBalanceExtraSuffixLow,
		} {
			keys[cnExtraKey(provider, suffix)] = struct{}{}
		}
	}
	return keys
}()

var runtimeExtraKeyPrefixes = []string{
	"codex_primary_", "codex_secondary_", "codex_5h_", "codex_7d_",
	"session_window_", "passive_usage_",
	"grok_sched_", "grok_needs_reauth",
	antigravityForceTokenRefreshExtraKey,
}

func isRuntimeExtraKey(key string) bool {
	if _, ok := runtimeExtraKeys[key]; ok {
		return true
	}
	for _, prefix := range runtimeExtraKeyPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// keepRuntimeExtra makes the stored runtime values win over those in an edit, also when
// a value is no longer stored. The edit form sends back the extra it loaded, which misses
// everything recorded since then.
func keepRuntimeExtra(edited, stored map[string]any) {
	for key := range edited {
		if _, ok := stored[key]; !ok && isRuntimeExtraKey(key) {
			delete(edited, key)
		}
	}
	for key, value := range stored {
		if isRuntimeExtraKey(key) {
			edited[key] = value
		}
	}
}
