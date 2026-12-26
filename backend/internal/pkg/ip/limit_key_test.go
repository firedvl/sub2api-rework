package ip

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLimitKey(t *testing.T) {
	for clientIP, want := range map[string]string{
		"198.51.100.7":                "198.51.100.7",
		"::ffff:198.51.100.7":         "198.51.100.7",
		"2001:db8:1:2::1":             "2001:db8:1:2::",
		"2001:db8:1:2:aaaa:bbbb:c:d":  "2001:db8:1:2::",
		"2001:db8:1:3::1":             "2001:db8:1:3::",
		" 2001:DB8:1:2:ffff::9 ":      "2001:db8:1:2::",
		"fe80::1%en0":                 "fe80::",
		"::1":                         "::",
		"":                            "",
		"unknown":                     "",
		"198.51.100.7:1234":           "",
		"198.51.100.0/24":             "",
		"[2001:db8:1:2::1]:1234":      "",
		"2001:db8:1:2::1, 192.0.2.44": "",
	} {
		require.Equal(t, want, LimitKey(clientIP), "%q", clientIP)
	}
}
