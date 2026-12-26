//go:build unit

package service

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type shutdownPlanRepo struct {
	ScheduledTestPlanRepository
	scans     atomic.Int32
	claims    atomic.Int32
	release   chan struct{}
	blockScan bool
}

func (r *shutdownPlanRepo) ListDue(ctx context.Context, _ time.Time) ([]*ScheduledTestPlan, error) {
	r.scans.Add(1)
	if r.blockScan {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if r.release == nil {
		return nil, nil
	}
	plans := make([]*ScheduledTestPlan, scheduledTestDefaultMaxWorkers*3)
	for i := range plans {
		plans[i] = &ScheduledTestPlan{ID: int64(i + 1), CronExpression: "* * * * *"}
	}
	return plans, nil
}

func (r *shutdownPlanRepo) ClaimDue(_ context.Context, _ int64, _, _ time.Time) (bool, error) {
	r.claims.Add(1)
	<-r.release
	return false, nil
}

func TestScheduledTest_StopDuringDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plans := &shutdownPlanRepo{}
		runner := NewScheduledTestRunnerService(plans, nil, nil, nil, nil)
		runner.Start()
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		require.Zero(t, plans.scans.Load())
		start := time.Now()
		runner.Stop()
		elapsed := time.Since(start)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Zero(t, elapsed, "stop should interrupt the ten-second delay")
		assert.Zero(t, plans.scans.Load(), "a stopped runner must not query storage")
	})
}

func TestScheduledTest_StopDuringQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plans := &shutdownPlanRepo{blockScan: true}
		runner := NewScheduledTestRunnerService(plans, nil, nil, nil, nil)
		runner.Start()
		time.Sleep(time.Minute + 10*time.Second)
		synctest.Wait()
		require.Equal(t, int32(1), plans.scans.Load())
		start := time.Now()
		runner.Stop()
		require.Zero(t, time.Since(start))
	})
}

func TestScheduledTest_StopDuringDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plans := &shutdownPlanRepo{release: make(chan struct{})}
		runner := NewScheduledTestRunnerService(plans, nil, nil, nil, nil)
		runner.Start()
		time.Sleep(time.Minute + 9*time.Second)
		synctest.Wait()
		require.Zero(t, plans.scans.Load())
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, int32(1), plans.scans.Load())
		require.Equal(t, int32(scheduledTestDefaultMaxWorkers), plans.claims.Load())
		stopped := make(chan struct{})
		go func() { runner.Stop(); close(stopped) }()
		synctest.Wait()
		close(plans.release)
		<-stopped
		synctest.Wait()
		require.Equal(t, int32(scheduledTestDefaultMaxWorkers), plans.claims.Load(), "do not claim queued plans on shutdown")
	})
}

// scheduledPlanTable keeps one plan the way the database does.
type scheduledPlanTable struct {
	ScheduledTestPlanRepository
	mu   sync.Mutex
	plan ScheduledTestPlan
}

func (r *scheduledPlanTable) ListDue(ctx context.Context, now time.Time) ([]*ScheduledTestPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plan.NextRunAt.After(now) {
		return nil, ctx.Err()
	}
	plan := r.plan
	return []*ScheduledTestPlan{&plan}, ctx.Err()
}

func (r *scheduledPlanTable) ClaimDue(ctx context.Context, _ int64, now, nextRunAt time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil || r.plan.NextRunAt.After(now) {
		return false, err
	}
	r.plan.LastRunAt, r.plan.NextRunAt = &now, &nextRunAt
	return true, nil
}

type scheduledResultTable struct {
	ScheduledTestResultRepository
	rows []*ScheduledTestResult
}

func (r *scheduledResultTable) Create(ctx context.Context, result *ScheduledTestResult) (*ScheduledTestResult, error) {
	if ctx.Err() == nil {
		r.rows = append(r.rows, result)
	}
	return result, ctx.Err()
}

func (r *scheduledResultTable) PruneOldResults(ctx context.Context, _ int64, _ int) error {
	return ctx.Err()
}

// silentUpstream accepts a request and never answers it.
type silentUpstream struct {
	HTTPUpstream
	requests chan struct{}
}

func (u *silentUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.requests <- struct{}{}
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestScheduledTest_SilentProviderIsTestedOnceAndRecorded(t *testing.T) {
	due := time.Now().Add(-time.Second)
	plans := &scheduledPlanTable{plan: ScheduledTestPlan{ID: 1, AccountID: 7, CronExpression: "*/30 * * * *", MaxResults: 50, NextRunAt: &due}}
	results := &scheduledResultTable{}
	upstream := &silentUpstream{requests: make(chan struct{}, 2)}
	accounts := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{7: {
		ID: 7, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive,
		Credentials: map[string]any{"api_key": "sk-test"},
	}}}
	runner := NewScheduledTestRunnerService(plans, NewScheduledTestService(plans, results),
		&AccountTestService{accountRepo: accounts, httpUpstream: upstream, cfg: &config.Config{}}, nil, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	listed, err := plans.ListDue(ctx, time.Now())
	require.NoError(t, err)
	require.Len(t, listed, 1)

	first := make(chan struct{})
	go func() { defer close(first); runner.runOnePlan(ctx, listed[0]) }()
	<-upstream.requests

	// A minute later the runner looks again. The first test still waits for the provider.
	again, err := plans.ListDue(ctx, time.Now())
	require.NoError(t, err)
	require.Empty(t, again, "the same slot must not be tested twice")
	runner.runOnePlan(ctx, listed[0]) // and a runner that had listed the plan before gives way
	require.Empty(t, upstream.requests)

	runner.Stop() // Already claimed jobs must still record their result.
	<-first
	require.Len(t, results.rows, 1)
	require.Equal(t, "failed", results.rows[0].Status)
	require.Contains(t, results.rows[0].ErrorMessage, "deadline exceeded")
}
