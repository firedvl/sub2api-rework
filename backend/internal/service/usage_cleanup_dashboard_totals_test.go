//go:build unit

package service

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	appTimezone "github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

type usageLedgerLog struct {
	at     time.Time
	userID int64
}

// usageLedger keeps usage logs and the daily totals of the dashboard in memory
// and changes them the way the repositories do: a recompute drops the totals of
// its range and counts the logs that are left.
type usageLedger struct {
	cleanupRepoStub
	dashboardRepoStub

	ledgerMu     sync.Mutex
	logs         []usageLedgerLog
	totals       map[string]int
	timeoutAfter int // batches until the running task is interrupted, 0 = never
}

func newUsageLedger(logs ...usageLedgerLog) *usageLedger {
	ledger := &usageLedger{logs: logs, totals: map[string]int{}}
	for _, log := range logs {
		ledger.totals[GroupUsageDate(log.at)]++
	}
	return ledger
}

// removeOldLogs does what the retention job does: old logs go, their totals stay.
func (l *usageLedger) removeOldLogs(cutoff time.Time) {
	kept := l.logs[:0]
	for _, log := range l.logs {
		if !log.at.Before(cutoff) {
			kept = append(kept, log)
		}
	}
	l.logs = kept
}

func (l *usageLedger) DeleteUsageLogsBatch(_ context.Context, filters UsageCleanupFilters, limit int) (int64, error) {
	l.ledgerMu.Lock()
	defer l.ledgerMu.Unlock()
	if l.timeoutAfter > 0 {
		if l.timeoutAfter--; l.timeoutAfter == 0 {
			return 0, context.DeadlineExceeded
		}
	}
	deleted := 0
	kept := l.logs[:0]
	for _, log := range l.logs {
		inRange := !log.at.Before(filters.StartTime) && !log.at.After(filters.EndTime)
		if deleted < limit && inRange && (filters.UserID == nil || *filters.UserID == log.userID) {
			deleted++
			continue
		}
		kept = append(kept, log)
	}
	l.logs = kept
	return int64(deleted), nil
}

func (l *usageLedger) RecomputeRange(_ context.Context, start, end time.Time) error {
	l.ledgerMu.Lock()
	defer l.ledgerMu.Unlock()
	from, until := appTimezone.StartOfDay(start), appTimezone.EndOfDay(end)
	for day := from; day.Before(until); day = day.AddDate(0, 0, 1) {
		delete(l.totals, GroupUsageDate(day))
	}
	for _, log := range l.logs {
		if !log.at.Before(from) && !log.at.After(until) {
			l.totals[GroupUsageDate(log.at)]++
		}
	}
	return nil
}

func (l *usageLedger) FirstCompleteUsageDay(context.Context) (time.Time, error) {
	l.ledgerMu.Lock()
	defer l.ledgerMu.Unlock()
	if len(l.logs) == 0 {
		return appTimezone.Today().AddDate(0, 0, 1), nil
	}
	// The logs are in order.
	day, left := appTimezone.StartOfDay(l.logs[0].at), 0
	for _, log := range l.logs {
		if appTimezone.StartOfDay(log.at).Equal(day) {
			left++
		}
	}
	if l.totals[GroupUsageDate(day)] > left {
		day = day.AddDate(0, 0, 1)
	}
	return day, nil
}

// Retention deletes logs after 90 days and keeps their totals. A cleanup may only
// change the totals of days that still had all their logs.
func TestUsageCleanupKeepsDashboardTotalsWithoutLogs(t *testing.T) {
	useGroupUsageTestTimezone(t, "Asia/Shanghai")
	const operator, guest = int64(1), int64(2)
	noon := func(daysAgo int) time.Time {
		return appTimezone.Today().AddDate(0, 0, -daysAgo).Add(12 * time.Hour)
	}

	for _, tc := range []struct {
		name        string
		days        int // age of the gateway
		from, to    int // cleanup range in days ago
		userID      *int64
		interrupted bool
		want        map[int]int // requests by days ago
	}{
		{
			name: "range without any logs", days: 120, from: 119, to: 100, userID: ptr(guest),
			want: map[int]int{119: 3, 110: 3, 100: 3, 99: 3},
		},
		{
			// Of day 90 only the evening is left.
			name: "range across the oldest log", days: 120, from: 100, to: 80, userID: ptr(guest),
			want: map[int]int{100: 3, 91: 3, 90: 3, 89: 2, 80: 2, 79: 3},
		},
		{
			name: "range across the oldest log, all users", days: 120, from: 100, to: 80,
			want: map[int]int{100: 3, 91: 3, 90: 3, 89: 0, 80: 0, 79: 3},
		},
		{
			name: "range across the oldest log, interrupted", days: 120, from: 100, to: 80, interrupted: true,
			want: map[int]int{100: 3, 91: 3, 90: 3, 89: 0, 80: 0, 79: 3},
		},
		{
			name: "first days of a young gateway", days: 10, from: 12, to: 9,
			want: map[int]int{10: 0, 9: 0, 8: 3},
		},
		{
			name: "recent days", days: 120, from: 5, to: 3, userID: ptr(operator),
			want: map[int]int{110: 3, 6: 3, 5: 1, 4: 1, 3: 1, 2: 3},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs []usageLedgerLog
				for daysAgo := tc.days; daysAgo >= 1; daysAgo-- {
					logs = append(logs,
						usageLedgerLog{noon(daysAgo), operator},
						usageLedgerLog{noon(daysAgo), guest},
						usageLedgerLog{noon(daysAgo).Add(8 * time.Hour), operator},
					)
				}
				ledger := newUsageLedger(logs...)
				ledger.removeOldLogs(noon(90).Add(time.Hour))
				dashboard := NewDashboardAggregationService(ledger, nil, &config.Config{
					DashboardAgg: config.DashboardAggregationConfig{Enabled: true},
				})
				svc := NewUsageCleanupService(ledger, nil, dashboard, &config.Config{
					UsageCleanup: config.UsageCleanupConfig{Enabled: true, BatchSize: 20},
				})

				ctx := context.Background()
				task, err := svc.CreateTask(ctx, UsageCleanupFilters{
					StartTime: appTimezone.StartOfDay(noon(tc.from)),
					EndTime:   appTimezone.EndOfDay(noon(tc.to)),
					UserID:    tc.userID,
				}, 1)
				require.NoError(t, err)
				if tc.interrupted {
					ledger.timeoutAfter = 2
					svc.executeTask(ctx, task)
					require.Empty(t, ledger.markSucceeded)
					// The task goes on with what the database stored.
					stored, err := json.Marshal(task.Filters)
					require.NoError(t, err)
					task = &UsageCleanupTask{ID: task.ID, DeletedRows: 20}
					require.NoError(t, json.Unmarshal(stored, &task.Filters))
				}
				svc.executeTask(ctx, task)
				require.Len(t, ledger.markSucceeded, 1)

				synctest.Wait() // for the recompute in the background
				got := map[int]int{}
				for daysAgo := range tc.want {
					got[daysAgo] = ledger.totals[GroupUsageDate(noon(daysAgo))]
				}
				require.Equal(t, tc.want, got)
			})
		})
	}
}
