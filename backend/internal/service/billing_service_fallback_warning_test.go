//go:build unit

package service

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFallbackPricingWarningBounds(t *testing.T) {
	svc := newTestBillingService()
	logs := captureStdLog(t)
	oversized := "claude-" + strings.Repeat("x", 513)
	price, err := svc.GetModelPricing(oversized)
	require.NoError(t, err)
	require.NotNil(t, price)
	if strings.Contains(logs.String(), oversized) {
		t.Error("the warning contains an oversized model name")
	}
	for i := range 3000 {
		_, err := svc.GetModelPricing("claude-" + strconv.Itoa(i))
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() { _, _ = svc.GetModelPricing("claude-common") })
	}
	wg.Wait()
	require.Equal(t, 1, strings.Count(logs.String(), "fallback pricing for model: claude-common"))
	require.LessOrEqual(t, len(svc.fallbackWarnSeen), 1000)
}
