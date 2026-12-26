//go:build unit

package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// unsubscribeSettings can fail to read or to write, like the settings table while the database is not reachable.
type unsubscribeSettings struct {
	service.SettingRepository
	secret            string
	readErr, writeErr error
}

func (s *unsubscribeSettings) GetValue(context.Context, string) (string, error) {
	if s.secret == "" && s.readErr == nil {
		return "", service.ErrSettingNotFound
	}
	return s.secret, s.readErr
}

func (s *unsubscribeSettings) Set(context.Context, string, string) error { return s.writeErr }

func TestTheUnsubscribeLinkShowsNoDatabaseError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	down := errors.New("dial tcp 10.1.2.3:5432: connect: connection refused")
	open := func(settings *unsubscribeSettings, token string) *httptest.ResponseRecorder {
		h := NewSettingHandler(nil, "")
		h.SetNotificationEmailService(service.NewNotificationEmailService(settings, nil))
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/email-unsubscribe?token="+token, nil)
		h.UnsubscribeNotificationEmail(c)
		return recorder
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"member@example.com","event":"balance.low","exp":4102444800}`))
	mac := hmac.New(sha256.New, []byte("secret"))
	_, _ = mac.Write([]byte(payload))
	signed := payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	for name, reply := range map[string]*httptest.ResponseRecorder{
		"reading the secret":     open(&unsubscribeSettings{readErr: down}, "any.token"),
		"writing the new secret": open(&unsubscribeSettings{writeErr: down}, "any.token"),
		"saving the choice":      open(&unsubscribeSettings{secret: "secret", writeErr: down}, signed),
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, reply.Body.String(), "10.1.2.3")
			require.Equal(t, http.StatusServiceUnavailable, reply.Code, reply.Body.String())
		})
	}

	wrong := open(&unsubscribeSettings{secret: "secret"}, "any.token")
	require.Equal(t, http.StatusBadRequest, wrong.Code)
	require.Contains(t, wrong.Body.String(), "invalid unsubscribe token signature")
	require.Equal(t, http.StatusOK, open(&unsubscribeSettings{secret: "secret"}, signed).Code)
}
