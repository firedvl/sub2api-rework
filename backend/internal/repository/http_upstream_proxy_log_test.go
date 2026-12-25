//go:build unit

package repository

import (
	"bytes"
	"log/slog"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"

	"github.com/stretchr/testify/require"
)

func TestTLSFingerprintLogsDoNotContainTheProxyPassword(t *testing.T) {
	for _, isolation := range []string{
		config.ConnectionPoolIsolationProxy,
		config.ConnectionPoolIsolationAccount,
		config.ConnectionPoolIsolationAccountProxy,
	} {
		t.Run(isolation, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(previous) })
			cfg := &config.Config{}
			cfg.Gateway.ConnectionPoolIsolation = isolation
			upstream := NewHTTPUpstream(cfg)

			// The second call reuses the client, the third one replaces it.
			for _, password := range []string{"s3cret-pass", "s3cret-pass", "s3cret-other"} {
				req, err := http.NewRequest(http.MethodGet, "https://api.example.com/v1/models", nil)
				require.NoError(t, err)
				_, err = upstream.DoWithTLS(req, "http://operator:"+password+"@127.0.0.1:1", 7, 1, &tlsfingerprint.Profile{Name: "test"})
				require.Error(t, err)
			}

			require.Contains(t, logs.String(), "tls_fingerprint_creating_new_client")
			require.Contains(t, logs.String(), "tls_fingerprint_reusing_client")
			require.Contains(t, logs.String(), "127.0.0.1:1")
			require.NotContains(t, logs.String(), "s3cret")
		})
	}
}
