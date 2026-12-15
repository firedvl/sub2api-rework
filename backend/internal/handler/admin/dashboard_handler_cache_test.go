package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDashboardRangeEndsAtLocalMidnight(t *testing.T) {
	for _, tc := range []struct {
		date string
		want time.Duration
	}{
		{"2026-03-08", 23 * time.Hour},
		{"2026-11-01", 25 * time.Hour},
		{"2026-12-14", 24 * time.Hour},
	} {
		t.Run(tc.date, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet,
				"/?timezone=America%2FLos_Angeles&start_date="+tc.date+"&end_date="+tc.date, nil)
			start, end := parseTimeRange(c)
			require.Equal(t, tc.want, end.Sub(start))
			require.Equal(t, start.AddDate(0, 0, 1), end)
		})
	}
}

type dashboardUsageRepoCacheProbe struct {
	service.UsageLogRepository
	trendCalls         atomic.Int32
	usersTrendCalls    atomic.Int32
	usersTrendLocation atomic.Value
}

func (r *dashboardUsageRepoCacheProbe) GetUsageTrendWithFilters(
	ctx context.Context,
	startTime, endTime time.Time,
	granularity string,
	userID, apiKeyID, accountID, groupID int64,
	model string,
	requestType *int16,
	stream *bool,
	billingType *int8,
) ([]usagestats.TrendDataPoint, error) {
	r.trendCalls.Add(1)
	return []usagestats.TrendDataPoint{{
		Date:        "2026-03-11",
		Requests:    1,
		TotalTokens: 2,
		Cost:        3,
		ActualCost:  4,
	}}, nil
}

func (r *dashboardUsageRepoCacheProbe) GetUserUsageTrend(
	ctx context.Context,
	startTime, endTime time.Time,
	granularity string,
	limit int,
	metric string,
) ([]usagestats.UserUsageTrendPoint, error) {
	r.usersTrendCalls.Add(1)
	r.usersTrendLocation.Store(startTime.Location().String())
	return []usagestats.UserUsageTrendPoint{{
		Date:       "2026-03-11",
		UserID:     1,
		Email:      "cache@test.dev",
		Requests:   2,
		Tokens:     20,
		Cost:       2,
		ActualCost: 1,
	}}, nil
}

func resetDashboardReadCachesForTest() {
	dashboardTrendCache = newSnapshotCache(30 * time.Second)
	dashboardUsersTrendCache = newSnapshotCache(30 * time.Second)
	dashboardAPIKeysTrendCache = newSnapshotCache(30 * time.Second)
	dashboardModelStatsCache = newSnapshotCache(30 * time.Second)
	dashboardGroupStatsCache = newSnapshotCache(30 * time.Second)
	dashboardSnapshotV2Cache = newSnapshotCache(30 * time.Second)
}

func TestDashboardHandler_GetUsageTrend_UsesCache(t *testing.T) {
	t.Cleanup(resetDashboardReadCachesForTest)
	resetDashboardReadCachesForTest()

	gin.SetMode(gin.TestMode)
	repo := &dashboardUsageRepoCacheProbe{}
	dashboardSvc := service.NewDashboardService(repo, nil, nil, nil)
	handler := NewDashboardHandler(dashboardSvc, nil)
	router := gin.New()
	router.GET("/admin/dashboard/trend", handler.GetUsageTrend)

	req1 := httptest.NewRequest(http.MethodGet, "/admin/dashboard/trend?start_date=2026-03-01&end_date=2026-03-07&granularity=day", nil)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)
	require.Equal(t, "miss", rec1.Header().Get("X-Snapshot-Cache"))

	req2 := httptest.NewRequest(http.MethodGet, "/admin/dashboard/trend?start_date=2026-03-01&end_date=2026-03-07&granularity=day", nil)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)
	require.Equal(t, "hit", rec2.Header().Get("X-Snapshot-Cache"))
	require.Equal(t, int32(1), repo.trendCalls.Load())
}

func TestDashboardHandler_GetUserUsageTrend_UsesCache(t *testing.T) {
	t.Cleanup(resetDashboardReadCachesForTest)
	resetDashboardReadCachesForTest()

	gin.SetMode(gin.TestMode)
	repo := &dashboardUsageRepoCacheProbe{}
	dashboardSvc := service.NewDashboardService(repo, nil, nil, nil)
	handler := NewDashboardHandler(dashboardSvc, nil)
	router := gin.New()
	router.GET("/admin/dashboard/users-trend", handler.GetUserUsageTrend)

	req1 := httptest.NewRequest(http.MethodGet, "/admin/dashboard/users-trend?start_date=2026-03-01&end_date=2026-03-07&granularity=day&limit=8", nil)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)
	require.Equal(t, "miss", rec1.Header().Get("X-Snapshot-Cache"))

	req2 := httptest.NewRequest(http.MethodGet, "/admin/dashboard/users-trend?start_date=2026-03-01&end_date=2026-03-07&granularity=day&limit=8", nil)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)
	require.Equal(t, "hit", rec2.Header().Get("X-Snapshot-Cache"))
	require.Equal(t, int32(1), repo.usersTrendCalls.Load())

	for _, tc := range []struct {
		metric, cache string
		calls         int32
	}{
		{"actual_cost", "miss", 2},
		{"actual_cost", "hit", 2},
		{"tokens", "hit", 2},
		{"unknown", "hit", 2},
	} {
		req := httptest.NewRequest(http.MethodGet, "/admin/dashboard/users-trend?start_date=2026-03-01&end_date=2026-03-07&granularity=day&limit=8&metric="+tc.metric, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, tc.cache, rec.Header().Get("X-Snapshot-Cache"))
		require.Equal(t, tc.calls, repo.usersTrendCalls.Load())
	}
}

func TestDashboardHandler_UserTrendCacheSeparatesBucketTimezones(t *testing.T) {
	t.Cleanup(resetDashboardReadCachesForTest)
	resetDashboardReadCachesForTest()
	repo := &dashboardUsageRepoCacheProbe{}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	start := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	for _, tc := range []struct {
		location *time.Location
		hit      bool
	}{
		{time.UTC, false}, {la, false}, {la, true}, {time.UTC, true},
	} {
		_, trendHit, err := handler.getUsageTrendCached(context.Background(), start.In(tc.location), end.In(tc.location), "day", 0, 0, 0, 0, "", nil, nil, nil, nil, nil)
		require.NoError(t, err)
		require.Equal(t, tc.hit, trendHit)
		_, hit, err := handler.getUserUsageTrendCached(context.Background(), start.In(tc.location), end.In(tc.location), "day", 12, "tokens")
		require.NoError(t, err)
		require.Equal(t, tc.hit, hit)
	}
	require.Equal(t, int32(2), repo.usersTrendCalls.Load())
}

func TestDashboardHandler_UserTrendUsesValidatedRangeTimezone(t *testing.T) {
	t.Cleanup(resetDashboardReadCachesForTest)
	resetDashboardReadCachesForTest()
	gin.SetMode(gin.TestMode)
	repo := &dashboardUsageRepoCacheProbe{}
	handler := NewDashboardHandler(service.NewDashboardService(repo, nil, nil, nil), nil)
	router := gin.New()
	router.GET("/trend", handler.GetUserUsageTrend)
	for _, tc := range []struct{ input, expected string }{
		{"America/Los_Angeles", "America/Los_Angeles"},
		{"Not/A_Timezone", timezone.Location().String()},
	} {
		resetDashboardReadCachesForTest()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/trend?start_date=2026-10-07&end_date=2026-10-08&timezone="+tc.input, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, tc.expected, repo.usersTrendLocation.Load())
	}
}
