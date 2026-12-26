package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAnIPv6ClientCannotDodgeTheLimitWithNewAddresses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	router := gin.New()
	router.POST("/login", NewRateLimiter(rdb).Limit("auth-login", 20, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })
	login := func(address string) int {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = net.JoinHostPort(address, "1234")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	passed := 0
	for i := 0; i < 50; i++ {
		if login(fmt.Sprintf("2001:db8:1:2::%x", i+1)) == http.StatusOK {
			passed++
		}
	}
	require.Equal(t, 20, passed, "one IPv6 customer has at least a whole /64")

	require.Equal(t, http.StatusOK, login("2001:db8:1:3::1"), "another customer")
	for i := 0; i < 50; i++ {
		require.Equal(t, http.StatusOK, login(fmt.Sprintf("198.51.100.%d", i+1)), "IPv4 clients count per address")
	}
}
