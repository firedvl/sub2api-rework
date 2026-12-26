//go:build unit

package service

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// slowTokenEndpoint replaces the refresh token as soon as a request arrives, as OAuth
// providers do, and answers later. Who hangs up before the answer never sees the new token.
type slowTokenEndpoint struct {
	requested chan struct{}
	answer    chan struct{}
}

func (e *slowTokenEndpoint) CanRefresh(*Account) bool                  { return true }
func (e *slowTokenEndpoint) NeedsRefresh(*Account, time.Duration) bool { return true }
func (e *slowTokenEndpoint) CacheKey(account *Account) string          { return account.Platform }
func (e *slowTokenEndpoint) Refresh(ctx context.Context, account *Account) (map[string]any, error) {
	close(e.requested)
	select {
	case <-e.answer:
		return MergeCredentials(account.Credentials, map[string]any{"access_token": "new", "refresh_token": "new"}), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type savedTokenRepo struct {
	mockAccountRepoForGemini
	account Account
	saved   chan map[string]any
	paused  atomic.Int32
}

func (r *savedTokenRepo) GetByID(ctx context.Context, _ int64) (*Account, error) {
	account := r.account
	return &account, ctx.Err()
}

func (r *savedTokenRepo) UpdateCredentials(ctx context.Context, _ int64, credentials map[string]any) error {
	if ctx.Err() == nil {
		r.saved <- credentials
	}
	return ctx.Err()
}

func (r *savedTokenRepo) lastSaved() map[string]any {
	select {
	case credentials := <-r.saved:
		return credentials
	default:
		return nil
	}
}

func (r *savedTokenRepo) UpdateGrokOAuthCredentialsIfUnchanged(ctx context.Context, id int64, _ map[string]any, _ *int64, credentials map[string]any) (bool, error) {
	err := r.UpdateCredentials(ctx, id, credentials)
	return err == nil, err
}

func (r *savedTokenRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	r.paused.Add(1)
	return nil
}

func TestTokenRefresh_SurvivesTheRequestThatStartedIt(t *testing.T) {
	type tokenGetter func(context.Context, *Account) (string, error)
	providers := map[string]func(AccountRepository, *OAuthRefreshAPI, OAuthRefreshExecutor) tokenGetter{
		PlatformAnthropic: func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewClaudeTokenProvider(repo, nil, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessToken
		},
		PlatformOpenAI: func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewOpenAITokenProvider(repo, nil, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessToken
		},
		PlatformGemini: func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewGeminiTokenProvider(repo, nil, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessToken
		},
		PlatformAntigravity: func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewAntigravityTokenProvider(repo, nil, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessToken
		},
		PlatformGrok: func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewGrokTokenProvider(repo, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessToken
		},
		PlatformGrok + " account test": func(repo AccountRepository, api *OAuthRefreshAPI, executor OAuthRefreshExecutor) tokenGetter {
			p := NewGrokTokenProvider(repo, nil)
			p.SetRefreshAPI(api, executor)
			return p.GetAccessTokenForManualTest
		},
	}
	for name, newGetter := range providers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			platform := name
			if name == PlatformGrok+" account test" {
				platform = PlatformGrok
			}
			expired := strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)
			repo := &savedTokenRepo{saved: make(chan map[string]any, 1), account: Account{
				ID: 1, Platform: platform, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
				Credentials: map[string]any{"access_token": "old", "refresh_token": "old", "expires_at": expired, "project_id": "project"},
			}}
			endpoint := &slowTokenEndpoint{requested: make(chan struct{}), answer: make(chan struct{})}
			getAccessToken := newGetter(repo, NewOAuthRefreshAPI(repo, nil), endpoint)

			ctx, clientLeaves := context.WithCancel(context.Background())
			requestEnded := make(chan struct{})
			go func() {
				defer close(requestEnded)
				account := repo.account
				_, _ = getAccessToken(ctx, &account)
			}()
			<-endpoint.requested
			clientLeaves()
			select {
			case <-requestEnded:
			case <-time.After(5 * time.Second):
				t.Fatal("the request keeps its slot although the client is gone")
			}
			close(endpoint.answer)

			select {
			case credentials := <-repo.saved:
				require.Equal(t, "new", credentials["refresh_token"])
			case <-time.After(2 * time.Second):
				t.Error("the new refresh token is lost, and the old one no longer works")
			}
			require.Zero(t, repo.paused.Load(), "a client that leaves says nothing about the account")
		})
	}
}
