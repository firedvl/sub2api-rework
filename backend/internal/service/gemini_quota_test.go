//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// config.example.yaml used to set both LEGACY and PRO, which name the same tier.
func TestGeminiQuotaOverridesForOneTierDoNotDependOnMapOrder(t *testing.T) {
	int64Ptr := func(v int64) *int64 { return &v }
	minutes := func(v int) *int { return &v }

	for range 50 {
		policy := newGeminiQuotaPolicy()
		policy.ApplyOverrides(map[string]config.GeminiTierQuotaConfig{
			"legacy": {ProRPD: int64Ptr(50), CooldownMinutes: minutes(30)},
			"pro":    {ProRPD: int64Ptr(1500), CooldownMinutes: minutes(5)},
		})
		quota, ok := policy.QuotaForTier(GeminiTierGCPStandard)
		require.True(t, ok)
		require.Equal(t, int64(1500), quota.SharedRPD)
		require.Equal(t, 5*time.Minute, policy.CooldownForTier(GeminiTierGCPStandard))

		policy.ApplyQuotaRulesOverrides(map[string]geminiQuotaRuleOverride{
			"STANDARD":     {SharedRPD: int64Ptr(50)},
			"gcp_standard": {SharedRPD: int64Ptr(700)},
			"PRO":          {SharedRPD: int64Ptr(1500)},
		})
		quota, _ = policy.QuotaForTier(GeminiTierGCPStandard)
		require.Equal(t, int64(700), quota.SharedRPD, "the current tier name wins over old names")
	}
}
