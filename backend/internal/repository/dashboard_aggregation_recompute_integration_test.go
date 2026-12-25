//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Retention deletes old usage logs and keeps their totals. A recompute has to
// start after them.
func TestDashboardRecomputeKeepsTotalsWithoutLogs(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	// Temporary tables shadow the real schema and disappear on rollback.
	for _, table := range []string{
		"usage_logs", "usage_dashboard_hourly", "usage_dashboard_hourly_users",
		"usage_dashboard_daily", "usage_dashboard_daily_users",
	} {
		_, err := tx.ExecContext(ctx, fmt.Sprintf("CREATE TEMP TABLE %[1]s (LIKE public.%[1]s INCLUDING ALL)", table))
		require.NoError(t, err)
	}
	repo := newDashboardAggregationRepositoryWithSQL(tx)
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 0, 0, 0, time.UTC) }

	for _, createdAt := range []time.Time{at(1, 10), at(2, 9), at(2, 15), at(3, 9), at(3, 15)} {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO usage_logs (user_id, api_key_id, account_id, model, input_tokens, actual_cost, created_at)
			VALUES (1, 1, 1, 'model', 10, 0.5, $1)
		`, createdAt)
		require.NoError(t, err)
	}
	require.NoError(t, repo.AggregateRange(ctx, at(1, 0), at(4, 0)))

	first, err := repo.FirstCompleteUsageDay(ctx)
	require.NoError(t, err)
	require.True(t, at(1, 0).Equal(first), "no log is missing yet, got %s", first)

	require.NoError(t, repo.cleanupUsageLogsBatches(ctx, at(2, 12)))
	first, err = repo.FirstCompleteUsageDay(ctx)
	require.NoError(t, err)
	require.True(t, at(3, 0).Equal(first), "March 2 has only one of two logs left, got %s", first)

	_, err = tx.ExecContext(ctx, "DELETE FROM usage_logs WHERE created_at = $1", at(3, 9))
	require.NoError(t, err)
	require.NoError(t, repo.RecomputeRange(ctx, first, at(3, 20)))

	rows, err := tx.QueryContext(ctx, "SELECT bucket_date::text, total_requests FROM usage_dashboard_daily ORDER BY bucket_date")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	totals := map[string]int64{}
	for rows.Next() {
		var day string
		var requests int64
		require.NoError(t, rows.Scan(&day, &requests))
		totals[day] = requests
	}
	require.NoError(t, rows.Err())
	require.Equal(t, map[string]int64{"2026-03-01": 1, "2026-03-02": 2, "2026-03-03": 1}, totals)
}
