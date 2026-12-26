package repository

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/enttest"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// Bulk edit can take accounts out of every group. Nothing else is written then, so the
// scheduler only learns about it from this event.
func TestBindGroups_RemovingEveryGroupTellsTheScheduler(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:bind_groups?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	client := enttest.NewClient(t, enttest.WithOptions(dbent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	accountID := mustCreateAPIKeyRepoAccount(t, ctx, client, "account")
	group, err := client.Group.Create().SetName("group").Save(ctx)
	require.NoError(t, err)
	_, err = client.AccountGroup.Create().SetAccountID(accountID).SetGroupID(group.ID).SetPriority(1).Save(ctx)
	require.NoError(t, err)

	exec := &recordingSQLExecutor{result: rowsAffectedResult(1)}
	repo := newAccountRepositoryWithSQL(client, exec, nil)
	require.NoError(t, repo.BindGroups(ctx, accountID, []int64{}))

	remaining, err := repo.loadAccountGroupIDs(ctx, accountID)
	require.NoError(t, err)
	require.Empty(t, remaining)
	require.Len(t, exec.execArgs, 1)
	require.Contains(t, exec.execQueries[0], "INSERT INTO scheduler_outbox")
	require.Equal(t, service.SchedulerOutboxEventAccountGroupsChanged, exec.execArgs[0][0])
	require.Equal(t, &accountID, exec.execArgs[0][1])
	payload, ok := exec.execArgs[0][3].([]byte)
	require.True(t, ok, "expected a JSON payload, got %T", exec.execArgs[0][3])
	require.JSONEq(t, fmt.Sprintf(`{"group_ids":[%d]}`, group.ID), string(payload), "the group that has to let go of the account")
}
