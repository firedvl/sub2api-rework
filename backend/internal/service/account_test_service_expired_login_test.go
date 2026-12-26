//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

// expiringUpstream refuses the old token, as providers do once it has run out.
type expiringUpstream struct{}

func (u expiringUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, "", 0, 0)
}

func (u expiringUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	status, body := http.StatusOK, claudeProbeStart+claudeProbeTerminal+claudeProbeStop
	switch {
	case req.Header.Get("Authorization") != "Bearer new":
		status, body = http.StatusUnauthorized, `{"error":{"message":"token expired"}}`
	case strings.Contains(req.URL.Path, "/models"):
		body = `{"data":[{"id":"model","type":"model"}],"models":[{"slug":"model"}]}`
	case strings.Contains(req.URL.Host, "chatgpt.com"):
		body = `data: {"type":"response.output_item.done","item":{"type":"compaction","encrypted_content":"x"}}` + "\n\n" + `data: {"type":"response.completed"}` + "\n\n"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func useCodexModelsServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer new" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Provided authentication token is expired.","code":"token_expired"},"status":401}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.6"}]}`))
	}))
	original := chatgptCodexModelsURL
	chatgptCodexModelsURL = server.URL
	t.Cleanup(func() { chatgptCodexModelsURL = original; server.Close() })
}

func expiredLogin() map[string]any {
	return map[string]any{"access_token": "old", "refresh_token": "refresh", "chatgpt_account_id": "account",
		"expires_at": strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)}
}

type loginTestRepo struct {
	savedTokenRepo
	switchedOff string
}

func (r *loginTestRepo) SetError(_ context.Context, _ int64, message string) error {
	r.switchedOff = message
	return nil
}

// Codex asks for the model list at every start, before the background refresh came around after
// a pause. This must neither fail nor pause the ChatGPT accounts of the group.
func TestCodexModelList_RefreshesALoginThatRanOut(t *testing.T) {
	useCodexModelsServer(t)
	account := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Credentials: expiredLogin()}
	repo := &loginTestRepo{savedTokenRepo: savedTokenRepo{saved: make(chan map[string]any, 1), account: account}}
	tokens := NewOpenAITokenProvider(repo, nil, nil)
	refreshed := expiredLogin()
	refreshed["access_token"] = "new"
	tokens.SetRefreshAPI(NewOAuthRefreshAPI(repo, nil), &tokenRefresherStub{credentials: refreshed})
	svc := &OpenAIGatewayService{accountRepo: repo, openAITokenProvider: tokens, rateLimitService: NewRateLimitService(repo, nil, &config.Config{}, nil, nil)}

	_, err := svc.FetchCodexModelsManifest(context.Background(), &account, "", "")

	require.NoError(t, err)
	require.Zero(t, repo.paused.Load())
	require.Empty(t, repo.switchedOff)
}

// The operator tests an account, or fetches its models, before the background refresh came
// around. A request would refresh the token first, so these have to as well.
func TestAdminActions_RefreshALoginThatRanOut(t *testing.T) {
	useCodexModelsServer(t)
	actions := map[string]func(*AccountTestService, *Account) error{
		"test": func(s *AccountTestService, account *Account) error {
			c, _ := newTestContext()
			return s.TestAccountConnection(c, account.ID, "", "", "")
		},
		"compact test": func(s *AccountTestService, account *Account) error {
			c, _ := newTestContext()
			return s.TestAccountConnection(c, account.ID, "", "", AccountTestModeCompact)
		},
		"model list": func(s *AccountTestService, account *Account) error {
			_, _, err := s.fetchUpstreamModelList(context.Background(), account)
			return err
		},
	}
	for name, login := range map[string]Account{
		"Claude login":       {Platform: PlatformAnthropic, Type: AccountTypeOAuth},
		"Claude setup token": {Platform: PlatformAnthropic, Type: AccountTypeSetupToken},
		"ChatGPT login":      {Platform: PlatformOpenAI, Type: AccountTypeOAuth},
	} {
		for action, run := range actions {
			t.Run(name+"/"+action, func(t *testing.T) {
				account := login
				account.ID, account.Status, account.Schedulable = 1, StatusActive, true
				account.Credentials = expiredLogin()
				repo := &loginTestRepo{savedTokenRepo: savedTokenRepo{saved: make(chan map[string]any, 1), account: account}}
				refresher := &tokenRefresherStub{credentials: map[string]any{"access_token": "new", "refresh_token": "new", "chatgpt_account_id": "account"}}
				api := NewOAuthRefreshAPI(repo, nil)
				claudeTokens, openAITokens := NewClaudeTokenProvider(repo, nil, nil), NewOpenAITokenProvider(repo, nil, nil)
				claudeTokens.SetRefreshAPI(api, refresher)
				openAITokens.SetRefreshAPI(api, refresher)
				svc := &AccountTestService{accountRepo: repo, httpUpstream: expiringUpstream{}, cfg: &config.Config{}, claudeTokenProvider: claudeTokens,
					openaiGatewayService: &OpenAIGatewayService{openAITokenProvider: openAITokens}}

				require.NoError(t, run(svc, &account))
				require.Empty(t, repo.switchedOff, "a test must not switch off a healthy account")
			})
		}
	}
}
