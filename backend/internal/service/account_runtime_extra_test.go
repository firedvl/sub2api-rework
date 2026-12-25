//go:build unit

package service

import (
	"context"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/stretchr/testify/require"
)

// recordedExtraRepo keeps every value that a gateway component writes to extra.
type recordedExtraRepo struct {
	mockAccountRepoForGemini
	extra map[string]any
}

func (r *recordedExtraRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	maps.Copy(r.extra, updates)
	return nil
}

// gatewayRecordedExtra collects what the gateway records on accounts while it runs. The
// values come from the code that writes them, so that a renamed key fails the tests below.
func gatewayRecordedExtra(t *testing.T) map[string]any {
	t.Helper()
	ctx, now := context.Background(), time.Now()
	repo := &recordedExtraRepo{extra: map[string]any{
		modelRateLimitsKey:                       map[string]any{"claude-opus-5-6": map[string]any{"rate_limit_reset_at": "2099-01-01T00:00:00Z"}},
		QuotaRateLimitBlockExtraKey:              newOpenAIQuotaRateLimitBlock("test", map[string]float64{"5h": 100}),
		openaiQuotaCreditsKey:                    "snapshot",
		openaiQuotaResetCreditsKey:               "snapshot",
		openAIReferralSnapshotKey:                "snapshot",
		OpenAICodexManifestSnapshotExtraKey:      "snapshot",
		grokQuotaSnapshotExtraKey:                "snapshot",
		grokBillingExtraKey:                      "snapshot",
		grokObservedModelsExtraKey:               "snapshot",
		openai_compat.ExtraKeyResponsesSupported: false,
	}}

	percent, seconds, minutes := 97.0, 600, 300
	maps.Copy(repo.extra, buildCodexUsageExtraUpdates(&OpenAICodexUsageSnapshot{
		PrimaryUsedPercent: &percent, PrimaryResetAfterSeconds: &seconds, PrimaryWindowMinutes: &minutes,
		SecondaryUsedPercent: &percent, SecondaryResetAfterSeconds: &seconds, SecondaryWindowMinutes: &minutes,
		PrimaryOverSecondaryPercent: &percent,
	}, now))
	maps.Copy(repo.extra, buildOpenAICompactProbeExtraUpdates(&http.Response{StatusCode: http.StatusOK}, nil, nil, true, now))
	limit, remaining, reset := int64(100), int64(1), now.Add(time.Hour).Unix()
	maps.Copy(repo.extra, buildGrokSchedulerExtraUpdates(&xai.QuotaSnapshot{
		Requests: &xai.QuotaWindow{Limit: &limit, Remaining: &remaining, ResetUnix: &reset},
	}))
	clearGrokNeedsReauthExtra(ctx, repo, 1)
	maps.Copy(repo.extra, antigravityForceTokenRefreshExtra("test"))
	for _, provider := range []string{PlatformKimi, PlatformZhipu, PlatformMiniMax, PlatformOpenCodeGo} {
		maps.Copy(repo.extra, cnQuotaExtraUpdates(provider, []CNQuotaTier{
			{Window: "5h", UsedPercent: 97, ResetAt: "2099-01-01T00:00:00Z"},
			{Window: "weekly", UsedPercent: 97, ResetAt: "2099-01-01T00:00:00Z"},
			{Window: "monthly", UsedPercent: 97, ResetAt: "2099-01-01T00:00:00Z"},
		}, now))
	}
	for _, suffix := range []string{cnBalanceExtraSuffixBalance, cnBalanceExtraSuffixCurrency, cnBalanceExtraSuffixAvailable,
		cnBalanceExtraSuffixUpdated, cnBalanceExtraSuffixBalances, cnBalanceExtraSuffixLow} {
		repo.extra[cnExtraKey(PlatformDeepseek, suffix)] = "recorded"
	}

	headers := http.Header{}
	for _, window := range []string{"5h", "7d", "7d_oi", "7d_sonnet"} {
		headers.Set("anthropic-ratelimit-unified-"+window+"-utilization", "0.97")
		headers.Set("anthropic-ratelimit-unified-"+window+"-reset", "4070908800")
	}
	(&RateLimitService{accountRepo: repo}).samplePassiveUsageFromHeaders(ctx, &Account{ID: 1}, headers)

	synced := &Account{}
	synced.SetUpstreamModelInventorySnapshot(UpstreamModelInventorySnapshot{Models: []string{"claude-opus-5-6"}})
	synced.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Source: "test"})
	maps.Copy(repo.extra, synced.Extra)

	return repo.extra
}

func editExtra(t *testing.T, stored, edited map[string]any) map[string]any {
	t.Helper()
	repo := &updateAccountOveragesRepoStub{account: &Account{
		ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Extra: stored,
	}}
	_, err := (&adminServiceImpl{accountRepo: repo}).UpdateAccount(context.Background(), 1, &UpdateAccountInput{Extra: edited})
	require.NoError(t, err)
	return repo.account.Extra
}

// The edit form sends back the extra it loaded. While it was open, the gateway recorded a
// cooldown, new readings, or the models that the form's own sync button fetched.
func TestUpdateAccount_KeepsWhatTheGatewayRecordedMeanwhile(t *testing.T) {
	recorded := gatewayRecordedExtra(t)
	stored := maps.Clone(recorded)
	stored["max_sessions"] = 3

	saved := editExtra(t, stored, map[string]any{"base_rpm": 20})

	for key, value := range recorded {
		require.Equal(t, value, saved[key], key)
	}
	require.Equal(t, 20, saved["base_rpm"])
	require.NotContains(t, saved, "max_sessions", "settings still belong to the form")
}

// The other way around: a cooldown that ended while the form was open must not return.
func TestUpdateAccount_DoesNotBringBackWhatTheGatewayRemoved(t *testing.T) {
	saved := editExtra(t, map[string]any{"base_rpm": 10}, gatewayRecordedExtra(t))

	require.Empty(t, saved)
}

func TestUpdateAccount_StillEditsSettingsThatLookLikeReadings(t *testing.T) {
	settings := map[string]any{
		"openai_compact_mode": "force_on", "openai_responses_mode": "force_responses", "privacy_mode": PrivacyModeTrainingOff,
		"codex_cli_only": true, "codex_fingerprint_mode": "device", "window_cost_limit": 5.0, "session_idle_timeout_minutes": 5,
		"drive_storage_usage": 7, grokClientToolCacheOptInExtraKey: true,
	}
	saved := editExtra(t, map[string]any{"openai_compact_mode": "force_off", "drive_storage_usage": 1}, maps.Clone(settings))
	require.Equal(t, settings, saved)
}
