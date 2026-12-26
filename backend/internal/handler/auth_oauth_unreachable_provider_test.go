//go:build unit

package handler

import (
	"bytes"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func captureOAuthLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	return logs
}

// finishSignIn is the visitor's browser coming back from the provider. It returns what the console page gets.
func finishSignIn(t *testing.T, callback gin.HandlerFunc, cookies map[string]string) url.Values {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/callback?code=code-123&state=state-123", nil)
	for name, value := range cookies {
		c.Request.AddCookie(encodedCookie(name, value))
	}
	callback(c)
	require.Equal(t, http.StatusFound, recorder.Code, recorder.Body.String())
	location, err := url.Parse(recorder.Header().Get("Location"))
	require.NoError(t, err)
	shown, err := url.ParseQuery(location.Fragment)
	require.NoError(t, err)
	return shown
}

func useWeChatAt(t *testing.T, tokenURL, userInfoURL string) {
	t.Helper()
	oldToken, oldUserInfo := wechatOAuthAccessTokenURL, wechatOAuthUserInfoURL
	wechatOAuthAccessTokenURL, wechatOAuthUserInfoURL = tokenURL, userInfoURL
	t.Cleanup(func() { wechatOAuthAccessTokenURL, wechatOAuthUserInfoURL = oldToken, oldUserInfo })
}

func signInProviderAnswers(t *testing.T, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestAnUnreachableSignInProviderShowsNoSecretsAndAddresses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	wechat := map[string]string{
		wechatOAuthStateCookieName: "state-123", wechatOAuthModeCookieName: "open", oauthPendingBrowserCookieName: "browser-123",
	}
	wechatPayment := map[string]string{wechatPaymentOAuthStateName: "state-123", wechatPaymentOAuthContextName: `{"payment_type":"wxpay"}`}
	email := func(provider string) map[string]string {
		return map[string]string{emailOAuthStateCookieName: "state-123", emailOAuthProviderCookie: provider}
	}
	emailHandler := func(t *testing.T, cfg config.EmailOAuthProviderConfig) *AuthHandler {
		cfg.Enabled, cfg.ClientID, cfg.ClientSecret = true, "client", "email-secret"
		cfg.AuthorizeURL, cfg.EmailsURL = gone.URL, gone.URL
		cfg.RedirectURL, cfg.FrontendRedirectURL = "https://api.example.com/callback", "/auth/oauth/callback"
		handler, client := newWeChatOAuthTestHandler(t, false)
		t.Cleanup(func() { _ = client.Close() })
		handler.settingSvc = service.NewSettingService(&wechatOAuthSettingRepoStub{}, &config.Config{GitHubOAuth: cfg, GoogleOAuth: cfg})
		return handler
	}

	for name, tc := range map[string]struct {
		secret  string
		cookies map[string]string
		handler func(t *testing.T) gin.HandlerFunc
	}{
		"WeChat, token": {"wx-open-secret", wechat, func(t *testing.T) gin.HandlerFunc {
			useWeChatAt(t, gone.URL, gone.URL)
			handler, client := newWeChatOAuthTestHandler(t, false)
			t.Cleanup(func() { _ = client.Close() })
			return handler.WeChatOAuthCallback
		}},
		"WeChat, profile": {"wechat-access", wechat, func(t *testing.T) gin.HandlerFunc {
			useWeChatAt(t, signInProviderAnswers(t, `{"access_token":"wechat-access","openid":"openid-123"}`), gone.URL)
			handler, client := newWeChatOAuthTestHandler(t, false)
			t.Cleanup(func() { _ = client.Close() })
			return handler.WeChatOAuthCallback
		}},
		"WeChat payment, token": {"wx-mp-secret", wechatPayment, func(t *testing.T) gin.HandlerFunc {
			useWeChatAt(t, gone.URL, gone.URL)
			handler, client := newWeChatOAuthTestHandlerWithSettings(t, false, wechatOAuthTestSettings("mp", "wx-mp-app", "wx-mp-secret", "/auth/wechat/callback"))
			t.Cleanup(func() { _ = client.Close() })
			return handler.WeChatPaymentOAuthCallback
		}},
		"GitHub, token": {"email-secret", email("github"), func(t *testing.T) gin.HandlerFunc {
			return emailHandler(t, config.EmailOAuthProviderConfig{TokenURL: gone.URL, UserInfoURL: gone.URL}).GitHubOAuthCallback
		}},
		"GitHub, addresses": {"email-access", email("github"), func(t *testing.T) gin.HandlerFunc {
			return emailHandler(t, config.EmailOAuthProviderConfig{
				TokenURL: signInProviderAnswers(t, `{"access_token":"email-access"}`), UserInfoURL: signInProviderAnswers(t, `{"id":1}`),
			}).GitHubOAuthCallback
		}},
		"Google, profile": {"email-access", email("google"), func(t *testing.T) gin.HandlerFunc {
			return emailHandler(t, config.EmailOAuthProviderConfig{
				TokenURL: signInProviderAnswers(t, `{"access_token":"email-access"}`), UserInfoURL: gone.URL,
			}).GoogleOAuthCallback
		}},
		"OIDC, token": {"oidc-secret", map[string]string{
			oidcOAuthStateCookieName: "state-123", oauthPendingBrowserCookieName: "browser-123",
		}, func(t *testing.T) gin.HandlerFunc {
			return newOIDCOAuthTestHandler(t, false, config.OIDCConnectConfig{
				Enabled: true, ClientID: "client", ClientSecret: "oidc-secret", IssuerURL: gone.URL,
				AuthorizeURL: gone.URL, TokenURL: gone.URL, UserInfoURL: gone.URL, Scopes: "openid",
				RedirectURL: "https://api.example.com/callback", FrontendRedirectURL: "/auth/oidc/callback", TokenAuthMethod: "client_secret_post",
			}).OIDCOAuthCallback
		}},
		"LinuxDo, token": {"linuxdo-secret", map[string]string{
			linuxDoOAuthStateCookieName: "state-123", oauthPendingBrowserCookieName: "browser-123",
		}, func(t *testing.T) gin.HandlerFunc {
			return newLinuxDoOAuthTestHandler(t, false, config.LinuxDoConnectConfig{
				Enabled: true, ClientID: "client", ClientSecret: "linuxdo-secret",
				AuthorizeURL: gone.URL, TokenURL: gone.URL, UserInfoURL: gone.URL, Scopes: "read",
				RedirectURL: "https://api.example.com/callback", FrontendRedirectURL: "/auth/linuxdo/callback", TokenAuthMethod: "client_secret_post",
			}).LinuxDoOAuthCallback
		}},
	} {
		t.Run(name, func(t *testing.T) {
			callback := tc.handler(t)
			logs := captureOAuthLogs(t)
			shown := finishSignIn(t, callback, tc.cookies)

			require.NotEmpty(t, shown.Get("error"))
			require.NotContains(t, shown.Encode(), url.QueryEscape(tc.secret))
			require.NotContains(t, shown.Encode(), "127.0.0.1")
			require.Contains(t, logs.String(), "connection refused", "the operator still sees the cause")
			require.NotContains(t, logs.String(), tc.secret)
		})
	}
}

func TestTheAnswerOfASignInProviderStillReachesTheVisitor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useWeChatAt(t, signInProviderAnswers(t, `{"errcode":40029,"errmsg":"invalid code"}`), "")
	handler, client := newWeChatOAuthTestHandler(t, false)
	t.Cleanup(func() { _ = client.Close() })

	shown := finishSignIn(t, handler.WeChatOAuthCallback, map[string]string{
		wechatOAuthStateCookieName: "state-123", wechatOAuthModeCookieName: "open", oauthPendingBrowserCookieName: "browser-123",
	})
	require.Equal(t, "wechat access token error=40029 invalid code", shown.Get("error_description"))
}

func TestDingTalkErrorsDoNotContainTheAppToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/accessToken" {
			_, _ = w.Write([]byte(`{"accessToken":"app-token","expireIn":7200}`))
			return
		}
		if r.URL.Query().Get("access_token") != "app-token" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(server.Close)
	client := &DingTalkClient{httpClient: server.Client(), cfg: dingTalkClientConfig{
		TokenURL: server.URL + "/oauth2/userAccessToken", UserInfoURL: server.URL + "/contact/users/me",
	}}

	for name, call := range map[string]func() error{
		"user":       func() error { _, err := client.GetUserIdByUnionId(t.Context(), "union"); return err },
		"department": func() error { _, err := client.GetDeptInfo(t.Context(), 1); return err },
		"staff":      func() error { _, err := client.GetStaffInfoByUserId(t.Context(), "user"); return err },
	} {
		err := call()
		require.ErrorContains(t, err, "EOF", name)
		require.NotContains(t, err.Error(), "app-token", name)
	}
}
