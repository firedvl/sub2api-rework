//go:build unit

package middleware

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPanelPublicLimitCountsAnIPv6ClientOnce(t *testing.T) {
	allower := &fakePanelAllower{}
	router := newPanelTestRouter((&PanelRateLimiter{
		limiter:        allower,
		settingService: newPanelRateLimitTestService(t, `{"enabled":true,"user_rpm":0,"heavy_rpm":0,"exempt_admin":true,"public_ip_rpm":3}`),
	}).PublicIP(), nil)

	passed := 0
	for i := 0; i < 10; i++ {
		if performPanelRequest(router, fmt.Sprintf("[2001:db8:1:2::%x]:1000", i+1)).Code == http.StatusOK {
			passed++
		}
	}
	require.Equal(t, 3, passed)
	require.Equal(t, http.StatusOK, performPanelRequest(router, "[2001:db8:1:3::1]:1000").Code, "another customer")

	// Private networks are still not counted at all.
	for i := 0; i < 10; i++ {
		require.Equal(t, http.StatusOK, performPanelRequest(router, "[fd00:1:2:3::8]:1000").Code)
	}
	require.Len(t, allower.counts, 2)
}
