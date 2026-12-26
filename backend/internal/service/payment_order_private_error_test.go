//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/provider"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestABuyerDoesNotReadTheAddressOfAPaymentProviderThatIsDown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	easyPay, err := provider.NewEasyPay("instance", map[string]string{
		"pid": "1000", "pkey": "merchant-key", "apiBase": gone.URL,
		"notifyUrl": "https://shop.example.com/notify", "returnUrl": "https://shop.example.com/return",
	})
	require.NoError(t, err)
	_, err = easyPay.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID: "order-1", Amount: "10.00", PaymentType: payment.TypeAlipay, Subject: "Balance",
	})
	require.ErrorContains(t, err, "127.0.0.1", "the log line of the service gets this error")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	response.ErrorFrom(c, classifyCreatePaymentError(CreateOrderRequest{PaymentType: payment.TypeAlipay}, payment.TypeEasyPay, err))
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "PAYMENT_GATEWAY_ERROR", "the console explains the error by this reason")
	require.NotContains(t, recorder.Body.String(), "127.0.0.1")
}
