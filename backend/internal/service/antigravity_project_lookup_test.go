//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// googleStub gives out a new token. How the project lookup behaves is up to the test: status 0
// never answers, everything else takes 300 ms.
type googleStub func() (status int, body string)

func (lookup googleStub) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := http.StatusOK, `{"access_token":"new","refresh_token":"new","expires_in":3600}`
	if req.URL.Host != "oauth2.googleapis.com" {
		status, body = lookup()
	}
	var answered <-chan time.Time
	if status != 0 {
		answered = time.After(300 * time.Millisecond)
	}
	select {
	case <-answered:
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
}

func useGoogleStub(t *testing.T, lookup googleStub) {
	original := http.DefaultTransport
	http.DefaultTransport = lookup
	t.Cleanup(func() { http.DefaultTransport = original })
}

func expiredAntigravityAccount(credentials map[string]any) *savedTokenRepo {
	credentials = MergeCredentials(credentials, map[string]any{
		"access_token": "old", "refresh_token": "old", "expires_at": strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10),
	})
	return &savedTokenRepo{saved: make(chan map[string]any, 2), account: Account{
		ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Credentials: credentials,
	}}
}

// After a token refresh the gateway also looks up the project and the plan. Whatever happens to
// this lookup, the token itself is good and has to be used and saved.
func TestAntigravityRefresh_KeepsTheTokenWhenTheProjectLookupFails(t *testing.T) {
	lookups := map[string]googleStub{
		"never answers": func() (int, string) { return 0, "" },
		"is down":       func() (int, string) { return http.StatusServiceUnavailable, "{}" },
		"has no answer": func() (int, string) { return http.StatusOK, "{}" },
	}
	accounts := map[string]map[string]any{
		"project":          {"project_id": "project"},
		"fallback project": {antigravityProjectIDFallbackCredentialKey: "project"},
		"no project":       {},
	}
	for lookup, google := range lookups {
		for kind, credentials := range accounts {
			t.Run(lookup+"/"+kind, func(t *testing.T) {
				useGoogleStub(t, google)
				if kind != "no project" { // without any project the account cannot serve the request anyway
					synctest.Test(t, func(t *testing.T) {
						repo := expiredAntigravityAccount(credentials)
						oauth := &AntigravityOAuthService{}
						provider := NewAntigravityTokenProvider(repo, nil, oauth)
						provider.SetRefreshAPI(NewOAuthRefreshAPI(repo, nil), NewAntigravityTokenRefresher(oauth))
						started := time.Now()

						token, err := provider.GetAccessToken(t.Context(), &repo.account)

						waited := time.Since(started)
						time.Sleep(2 * time.Minute) // until nothing runs in the background any more
						require.NoError(t, err)
						require.Equal(t, "new", token)
						require.Equal(t, "new", repo.lastSaved()["refresh_token"])
						require.Zero(t, repo.paused.Load())
						require.Less(t, waited, antigravityRequestRefreshTimeout, "a client is waiting")
					})
				}
				synctest.Test(t, func(t *testing.T) {
					repo := expiredAntigravityAccount(credentials)
					ctx, cancel := context.WithTimeout(t.Context(), defaultTokenRefreshAttemptTimeout)
					defer cancel()

					result, err := NewOAuthRefreshAPI(repo, nil).RefreshIfNeeded(ctx, &repo.account, NewAntigravityTokenRefresher(&AntigravityOAuthService{}), time.Hour)

					require.NoError(t, err)
					require.True(t, result.Refreshed)
					saved := repo.lastSaved()
					require.Equal(t, "new", saved["access_token"])
					require.Equal(t, credentials["project_id"], saved["project_id"])
				})
			})
		}
	}
}

func TestAntigravityRefresh_StillSearchesForAMissingProject(t *testing.T) {
	calls := 0
	useGoogleStub(t, func() (int, string) {
		if calls++; calls < 5 { // two tries on two addresses
			return http.StatusServiceUnavailable, "{}"
		}
		return http.StatusOK, `{"cloudaicompanionProject":"found"}`
	})
	synctest.Test(t, func(t *testing.T) {
		repo := expiredAntigravityAccount(nil)
		info, err := (&AntigravityOAuthService{}).RefreshAccountToken(t.Context(), &repo.account)
		require.NoError(t, err)
		require.Equal(t, "found", info.ProjectID)
	})
}
