//go:build unit

package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A setup token of the console's sign-in runs out after eight hours. The background refresh
// renews it in time, but not while the gateway was off.
func TestSetupToken_IsRefreshedBeforeARequestFailsWithIt(t *testing.T) {
	expired, valid := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	for name, tc := range map[string]struct {
		expiresAt    *time.Time
		refreshToken string
		refreshErr   error
		want         string
		refreshes    int
	}{
		"ran out":                           {expiresAt: &expired, refreshToken: "refresh", want: "new", refreshes: 1},
		"still good":                        {expiresAt: &valid, refreshToken: "refresh", want: "old"},
		"pasted, lasts a year":              {want: "old"},
		"ran out and cannot be refreshed":   {expiresAt: &expired, want: "old"},
		"ran out, provider does not answer": {expiresAt: &expired, refreshToken: "refresh", refreshErr: errors.New("timeout"), want: "old", refreshes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			credentials := map[string]any{"access_token": "old", "refresh_token": tc.refreshToken}
			if tc.expiresAt != nil {
				credentials["expires_at"] = strconv.FormatInt(tc.expiresAt.Unix(), 10)
			}
			repo := &savedTokenRepo{saved: make(chan map[string]any, 1), account: Account{
				ID: 1, Platform: PlatformAnthropic, Type: AccountTypeSetupToken, Status: StatusActive, Schedulable: true, Credentials: credentials,
			}}
			endpoint := &tokenRefresherStub{err: tc.refreshErr, credentials: map[string]any{"access_token": "new", "refresh_token": "new"}}
			provider := NewClaudeTokenProvider(repo, nil, nil)
			provider.SetRefreshAPI(NewOAuthRefreshAPI(repo, nil), endpoint)
			account := repo.account

			token, kind, err := (&GatewayService{claudeTokenProvider: provider}).GetAccessToken(context.Background(), &account)

			require.NoError(t, err)
			require.Equal(t, "oauth", kind)
			require.Equal(t, tc.want, token)
			require.Equal(t, tc.refreshes, endpoint.calls)
			if tc.want == "new" {
				require.Equal(t, "new", repo.lastSaved()["refresh_token"])
			}
		})
	}
}
