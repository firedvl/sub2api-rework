package proxyurl

import (
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// accountProxyURL builds the URL in the same way as service.Proxy does.
func accountProxyURL(host string) string {
	proxy := url.URL{Scheme: "socks5", Host: net.JoinHostPort(host, "1080"), User: url.UserPassword("operator", "s3cret-pass")}
	return proxy.String()
}

func TestParseErrorsNeverRepeatThePassword(t *testing.T) {
	for _, raw := range []string{
		accountProxyURL("http://proxy.example.com"),
		accountProxyURL("proxy.example.com:1080"),
		accountProxyURL("proxy.example.com/path"),
		accountProxyURL("proxy example.com"),
		"http://operator:s3cret-pass/word@proxy.example.com:1080",
		"http://operator:s3cret-pass@proxy.example.com:port",
		"http://operator:s3cret-pass%zz@proxy.example.com:1080",
		"http://operator:s3cret-pass@:1080",
	} {
		_, _, err := Parse(raw)

		require.Error(t, err, raw)
		require.NotContains(t, err.Error(), "s3cret")
	}
}

func TestRedactedIsSafeToLog(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                   "direct",
		"http://proxy.example.com:3128":      "http://proxy.example.com:3128",
		accountProxyURL("proxy.example.com"): "socks5h://operator:xxxxx@proxy.example.com:1080",
		accountProxyURL("http://proxy.example.com"):           "invalid proxy URL: check the protocol, host, port, username and password",
		"http://operator:s3cret-pass/word@proxy.example:1080": "invalid proxy URL: check the protocol, host, port, username and password",
	} {
		require.Equal(t, want, Redacted(raw))
	}
}
