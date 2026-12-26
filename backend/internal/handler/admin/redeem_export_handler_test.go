package admin

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupRedeemExportRouter() (*gin.Engine, *stubAdminService) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	adminSvc := newStubAdminService()

	h := NewRedeemHandler(adminSvc, nil)
	router.GET("/api/v1/admin/redeem-codes/export", h.Export)
	return router, adminSvc
}

func TestRedeemExportPassesSearchAndSort(t *testing.T) {
	router, adminSvc := setupRedeemExportRouter()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/redeem-codes/export?type=balance&status=unused&search=ABC&sort_by=value&sort_order=asc", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, 1, adminSvc.lastListRedeemCodes.calls)
	require.Equal(t, "balance", adminSvc.lastListRedeemCodes.codeType)
	require.Equal(t, "unused", adminSvc.lastListRedeemCodes.status)
	require.Equal(t, "ABC", adminSvc.lastListRedeemCodes.search)
	require.Equal(t, "value", adminSvc.lastListRedeemCodes.sortBy)
	require.Equal(t, "asc", adminSvc.lastListRedeemCodes.sortOrder)
}

type pagedRedeemExport struct {
	*stubAdminService
	second func() ([]service.RedeemCode, int64, error)
}

func (s *pagedRedeemExport) ListRedeemCodes(ctx context.Context, page, size int, kind, status, search, sortBy, order string) ([]service.RedeemCode, int64, error) {
	if kind != "balance" || status != "unused" || search != "ABC" || sortBy != "value" || order != "asc" {
		return nil, 0, errors.New("export filters changed")
	}
	if page == 2 {
		return s.second()
	}
	if page != 1 {
		return nil, 0, errors.New("unexpected page")
	}
	rows := make([]service.RedeemCode, min(1000, size))
	for i := range rows {
		rows[i].ID = int64(i + 1)
	}
	return rows, 1001, nil
}

func TestRedeemExportReadsEveryPageBeforeSendingCSV(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  []service.RedeemCode
		total int64
		err   error
	}{
		{"complete", []service.RedeemCode{{ID: 1001}}, 1001, nil},
		{"failed", nil, 0, errors.New("interrupted")},
		{"missing", nil, 1001, nil},
		{"changed", []service.RedeemCode{{ID: 1001}}, 1002, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &pagedRedeemExport{newStubAdminService(), func() ([]service.RedeemCode, int64, error) {
				return tc.rows, tc.total, tc.err
			}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/?type=balance&status=unused&search=ABC&sort_by=value&sort_order=asc", nil)
			NewRedeemHandler(mock, nil).Export(c)
			if tc.name != "complete" {
				require.GreaterOrEqual(t, rec.Code, 400)
				require.Empty(t, rec.Header().Get("Content-Disposition"))
				return
			}
			require.Equal(t, http.StatusOK, rec.Code)
			rows, err := csv.NewReader(rec.Body).ReadAll()
			require.NoError(t, err)
			require.Equal(t, 1002, len(rows))
			require.Equal(t, "1001", rows[1001][0])
		})
	}
}

func TestRedeemExportSortDefaults(t *testing.T) {
	router, adminSvc := setupRedeemExportRouter()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/redeem-codes/export", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, 1, adminSvc.lastListRedeemCodes.calls)
	require.Equal(t, "id", adminSvc.lastListRedeemCodes.sortBy)
	require.Equal(t, "desc", adminSvc.lastListRedeemCodes.sortOrder)
}
