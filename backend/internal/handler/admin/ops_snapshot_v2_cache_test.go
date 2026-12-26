//go:build unit

package admin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSnapshotCacheMovingTimeRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newSnapshotCache(30 * time.Second)
		for i := range 2880 {
			// Ops refreshes with a different end time every 30 seconds.
			cache.Set(strconv.Itoa(i), i)
			time.Sleep(30 * time.Second)
		}
		cache.Set("today", 1)
		require.LessOrEqual(t, len(cache.items), 2)
		time.Sleep(15 * time.Second)
		cache.Set("today", 2)
		time.Sleep(16 * time.Second)
		cache.Set("other", 3)
		got, hit := cache.Get("today")
		require.True(t, hit)
		require.Equal(t, 2, got.Payload)
	})
}

type opsSnapshotRepo struct {
	service.OpsRepository
	reads         atomic.Int32
	modes         chan service.OpsQueryMode
	release       chan struct{}
	fail          bool
	waitForCancel bool
}

func (r *opsSnapshotRepo) read(ctx context.Context, f *service.OpsDashboardFilter) error {
	r.reads.Add(1)
	if r.modes != nil {
		r.modes <- f.QueryMode
	}
	if f.Platform == "other" {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.release:
		if r.fail {
			return errors.New("snapshot unavailable")
		}
		return nil
	}
}

func (r *opsSnapshotRepo) GetDashboardOverview(ctx context.Context, f *service.OpsDashboardFilter) (*service.OpsDashboardOverview, error) {
	return &service.OpsDashboardOverview{}, r.read(ctx, f)
}

func (r *opsSnapshotRepo) GetThroughputTrend(ctx context.Context, f *service.OpsDashboardFilter, _ int) (*service.OpsThroughputTrendResponse, error) {
	return &service.OpsThroughputTrendResponse{}, r.read(ctx, f)
}

func (r *opsSnapshotRepo) GetErrorTrend(ctx context.Context, f *service.OpsDashboardFilter, _ int) (*service.OpsErrorTrendResponse, error) {
	return &service.OpsErrorTrendResponse{}, r.read(ctx, f)
}

func (r *opsSnapshotRepo) GetLatestSystemMetrics(context.Context, int) (*service.OpsSystemMetricsSnapshot, error) {
	return nil, sql.ErrNoRows
}

func (r *opsSnapshotRepo) ListJobHeartbeats(ctx context.Context) ([]*service.OpsJobHeartbeat, error) {
	if r.waitForCancel {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, nil
}

func newOpsSnapshotTest(t *testing.T) (*opsSnapshotRepo, *OpsHandler) {
	old := opsDashboardSnapshotV2Cache
	opsDashboardSnapshotV2Cache = newSnapshotCache(30 * time.Second)
	t.Cleanup(func() { opsDashboardSnapshotV2Cache = old })
	repo := &opsSnapshotRepo{release: make(chan struct{})}
	return repo, NewOpsHandler(service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
}

func requestOpsSnapshot(ctx context.Context, h *OpsHandler, query, etag string) *httptest.ResponseRecorder {
	return requestOpsWindow(ctx, h, "start_time=2026-01-01T00:00:00Z&end_time=2026-01-01T01:00:00Z"+query, etag)
}

func requestOpsWindow(ctx context.Context, h *OpsHandler, query, etag string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/?"+query, nil)
	c.Request.Header.Set("If-None-Match", etag)
	h.GetDashboardSnapshotV2(c)
	c.Writer.WriteHeaderNow()
	return w
}

func TestOpsSnapshotExplicitTimePrecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		results := make(chan *httptest.ResponseRecorder, 3)
		for _, q := range []string{
			"start_time=2026-01-01T00:00:00.1Z&end_time=2026-01-01T01:00:00.8Z",
			"start_time=2026-01-01T00:00:00.2Z&end_time=2026-01-01T01:00:00.8Z",
			"start_time=2026-01-01T00:00:00.2Z&end_time=2026-01-01T01:00:00.9Z",
		} {
			go func() { results <- requestOpsWindow(t.Context(), h, q, "") }()
		}
		synctest.Wait()
		close(repo.release)
		for range 3 {
			require.Equal(t, http.StatusOK, (<-results).Code)
		}
		require.Equal(t, int32(9), repo.reads.Load())
		equivalent := "start_time=2025-12-31T19:00:00.10-05:00&end_time=2025-12-31T20:00:00.80-05:00"
		require.Equal(t, "hit", requestOpsWindow(t.Context(), h, equivalent, "").Header().Get("X-Snapshot-Cache"))
		require.Equal(t, "miss", requestOpsWindow(t.Context(), h, "end_time=2026-01-01T01:00:00.81Z", "").Header().Get("X-Snapshot-Cache"))
		require.Equal(t, int32(12), repo.reads.Load())
	})
}

func TestOpsSnapshotRollingWindowReusesOnlyImplicitSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		close(repo.release)
		query := func(q string) string {
			return requestOpsWindow(t.Context(), h, q, "").Header().Get("X-Snapshot-Cache")
		}
		end := time.Now().UTC().Format(time.RFC3339)
		time.Sleep(100 * time.Millisecond)
		require.Equal(t, "miss", query("time_range=1h"))
		time.Sleep(200 * time.Millisecond)
		require.Equal(t, "hit", query("time_range=1h"))
		require.Equal(t, "miss", query("end_time="+end))
		require.Equal(t, "miss", query("start_time=1999-12-31T23:00:00Z"))
		require.Equal(t, "miss", query("start_time=1999-12-31T23:00:00.1Z"))
		require.Equal(t, "miss", query("start_time=1999-12-31T23:00:00.2Z"))
		require.Equal(t, int32(15), repo.reads.Load())
	})
}

type opsSnapshotSettings struct {
	*testSettingRepo
	reads atomic.Int32
}

func (s *opsSnapshotSettings) GetValue(ctx context.Context, key string) (string, error) {
	if key == service.SettingKeyOpsQueryModeDefault {
		s.reads.Add(1)
	}
	return s.testSettingRepo.GetValue(ctx, key)
}

func TestOpsSnapshotResolveModeOnce(t *testing.T) {
	for _, tc := range []struct {
		name, stored, query string
		mode                service.OpsQueryMode
		reads               int32
	}{
		{"configured", "raw", "", service.OpsQueryModeRaw, 1},
		{"missing", "", "", service.OpsQueryModeAuto, 1},
		{"explicit", "raw", "&mode=preagg", service.OpsQueryModePreagg, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newOpsSnapshotTest(t)
			close(repo.release)
			repo.modes = make(chan service.OpsQueryMode, 3)
			settings := &opsSnapshotSettings{testSettingRepo: newTestSettingRepo()}
			if tc.stored != "" {
				settings.values[service.SettingKeyOpsQueryModeDefault] = tc.stored
			}
			h := NewOpsHandler(service.NewOpsService(repo, settings, nil, nil, nil, nil, nil, nil, nil, nil, nil))
			settings.reads.Store(0)
			w := requestOpsSnapshot(t.Context(), h, tc.query, "")
			require.Equal(t, http.StatusOK, w.Code)
			require.Len(t, repo.modes, 3)
			for range 3 {
				require.Equal(t, tc.mode, <-repo.modes)
			}
			require.Equal(t, "hit", requestOpsSnapshot(t.Context(), h, tc.query, "").Header().Get("X-Snapshot-Cache"))
			require.Equal(t, tc.reads, settings.reads.Load())
		})
	}
}

func TestOpsSnapshotConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		const callers = 12
		results := make(chan *httptest.ResponseRecorder, callers)
		for range callers {
			go func() { results <- requestOpsSnapshot(t.Context(), h, "", "") }()
		}
		synctest.Wait()
		reads := repo.reads.Load()
		other := requestOpsSnapshot(t.Context(), h, "&platform=other", "")
		close(repo.release)
		require.Equal(t, int32(3), reads)
		require.Equal(t, http.StatusOK, other.Code)
		require.Equal(t, int32(6), repo.reads.Load())
		var etag string
		for range callers {
			w := <-results
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, "miss", w.Header().Get("X-Snapshot-Cache"))
			if etag == "" {
				etag = w.Header().Get("ETag")
				require.NotEmpty(t, etag)
			}
			require.Equal(t, etag, w.Header().Get("ETag"))
		}
		hit := requestOpsSnapshot(t.Context(), h, "", "")
		require.Equal(t, "hit", hit.Header().Get("X-Snapshot-Cache"))
		same := requestOpsSnapshot(t.Context(), h, "", etag)
		require.Equal(t, http.StatusNotModified, same.Code)
		require.Equal(t, "If-None-Match", same.Header().Get("Vary"))
		require.Empty(t, same.Body.String())
		disabled := NewOpsHandler(service.NewOpsService(repo, nil, &config.Config{}, nil, nil, nil, nil, nil, nil, nil, nil))
		require.Equal(t, http.StatusNotFound, requestOpsSnapshot(t.Context(), disabled, "", "").Code)
		require.Equal(t, int32(6), repo.reads.Load())
		time.Sleep(31 * time.Second)
		require.Equal(t, "miss", requestOpsSnapshot(t.Context(), h, "", etag).Header().Get("X-Snapshot-Cache"))
		require.Equal(t, int32(9), repo.reads.Load())
	})
}

func TestOpsSnapshotCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		start := func(ctx context.Context) <-chan *httptest.ResponseRecorder {
			ch := make(chan *httptest.ResponseRecorder, 1)
			go func() { ch <- requestOpsSnapshot(ctx, h, "", "") }()
			synctest.Wait()
			return ch
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		first := start(ctx)
		waiterCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		waiter := start(waiterCtx)
		active := start(t.Context())
		cancel()
		synctest.Wait()
		waiterReturned := len(waiter) == 1
		stop()
		synctest.Wait()
		firstReturned := len(first) == 1
		close(repo.release)
		require.True(t, waiterReturned)
		require.True(t, firstReturned)
		require.NotEqual(t, http.StatusOK, (<-waiter).Code)
		require.NotEqual(t, http.StatusOK, (<-first).Code)
		require.Equal(t, http.StatusOK, (<-active).Code)
		require.Equal(t, int32(6), repo.reads.Load())
	})
}

func TestOpsSnapshotRetriesAfterError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		repo.fail = true
		results := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			go func() { results <- requestOpsSnapshot(t.Context(), h, "", "") }()
		}
		synctest.Wait()
		close(repo.release)
		for range 2 {
			require.Equal(t, http.StatusInternalServerError, (<-results).Code)
		}
		repo.fail = false
		require.Equal(t, http.StatusOK, requestOpsSnapshot(t.Context(), h, "", "").Code)
		require.Equal(t, int32(6), repo.reads.Load())
	})
}

func TestOpsSnapshotCanceledDuringOptionalRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo, h := newOpsSnapshotTest(t)
		close(repo.release)
		repo.waitForCancel = true
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			requestOpsSnapshot(ctx, h, "", "")
		}()
		synctest.Wait()
		cancel()
		<-done
		repo.waitForCancel = false
		w := requestOpsSnapshot(t.Context(), h, "", "")
		require.Equal(t, "miss", w.Header().Get("X-Snapshot-Cache"))
		require.Equal(t, int32(6), repo.reads.Load())
	})
}
