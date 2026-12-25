//go:build unit

package repository

import (
	"context"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

var _ service.UsageLogCoverageRepository = (*dashboardAggregationRepository)(nil)

// sameInstant matches a query argument by time, whatever its time zone is.
type sameInstant time.Time

func (want sameInstant) Match(v driver.Value) bool {
	got, ok := v.(time.Time)
	return ok && time.Time(want).Equal(got)
}

func TestDashboardAggregationRepositoryFirstCompleteUsageDay(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	// 01:30 on August 2 in Shanghai.
	oldest := time.Date(2026, 8, 1, 17, 30, 0, 0, time.UTC)
	shanghaiDay := func(day int) time.Time { return time.Date(2026, 8, day-1, 16, 0, 0, 0, time.UTC) }

	for _, tc := range []struct {
		name        string
		oldest      any
		logsMissing bool
		want        time.Time
	}{
		{name: "the oldest day has all its logs", oldest: oldest, want: shanghaiDay(2)},
		{name: "the oldest day lost some logs", oldest: oldest, logsMissing: true, want: shanghaiDay(3)},
		{name: "no logs at all", want: shanghaiDay(15)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := newDashboardAggregationRepositoryWithSQL(db)
			repo.clock = func() time.Time { return time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC) }

			mock.ExpectQuery(`SELECT MIN\(created_at\) FROM usage_logs`).
				WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(tc.oldest))
			if tc.oldest != nil {
				mock.ExpectQuery(`(?s)total_requests FROM usage_dashboard_daily.*SELECT COUNT\(\*\) FROM usage_logs`).
					WithArgs(sameInstant(shanghaiDay(2)), sameInstant(shanghaiDay(2)), sameInstant(shanghaiDay(3))).
					WillReturnRows(sqlmock.NewRows([]string{"logs_missing"}).AddRow(tc.logsMissing))
			}

			day, err := repo.FirstCompleteUsageDay(context.Background())
			require.NoError(t, err)
			require.True(t, tc.want.Equal(day), "got %s, want %s", day, tc.want)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// Hourly totals are deleted earlier than usage logs when the operator keeps logs
// for long. A recompute of half a day would then lose the other half.
func TestDashboardAggregationRepositoryRecomputeRangeCoversWholeDays(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db, mock := newSQLMock(t)
	repo := newDashboardAggregationRepositoryWithSQL(db)
	repo.clock = func() time.Time { return time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC) }

	// One day in New York is 12:00 to 12:00 in Shanghai.
	start := time.Date(2026, 8, 1, 4, 0, 0, 0, time.UTC)
	end := start.Add(24*time.Hour - time.Nanosecond)
	from := sameInstant(time.Date(2026, 7, 31, 16, 0, 0, 0, time.UTC))
	until := sameInstant(time.Date(2026, 8, 2, 16, 0, 0, 0, time.UTC))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id FROM usage_group_rollup_state.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectExec(`UPDATE usage_group_rollup_state`).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, table := range []string{"hourly", "hourly_users", "daily", "daily_users"} {
		mock.ExpectExec(`DELETE FROM usage_dashboard_`+table+` WHERE`).
			WithArgs(from, until).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	for _, table := range []string{"hourly_users", "daily_users", "hourly"} {
		mock.ExpectExec(`INSERT INTO usage_dashboard_`+table+` \(`).
			WithArgs(from, until, "Asia/Shanghai").WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(`INSERT INTO usage_dashboard_daily \(`).
		WithArgs(from, until, from, until, "Asia/Shanghai").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT closed_before::text, retained_from.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"closed_before", "retained_from", "timezone_name"}).
			AddRow("2026-08-14", time.Unix(0, 0).UTC(), "Asia/Shanghai"))
	mock.ExpectCommit()

	require.NoError(t, repo.RecomputeRange(context.Background(), start, end))
	require.NoError(t, mock.ExpectationsWereMet())
}
