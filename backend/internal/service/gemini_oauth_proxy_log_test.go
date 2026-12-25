//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"

	"github.com/stretchr/testify/require"
)

func TestGeminiSignInDoesNotLogTheProxyPassword(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	proxies := &mockGeminiProxyRepo{getByIDFunc: func(context.Context, int64) (*Proxy, error) {
		return &Proxy{Protocol: "http", Host: "proxy.example.com", Port: 3128, Username: "operator", Password: "s3cret-pass"}, nil
	}}
	var usedProxy string
	client := &mockGeminiOAuthClient{exchangeCodeFunc: func(_ context.Context, _, _, _, _, proxyURL string) (*geminicli.TokenResponse, error) {
		usedProxy = proxyURL
		return nil, errors.New("stop here")
	}}
	svc := NewGeminiOAuthService(proxies, client, nil, nil, &config.Config{})
	defer svc.Stop()
	svc.sessionStore.Set("session", &geminicli.OAuthSession{State: "state", CodeVerifier: "verifier", OAuthType: "code_assist", CreatedAt: time.Now()})

	proxyID := int64(7)
	_, err := svc.ExchangeCode(context.Background(), &GeminiExchangeCodeInput{SessionID: "session", State: "state", Code: "code", ProxyID: &proxyID})

	require.ErrorContains(t, err, "stop here")
	require.Equal(t, "http://operator:s3cret-pass@proxy.example.com:3128", usedProxy)
	require.Contains(t, logs.String(), "proxy.example.com:3128")
	require.NotContains(t, logs.String(), "s3cret")
}
