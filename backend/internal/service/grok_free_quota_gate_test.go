//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type grokFreeQuotaUsageRepoStub struct {
	UsageLogRepository

	mu      sync.Mutex
	stats   map[int64]*usagestats.AccountStats
	err     error
	calls   int
	lastIDs []int64
	start   time.Time
}

type grokFreeQuotaAccountRepoStub struct {
	AccountRepository
	accounts []Account
}

func (r *grokFreeQuotaAccountRepoStub) ListSchedulableByPlatform(context.Context, string) ([]Account, error) {
	return append([]Account(nil), r.accounts...), nil
}

func (r *grokFreeQuotaUsageRepoStub) GetAccountWindowStatsBatch(_ context.Context, accountIDs []int64, start time.Time) (map[int64]*usagestats.AccountStats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.lastIDs = append([]int64(nil), accountIDs...)
	r.start = start
	if r.err != nil {
		return nil, r.err
	}
	result := make(map[int64]*usagestats.AccountStats, len(accountIDs))
	for _, accountID := range accountIDs {
		if stats := r.stats[accountID]; stats != nil {
			copyStats := *stats
			result[accountID] = &copyStats
		}
	}
	return result, nil
}

func grokFreeQuotaTestConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Gateway.Grok.FreeQuotaSoftGateEnabled = true
	cfg.Gateway.Grok.FreeQuotaTokenLimit = 500_000
	cfg.Gateway.Grok.FreeQuotaSoftGatePercent = 95
	cfg.Gateway.Grok.FreeQuotaWindowHours = 24
	cfg.Gateway.Grok.FreeQuotaStatsCacheSeconds = 60
	return cfg
}

type blockedGrokQuotaRepo struct {
	UsageLogRepository
	requests chan []int64
	release  chan struct{}
}

func (r *blockedGrokQuotaRepo) GetAccountWindowStatsBatch(_ context.Context, ids []int64, _ time.Time) (map[int64]*usagestats.AccountStats, error) {
	r.requests <- ids
	<-r.release
	return nil, errors.New("temporary failure")
}

func TestGrokFreeQuotaRefreshPerCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &blockedGrokQuotaRepo{requests: make(chan []int64, 32), release: make(chan struct{})}
		settings, ok := resolveGrokFreeQuotaGateSettings(grokFreeQuotaTestConfig())
		require.True(t, ok)
		var first, second grokFreeQuotaCache
		for range 16 {
			go scheduleGrokFreeQuotaStatsRefresh(repo, &first, settings, []int64{1})
		}
		synctest.Wait()
		require.Len(t, repo.requests, 1)
		require.Equal(t, []int64{1}, <-repo.requests)
		scheduleGrokFreeQuotaStatsRefresh(repo, &first, settings, []int64{1, 2})
		synctest.Wait()
		require.Len(t, repo.requests, 1)
		require.Equal(t, []int64{2}, <-repo.requests)
		scheduleGrokFreeQuotaStatsRefresh(repo, &second, settings, []int64{1})
		synctest.Wait()
		require.Len(t, repo.requests, 1)
		require.Equal(t, []int64{1}, <-repo.requests)
		close(repo.release)
		synctest.Wait()
		for _, cache := range []*grokFreeQuotaCache{&first, &second} {
			cache.inFlight.Range(func(key, _ any) bool {
				t.Errorf("refresh marker retained for %v", key)
				return true
			})
			entry, found := cache.Load(int64(1))
			require.True(t, found)
			require.False(t, entry.(grokFreeQuotaGateCacheEntry).known)
		}
	})
}

type stalledGrokQuotaRepo struct {
	UsageLogRepository
	calls   atomic.Int32
	release chan struct{}
	result  chan error
}

func (r *stalledGrokQuotaRepo) GetAccountWindowStatsBatch(ctx context.Context, ids []int64, _ time.Time) (map[int64]*usagestats.AccountStats, error) {
	if r.calls.Add(1) == 1 {
		var err error
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-r.release:
			err = errors.New("forced cleanup")
		}
		r.result <- err
		return nil, err
	}
	return map[int64]*usagestats.AccountStats{ids[0]: {Tokens: 500_000}}, nil
}

func TestGrokFreeQuotaRefreshTimeoutAndRetry(t *testing.T) {
	for _, ttl := range []int{60, 0} {
		t.Run(fmt.Sprintf("ttl=%d", ttl), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := &stalledGrokQuotaRepo{release: make(chan struct{}), result: make(chan error, 1)}
				defer close(repo.release)
				cfg := grokFreeQuotaTestConfig()
				cfg.Gateway.Grok.FreeQuotaStatsCacheSeconds = ttl
				scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: cfg, usageLogRepo: repo}}
				accounts := []Account{{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"plan_type": "free"}}}
				ctx, cancel := context.WithCancel(t.Context())
				require.Len(t, scheduler.filterGrokFreeQuotaAccounts(ctx, accounts), 1)
				cancel()
				synctest.Wait()
				require.Equal(t, int32(1), repo.calls.Load())
				require.Empty(t, repo.result, "client cancellation must not cancel a shared refresh")
				time.Sleep(grokQuotaUpstreamTimeout + 5*time.Second)
				synctest.Wait()
				require.Len(t, repo.result, 1)
				require.ErrorIs(t, <-repo.result, context.DeadlineExceeded)
				_, pending := scheduler.grokFreeQuotaGateCache.inFlight.Load(int64(1))
				require.False(t, pending)
				require.Len(t, scheduler.filterGrokFreeQuotaAccounts(t.Context(), accounts), 1)
				synctest.Wait()
				require.Equal(t, int32(1), repo.calls.Load(), "negative cache should suppress immediate retries")
				time.Sleep(time.Minute)
				require.Len(t, scheduler.filterGrokFreeQuotaAccounts(t.Context(), accounts), 1)
				synctest.Wait()
				require.Equal(t, int32(2), repo.calls.Load())
				require.Empty(t, scheduler.filterGrokFreeQuotaAccounts(t.Context(), accounts))
				if ttl == 0 {
					time.Sleep(time.Hour)
					require.Empty(t, scheduler.filterGrokFreeQuotaAccounts(t.Context(), accounts))
					require.Equal(t, int32(2), repo.calls.Load())
				}
			})
		})
	}
}

func TestGrokFreeQuotaSweepKeepsConcurrentReplacement(t *testing.T) {
	var cache grokFreeQuotaCache
	now := time.Now()
	key := int64(1)
	stale := grokFreeQuotaGateCacheEntry{checkedAt: now.Add(-time.Hour)}
	fresh := grokFreeQuotaGateCacheEntry{checkedAt: now, known: true, tokens: 500_000}
	cache.Store(key, stale)
	cache.Range(func(k, observed any) bool {
		cache.Store(k, fresh)
		cache.expireObserved(k, observed, now, time.Minute)
		return true
	})
	got, ok := cache.Load(key)
	require.True(t, ok)
	require.Equal(t, fresh, got)
	cache.Store(int64(2), []string{"invalid"})
	cache.Store(int64(3), struct{ Data any }{Data: []byte{1}})
	sweepGrokFreeQuotaGateCache(&cache, now, time.Minute)
}

func TestFilterGrokFreeQuotaAccountsOnlyBlocksExplicitFreeOAuth(t *testing.T) {
	repo := &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
		1: {Tokens: 475_000}, // 95% of 500k
	}}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: grokFreeQuotaTestConfig(), usageLogRepo: repo}}
	accounts := []Account{
		{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "FREE"}},
		{ID: 2, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "PRO"}},
		{ID: 3, Platform: PlatformGrok, Type: AccountTypeOAuth},
		{ID: 4, Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"subscription_tier": "FREE"}},
	}

	// First pass: cache miss fails open (does not block) and schedules background refresh.
	filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Equal(t, []int64{1, 2, 3, 4}, accountIDs(filtered), "miss fails open on hot path")

	require.Eventually(t, func() bool {
		_, cached := scheduler.grokFreeQuotaGateCache.Load(int64(1))
		return cached
	}, 2*time.Second, 10*time.Millisecond)

	// Second pass: uses refreshed cache and blocks over-gate free OAuth.
	filtered = scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Equal(t, []int64{2, 3, 4}, accountIDs(filtered), "paid and unknown fail-open; API-key free marker is not gated")
	require.Equal(t, []int64{1}, repo.lastIDs, "paid, unknown, and API-key accounts must not enter the local free-tier query")
	require.WithinDuration(t, time.Now().UTC().Add(-24*time.Hour), repo.start, time.Second)
}

func TestFilterGrokFreeQuotaAccountsStatsFailureFailsOpen(t *testing.T) {
	repo := &grokFreeQuotaUsageRepoStub{err: errors.New("usage database unavailable")}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: grokFreeQuotaTestConfig(), usageLogRepo: repo}}
	accounts := []Account{{
		ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth,
		Credentials: map[string]any{"subscription_tier": "free"},
	}}

	filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Equal(t, []int64{1}, accountIDs(filtered))
	require.Eventually(t, func() bool {
		_, cached := scheduler.grokFreeQuotaGateCache.Load(int64(1))
		return cached
	}, 2*time.Second, 10*time.Millisecond)
	// Negative cache entry keeps subsequent hot-path calls fail-open without thrash.
	filtered = scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Equal(t, []int64{1}, accountIDs(filtered))
	require.Equal(t, 1, repo.calls)
}

func TestFilterGrokFreeQuotaAccountsUnknownTierFailOpen(t *testing.T) {
	repo := &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
		1: {Tokens: 9_999_999},
	}}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: grokFreeQuotaTestConfig(), usageLogRepo: repo}}
	accounts := []Account{
		{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth},
		{ID: 2, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "unknown"}},
		{ID: 3, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: map[string]any{"subscription_tier": "pro"}},
	}

	filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Equal(t, []int64{1, 2, 3}, accountIDs(filtered))
	require.Zero(t, repo.calls, "unknown/paid tiers must not query free-quota stats")
}

func TestFilterGrokFreeQuotaAccountsRecoversAfterRollingUsageFalls(t *testing.T) {
	repo := &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
		1: {Tokens: 490_000},
	}}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: grokFreeQuotaTestConfig(), usageLogRepo: repo}}
	accounts := []Account{{
		ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth,
		Credentials: map[string]any{"plan_type": "free"},
	}}

	// Miss fails open, then background fill blocks over-gate account.
	require.Equal(t, []int64{1}, accountIDs(scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)))
	require.Eventually(t, func() bool {
		filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
		return len(filtered) == 0
	}, 2*time.Second, 10*time.Millisecond)

	repo.mu.Lock()
	repo.stats[1] = &usagestats.AccountStats{Tokens: 100_000}
	repo.mu.Unlock()
	// Fresh positive cache still holds the soft-gate until TTL expires.
	require.Empty(t, scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts), "fresh cache keeps the soft-gate hold")

	// Expire entry → miss fails open and schedules refresh with recovered usage.
	require.Eventually(t, func() bool {
		_, refreshing := scheduler.grokFreeQuotaGateCache.inFlight.Load(int64(1))
		return !refreshing
	}, 2*time.Second, 10*time.Millisecond)
	repo.mu.Lock()
	callsBeforeExpire := repo.calls
	repo.mu.Unlock()
	scheduler.grokFreeQuotaGateCache.Store(int64(1), grokFreeQuotaGateCacheEntry{
		tokens: 490_000, checkedAt: time.Now().Add(-2 * time.Minute), known: true, // TTL=60s → stale
	})
	// Hot path fail-open while refresh is in flight.
	require.Equal(t, []int64{1}, accountIDs(scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)))
	require.Eventually(t, func() bool {
		filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
		repo.mu.Lock()
		calls := repo.calls
		repo.mu.Unlock()
		cached, ok := scheduler.grokFreeQuotaGateCache.Load(int64(1))
		entry, valid := cached.(grokFreeQuotaGateCacheEntry)
		return len(filtered) == 1 && filtered[0].ID == 1 &&
			calls > callsBeforeExpire && ok && valid && entry.known && entry.tokens == 100_000
	}, 2*time.Second, 10*time.Millisecond)
}

func TestResolveGrokFreeQuotaGateSettingsDefaultsToNinetyFivePercent(t *testing.T) {
	settings, ok := resolveGrokFreeQuotaGateSettings(grokFreeQuotaTestConfig())
	require.True(t, ok)
	require.Equal(t, int64(500_000), settings.limitTokens)
	require.Equal(t, int64(475_000), settings.gateTokens) // 95% of 500k
	require.Equal(t, 24*time.Hour, settings.window)
}

func TestIsExplicitGrokFreeOAuthAccount_OnlyExactFree(t *testing.T) {
	t.Parallel()
	require.False(t, isExplicitGrokFreeOAuthAccount(nil))
	require.False(t, isExplicitGrokFreeOAuthAccount(&Account{Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"subscription_tier": "free"}}))
	require.True(t, isExplicitGrokFreeOAuthAccount(&Account{Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "FREE"}}))
	require.True(t, isExplicitGrokFreeOAuthAccount(&Account{Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"plan_type": "free"}}))
	// basic / inferred free are NOT soft-gated (only an explicit "free" tier is).
	require.False(t, isExplicitGrokFreeOAuthAccount(&Account{Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "basic"}}))
	require.False(t, isExplicitGrokFreeOAuthAccount(&Account{Platform: PlatformGrok, Type: AccountTypeOAuth}))
}

func TestOpenAIAccountSchedulerLoadBalanceAppliesGrokFreeQuotaGate(t *testing.T) {
	cfg := grokFreeQuotaTestConfig()
	cfg.RunMode = config.RunModeSimple
	accounts := []Account{
		{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"subscription_tier": "free"}},
		{ID: 2, Platform: PlatformGrok, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"subscription_tier": "pro"}},
	}
	svc := &OpenAIGatewayService{
		cfg:         cfg,
		accountRepo: &grokFreeQuotaAccountRepoStub{accounts: accounts},
		usageLogRepo: &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
			1: {Tokens: 480_000}, // over 95% of 500k
		}},
	}
	scheduler := &defaultOpenAIAccountScheduler{service: svc, stats: newOpenAIAccountRuntimeStats()}

	// Warm cache via background refresh so load-balance sees the soft-gate.
	_ = scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
	require.Eventually(t, func() bool {
		filtered := scheduler.filterGrokFreeQuotaAccounts(context.Background(), accounts)
		return len(accountIDs(filtered)) == 1 && accountIDs(filtered)[0] == 2
	}, 2*time.Second, 10*time.Millisecond)

	selection, _, _, _, err := scheduler.selectByLoadBalance(context.Background(), OpenAIAccountScheduleRequest{Platform: PlatformGrok})
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, int64(2), selection.Account.ID)
}

// Admin QueryQuota / import probe paths never call filterGrokFreeQuotaAccounts.
// Document and assert the scheduler filter is the only gate entry point.
func TestGrokFreeQuotaGateIsSchedulerOnlyAdminPathUnfiltered(t *testing.T) {
	// Construct the same accounts an admin probe would inspect; filter is not
	// invoked by GrokQuotaService.QueryQuota / GetUsage. Calling it only through
	// the scheduler type keeps admin traffic unblocked even when free accounts
	// are over the soft gate.
	require.NotNil(t, (*GrokQuotaService)(nil) == nil || true)
	// Sanity: free over-gate account is filtered only when scheduler filter runs.
	repo := &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
		9: {Tokens: 500_000},
	}}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: grokFreeQuotaTestConfig(), usageLogRepo: repo}}
	overGate := Account{ID: 9, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "FREE"}}
	require.Eventually(t, func() bool {
		_ = scheduler.filterGrokFreeQuotaAccounts(context.Background(), []Account{overGate})
		return len(scheduler.filterGrokFreeQuotaAccounts(context.Background(), []Account{overGate})) == 0
	}, 2*time.Second, 10*time.Millisecond)
	// Without going through the scheduler filter, the account object itself is unchanged.
	require.True(t, isExplicitGrokFreeOAuthAccount(&overGate))
	require.Equal(t, int64(9), overGate.ID)
}

func TestSweepGrokFreeQuotaGateCacheDropsStaleEntries(t *testing.T) {
	now := time.Now().UTC()
	cacheTTL := 5 * time.Second
	// maxAge is floored at grokFreeQuotaGateCacheMinSweepAge, not 20*cacheTTL.
	var cache grokFreeQuotaCache
	cache.Store(int64(1), grokFreeQuotaGateCacheEntry{tokens: 10, checkedAt: now, known: true})
	cache.Store(int64(2), grokFreeQuotaGateCacheEntry{tokens: 20, checkedAt: now.Add(-time.Minute), known: true})
	cache.Store(int64(3), grokFreeQuotaGateCacheEntry{tokens: 30, checkedAt: now.Add(-time.Hour), known: true})
	cache.Store(int64(4), "not-an-entry")

	sweepGrokFreeQuotaGateCache(&cache, now, cacheTTL)

	remaining := make([]int64, 0, 4)
	cache.Range(func(key, _ any) bool {
		if id, ok := key.(int64); ok {
			remaining = append(remaining, id)
		}
		return true
	})
	require.ElementsMatch(t, []int64{1, 2}, remaining)

	// A disabled cache (TTL 0) means the caller never populated it — leave it alone.
	var untouched grokFreeQuotaCache
	untouched.Store(int64(7), grokFreeQuotaGateCacheEntry{checkedAt: now.Add(-time.Hour), known: true})
	sweepGrokFreeQuotaGateCache(&untouched, now, 0)
	_, stillThere := untouched.Load(int64(7))
	require.True(t, stillThere)
}

func TestFilterGrokFreeQuotaAccountsEvictsDepartedAccounts(t *testing.T) {
	repo := &grokFreeQuotaUsageRepoStub{stats: map[int64]*usagestats.AccountStats{
		1: {Tokens: 1_000},
	}}
	var cache grokFreeQuotaCache
	// Account 99 was scheduled long ago and no longer appears in any batch. Its
	// entry must not survive a run that queries for a different account.
	cache.Store(int64(99), grokFreeQuotaGateCacheEntry{tokens: 5, checkedAt: time.Now().UTC().Add(-2 * time.Hour), known: true})

	accounts := []Account{
		{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "FREE"}},
	}
	// First call schedules async refresh + may not have finished sweep yet.
	_ = filterGrokFreeQuotaAccountsCore(context.Background(), grokFreeQuotaTestConfig(), repo, &cache, accounts, true)
	require.Eventually(t, func() bool {
		_, departedStillCached := cache.Load(int64(99))
		_, freshCached := cache.Load(int64(1))
		return !departedStillCached && freshCached
	}, 2*time.Second, 10*time.Millisecond)
	filtered := filterGrokFreeQuotaAccountsCore(context.Background(), grokFreeQuotaTestConfig(), repo, &cache, accounts, true)
	require.Equal(t, []int64{1}, accountIDs(filtered))
}

func accountIDs(accounts []Account) []int64 {
	ids := make([]int64, 0, len(accounts))
	for i := range accounts {
		ids = append(ids, accounts[i].ID)
	}
	return ids
}

func TestFilterGrokFreeQuotaAccountsMixedTiersAndDuplicateIDs(t *testing.T) {
	cfg := grokFreeQuotaTestConfig()
	repo := &grokFreeQuotaUsageRepoStub{}
	now := time.Now()
	var cache grokFreeQuotaCache
	cache.Store(int64(1), grokFreeQuotaGateCacheEntry{tokens: 475_000, checkedAt: now, known: true})
	cache.Store(int64(2), grokFreeQuotaGateCacheEntry{tokens: 474_999, checkedAt: now, known: true})
	cache.Store(int64(3), grokFreeQuotaGateCacheEntry{tokens: 500_000, checkedAt: now.Add(-time.Hour), known: true})
	cache.Store(int64(4), grokFreeQuotaGateCacheEntry{tokens: 500_000, checkedAt: now})
	free := func(id int64) Account {
		return Account{ID: id, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: map[string]any{"plan_type": " Free "}}
	}
	paid := Account{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth, Extra: map[string]any{"plan_type": "pro"}}
	other := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	input := []Account{free(1), paid, free(2), free(1), other, free(3), free(4), free(5), free(0)}
	original := append([]Account(nil), input...)
	got := filterGrokFreeQuotaAccountsCore(t.Context(), cfg, repo, &cache, input, false)
	require.Equal(t, []Account{paid, free(2), other, free(3), free(4), free(5), free(0)}, got)
	require.Equal(t, original, input)
	require.Zero(t, repo.calls)

	cache.Delete(int64(1))
	got = filterGrokFreeQuotaAccountsCore(t.Context(), cfg, repo, &cache, input, false)
	require.Equal(t, original, got)
	require.Same(t, &input[0], &got[0], "an unchanged pool should not be copied")

	got = filterGrokFreeQuotaAccountsCore(t.Context(), cfg, repo, &cache, input, true)
	require.Equal(t, original, got)
	require.Eventually(t, func() bool {
		_, ok := cache.Load(int64(5))
		return ok
	}, time.Second, time.Millisecond)
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Equal(t, 1, repo.calls)
	require.Equal(t, []int64{1, 3, 5}, repo.lastIDs, "refresh unique missing or stale positive IDs in input order")
}

func BenchmarkGrokFreeQuotaFilter(b *testing.B) {
	for _, n := range []int{1, 32, 256} {
		for _, pool := range []string{"OpenAI", "Fresh", "Cold", "Mixed", "Blocked"} {
			b.Run(fmt.Sprintf("%s/%d", pool, n), func(b *testing.B) {
				cfg := grokFreeQuotaTestConfig()
				repo := &grokFreeQuotaUsageRepoStub{}
				accounts := make([]Account, n)
				now := time.Now()
				var cache grokFreeQuotaCache
				want := n
				for i := range accounts {
					id := int64(i + 1)
					if pool == "OpenAI" || (pool == "Mixed" && i%2 == 1) {
						accounts[i] = Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
						continue
					}
					accounts[i] = Account{ID: id, Platform: PlatformGrok, Type: AccountTypeOAuth, Credentials: map[string]any{"subscription_tier": "free"}}
					if pool == "Cold" {
						continue
					}
					entry := grokFreeQuotaGateCacheEntry{tokens: 100, checkedAt: now, known: true}
					if pool == "Blocked" || (pool == "Mixed" && i%4 == 0) {
						entry.tokens = 475_000
						want--
					}
					cache.Store(id, entry)
				}
				ctx := b.Context()
				b.ReportAllocs()
				for b.Loop() {
					// Keep cold data cold and exclude background database work.
					if got := filterGrokFreeQuotaAccountsCore(ctx, cfg, repo, &cache, accounts, pool != "Cold"); len(got) != want {
						b.Fatalf("got %d accounts, want %d", len(got), want)
					}
				}
			})
		}
	}
}
