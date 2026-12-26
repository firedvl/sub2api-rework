package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

var opsDashboardSnapshotV2Cache = newSnapshotCache(30 * time.Second)
var opsSnapshotLoads sync.Map // cache key -> *opsSnapshotLoad

type opsSnapshotLoad struct {
	done  chan struct{}
	entry snapshotCacheEntry
	err   error
	retry bool
}

type opsDashboardSnapshotV2Response struct {
	GeneratedAt string `json:"generated_at"`

	Overview        *service.OpsDashboardOverview       `json:"overview"`
	ThroughputTrend *service.OpsThroughputTrendResponse `json:"throughput_trend"`
	ErrorTrend      *service.OpsErrorTrendResponse      `json:"error_trend"`
}

type opsDashboardSnapshotV2CacheKey struct {
	StartTime    string               `json:"start_time"`
	EndTime      string               `json:"end_time"`
	RollingStart bool                 `json:"rolling_start,omitempty"`
	RollingEnd   bool                 `json:"rolling_end,omitempty"`
	Platform     string               `json:"platform"`
	GroupID      *int64               `json:"group_id"`
	QueryMode    service.OpsQueryMode `json:"mode"`
	BucketSecond int                  `json:"bucket_second"`
}

// GetDashboardSnapshotV2 returns ops dashboard core snapshot in one request.
// GET /api/v1/admin/ops/dashboard/snapshot-v2
func (h *OpsHandler) GetDashboardSnapshotV2(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	if err := h.opsService.RequireMonitoringEnabled(c.Request.Context()); err != nil {
		response.ErrorFrom(c, err)
		return
	}

	startTime, endTime, err := parseOpsTimeRange(c, "1h")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	filter := &service.OpsDashboardFilter{
		StartTime: startTime,
		EndTime:   endTime,
		Platform:  strings.TrimSpace(c.Query("platform")),
		QueryMode: parseOpsQueryMode(c),
	}
	if v := strings.TrimSpace(c.Query("group_id")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid group_id")
			return
		}
		filter.GroupID = &id
	}
	bucketSeconds := pickThroughputBucketSeconds(endTime.Sub(startTime))

	// Only round bounds derived from now. Explicit times are database predicates.
	rollingEnd := strings.TrimSpace(c.Query("end_time")) == ""
	rollingStart := rollingEnd && strings.TrimSpace(c.Query("start_time")) == ""
	keyStart, keyEnd := startTime.UTC(), endTime.UTC()
	if rollingEnd {
		keyEnd = keyEnd.Truncate(time.Second)
		if rollingStart {
			keyStart = keyStart.Truncate(time.Second)
		}
	}
	keyRaw, _ := json.Marshal(opsDashboardSnapshotV2CacheKey{
		StartTime:    keyStart.Format(time.RFC3339Nano),
		EndTime:      keyEnd.Format(time.RFC3339Nano),
		RollingStart: rollingStart,
		RollingEnd:   rollingEnd,
		Platform:     filter.Platform,
		GroupID:      filter.GroupID,
		QueryMode:    filter.QueryMode,
		BucketSecond: bucketSeconds,
	})
	cacheKey := string(keyRaw)

	cached, hit, err := h.getOpsSnapshot(c.Request.Context(), cacheKey, filter, bucketSeconds)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if cached.ETag != "" {
		c.Header("ETag", cached.ETag)
		c.Header("Vary", "If-None-Match")
		if hit && ifNoneMatchMatched(c.GetHeader("If-None-Match"), cached.ETag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))
	response.Success(c, cached.Payload)
}

// Load synchronously under the owner's request context. Unlike a blocking
// singleflight, waiters can leave immediately or take over on owner cancellation.
func (h *OpsHandler) getOpsSnapshot(ctx context.Context, key string, filter *service.OpsDashboardFilter, bucketSeconds int) (snapshotCacheEntry, bool, error) {
	for {
		if cached, ok := opsDashboardSnapshotV2Cache.Get(key); ok {
			return cached, true, nil
		}
		if err := ctx.Err(); err != nil {
			return snapshotCacheEntry{}, false, err
		}
		load := &opsSnapshotLoad{done: make(chan struct{}), retry: true}
		current, waiting := opsSnapshotLoads.LoadOrStore(key, load)
		if waiting {
			other, ok := current.(*opsSnapshotLoad)
			if !ok || other == nil {
				return snapshotCacheEntry{}, false, errors.New("invalid pending Ops snapshot")
			}
			select {
			case <-ctx.Done():
				return snapshotCacheEntry{}, false, ctx.Err()
			case <-other.done:
				if err := ctx.Err(); err != nil {
					return snapshotCacheEntry{}, false, err
				}
				if other.retry {
					continue
				}
				return other.entry, false, other.err
			}
		}
		defer close(load.done)
		defer opsSnapshotLoads.Delete(key)
		// Another request may have populated the cache before LoadOrStore.
		if cached, ok := opsDashboardSnapshotV2Cache.Get(key); ok {
			return cached, true, nil
		}
		payload, err := h.buildOpsSnapshot(ctx, filter, bucketSeconds)
		// Optional metrics can fail on cancellation without failing the overview.
		if canceled := ctx.Err(); canceled != nil {
			return snapshotCacheEntry{}, false, canceled
		}
		if err == nil {
			load.entry = opsDashboardSnapshotV2Cache.Set(key, payload)
		}
		load.err = err
		load.retry = false
		return load.entry, false, err
	}
}

func (h *OpsHandler) buildOpsSnapshot(ctx context.Context, filter *service.OpsDashboardFilter, bucketSeconds int) (*opsDashboardSnapshotV2Response, error) {
	// Resolve a missing default once so all three queries use the same setting.
	filter.QueryMode = h.opsService.ResolveOpsQueryMode(ctx, filter.QueryMode)
	var (
		overview *service.OpsDashboardOverview
		trend    *service.OpsThroughputTrendResponse
		errTrend *service.OpsErrorTrendResponse
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		f := *filter
		result, err := h.opsService.GetDashboardOverview(gctx, &f)
		if err != nil {
			return err
		}
		overview = result
		return nil
	})
	g.Go(func() error {
		f := *filter
		result, err := h.opsService.GetThroughputTrend(gctx, &f, bucketSeconds)
		if err != nil {
			return err
		}
		trend = result
		return nil
	})
	g.Go(func() error {
		f := *filter
		result, err := h.opsService.GetErrorTrend(gctx, &f, bucketSeconds)
		if err != nil {
			return err
		}
		errTrend = result
		return nil
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	return &opsDashboardSnapshotV2Response{
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
		Overview:        overview,
		ThroughputTrend: trend,
		ErrorTrend:      errTrend,
	}, nil
}
