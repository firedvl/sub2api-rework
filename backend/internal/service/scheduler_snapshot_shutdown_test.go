package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type shutdownSnapshotCache struct {
	outboxCleanupCache
	rebuildErr error
	eventErr   error
	updates    int
}

func (c *shutdownSnapshotCache) ListBuckets(ctx context.Context) ([]SchedulerBucket, error) {
	<-ctx.Done()
	c.rebuildErr = ctx.Err()
	return nil, c.rebuildErr
}

func (c *shutdownSnapshotCache) UpdateLastUsed(ctx context.Context, _ map[int64]time.Time) error {
	c.updates++
	if c.updates == 1 {
		<-ctx.Done()
		c.eventErr = ctx.Err()
	}
	// A write can succeed just as its caller cancels it.
	return nil
}

func (c *shutdownSnapshotCache) GetAccount(ctx context.Context, id int64) (*Account, error) {
	return &Account{ID: id}, ctx.Err()
}

func TestSchedulerSnapshotStopLeavesInterruptedEventsForReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &shutdownSnapshotCache{}
		cache.watermark = 7
		repo := &outboxCleanupRepo{lockAcquired: true, rows: []int64{8, 9}}
		for _, id := range repo.rows {
			repo.events = append(repo.events, SchedulerOutboxEvent{
				ID: id, EventType: SchedulerOutboxEventAccountLastUsed,
				Payload: map[string]any{"last_used": map[string]any{"1": id}},
			})
		}
		svc := NewSchedulerSnapshotService(cache, repo, nil, nil, nil)
		svc.Start()
		synctest.Wait()
		start := time.Now()
		svc.Stop()
		svc.Stop()
		t.Logf("stop delay=%s, events started=%d, watermark=%d", time.Since(start), cache.updates, cache.watermark)
		require.Zero(t, time.Since(start))
		require.ErrorIs(t, cache.rebuildErr, context.Canceled)
		require.ErrorIs(t, cache.eventErr, context.Canceled)
		require.Equal(t, 1, cache.updates)
		require.Empty(t, cache.setWatermarks)
		require.Zero(t, repo.lockAttempts)

		// An accepted request still uses its own context during shutdown.
		account, err := svc.GetAccount(t.Context(), 123)
		require.NoError(t, err)
		require.Equal(t, int64(123), account.ID)

		restarted := NewSchedulerSnapshotService(cache, repo, nil, nil, nil)
		defer restarted.Stop()
		restarted.pollOutbox()
		require.Equal(t, 3, cache.updates)
		require.Equal(t, []int64{9}, cache.setWatermarks)
		require.Empty(t, repo.rows)
		require.Equal(t, 1, repo.releaseCount)
	})
}

type retrySnapshotCache struct {
	outboxCleanupCache
	attempts int
}

func (c *retrySnapshotCache) SetOutboxWatermark(context.Context, int64) error {
	c.attempts++
	return errors.New("cache unavailable")
}

func TestSchedulerSnapshotStopInterruptsWatermarkRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &retrySnapshotCache{}
		repo := &outboxCleanupRepo{events: []SchedulerOutboxEvent{{ID: 1, EventType: SchedulerOutboxEventAccountLastUsed}}}
		svc := NewSchedulerSnapshotService(cache, repo, nil, nil, nil)
		svc.Start()
		synctest.Wait()
		start := time.Now()
		svc.Stop()
		t.Logf("stop delay=%s, watermark attempts=%d", time.Since(start), cache.attempts)
		require.Zero(t, time.Since(start))
		require.Equal(t, 1, cache.attempts)
		require.Zero(t, repo.lockAttempts)
	})
}

type shutdownBucketCache struct {
	outboxCleanupCache
	unlocks int
}

func (c *shutdownBucketCache) UnlockBucket(ctx context.Context, _ SchedulerBucket) error {
	if ctx.Err() == nil {
		c.unlocks++
	}
	return ctx.Err()
}

type shutdownAccountRepo struct{ AccountRepository }

func (shutdownAccountRepo) ListSchedulableUngroupedByPlatform(ctx context.Context, _ string) ([]Account, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSchedulerSnapshotStopReleasesOnlyUnexpiredBucket(t *testing.T) {
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
		unlocks int
	}{
		{"stopped", time.Second, 1},
		{"expired", 30 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cache := &shutdownBucketCache{}
				svc := NewSchedulerSnapshotService(cache, nil, shutdownAccountRepo{}, nil, nil)
				task := schedulerBucketWriteTask{bucket: SchedulerBucket{Platform: PlatformOpenAI, Mode: SchedulerModeSingle}}
				svc.wg.Go(func() {
					_ = svc.rebuildPreparedBucketTasks(svc.workerCtx, []schedulerBucketWriteTask{task}, "test", false, nil)
				})
				synctest.Wait()
				time.Sleep(tc.elapsed)
				svc.Stop()
				require.Equal(t, tc.unlocks, cache.unlocks)
			})
		})
	}
}
