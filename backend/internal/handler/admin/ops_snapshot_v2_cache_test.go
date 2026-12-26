//go:build unit

package admin

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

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
