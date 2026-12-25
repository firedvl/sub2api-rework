//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type groupChangeAccountRepo struct {
	*batchAccountQueryRepo
	account *Account
}

func (r *groupChangeAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

// Keys without a group use the accounts without a group. An account that gets its first
// group leaves that pool, and one that loses its last group joins it.
func TestSchedulerAccountGroupsEventRefreshesTheUngroupedPool(t *testing.T) {
	for name, current := range map[string][]int64{"first group": {7}, "last group removed": nil} {
		t.Run(name, func(t *testing.T) {
			cache := newBulkEventSnapshotCache()
			account := &Account{ID: 1, Platform: PlatformOpenAI, GroupIDs: current}
			svc := newBulkEventTestService(cache, &groupChangeAccountRepo{newBatchAccountQueryRepo(), account})

			err := svc.handleOutboxEvent(context.Background(), SchedulerOutboxEvent{
				EventType: SchedulerOutboxEventAccountGroupsChanged, AccountID: &account.ID,
				Payload: map[string]any{"group_ids": []any{int64(7)}},
			}, make(map[batchSeenKey]struct{}))

			require.NoError(t, err)
			require.ElementsMatch(t, schedulerBucketsForTest([]int64{0, 7}, PlatformOpenAI), cache.capturedBuckets())
		})
	}
}
