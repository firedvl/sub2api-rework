package repository

import (
	"context"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestScheduledTestClaimDue_OnlyOneRunnerGetsTheSlot(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	now, next := time.Now(), time.Now().Add(30*time.Minute)
	repo := NewScheduledTestPlanRepository(db)

	for _, changedRows := range []int64{1, 0} {
		mock.ExpectExec(`UPDATE scheduled_test_plans SET last_run_at = \$2, next_run_at = \$3.*WHERE id = \$1 AND enabled = true AND next_run_at <= \$2`).
			WithArgs(int64(1), now, next).WillReturnResult(sqlmock.NewResult(0, changedRows))
		claimed, err := repo.ClaimDue(context.Background(), 1, now, next)
		require.NoError(t, err)
		require.Equal(t, changedRows == 1, claimed)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
