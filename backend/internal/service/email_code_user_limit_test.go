//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// userCodeCache keeps codes and the count per user like the Redis cache does, and fails on a canceled context.
type userCodeCache struct {
	emailCacheStub
	mu     sync.Mutex
	codes  map[string]*VerificationCodeData
	counts map[int64]int64
}

func newUserCodeCache() *userCodeCache {
	return &userCodeCache{codes: map[string]*VerificationCodeData{}, counts: map[int64]int64{}}
}

func (c *userCodeCache) get(ctx context.Context, key string) (*VerificationCodeData, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if data := c.codes[key]; data != nil {
		return data, ctx.Err()
	}
	return nil, errors.New("no code")
}

func (c *userCodeCache) set(ctx context.Context, key string, data *VerificationCodeData) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes[key] = data
	return nil
}

func (c *userCodeCache) GetVerificationCode(ctx context.Context, email string) (*VerificationCodeData, error) {
	return c.get(ctx, "bind:"+email)
}

func (c *userCodeCache) SetVerificationCode(ctx context.Context, email string, data *VerificationCodeData, _ time.Duration) error {
	return c.set(ctx, "bind:"+email, data)
}

func (c *userCodeCache) GetNotifyVerifyCode(ctx context.Context, email string) (*VerificationCodeData, error) {
	return c.get(ctx, "notify:"+email)
}

func (c *userCodeCache) SetNotifyVerifyCode(ctx context.Context, email string, data *VerificationCodeData, _ time.Duration) error {
	return c.set(ctx, "notify:"+email, data)
}

func (c *userCodeCache) GetNotifyCodeUserRate(ctx context.Context, userID int64) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[userID], ctx.Err()
}

func (c *userCodeCache) IncrNotifyCodeUserRate(ctx context.Context, userID int64, _ time.Duration) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[userID]++
	return c.counts[userID], nil
}

func (srv *fakeSMTPServer) recipients() int {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	n := 0
	for _, cmd := range srv.commands {
		if strings.HasPrefix(strings.ToUpper(cmd), "RCPT") {
			n++
		}
	}
	return n
}

// hangingUpClient is a request whose client disconnects while its mail is being sent.
type hangingUpClient struct {
	context.Context
	mailSent func() bool
}

func (c hangingUpClient) Err() error {
	if c.mailSent() {
		return context.Canceled
	}
	return nil
}

// Both routes write to an address of the user's choice.
var userCodeRoutes = []string{"new login address", "notification address"}

type sendUserCode func(ctx context.Context, userID int64, email string) error

func newUserCodeRoute(route string, settings map[string]string) sendUserCode {
	users := &userRepoStub{usersByID: map[int64]*User{
		1: {ID: 1, Email: "one@example.com"},
		2: {ID: 2, Email: "two@example.com"},
	}}
	cache := newUserCodeCache()
	if route == "new login address" {
		auth := newAuthService(users, settings, cache, nil)
		return func(ctx context.Context, userID int64, email string) error {
			return auth.SendEmailIdentityBindCode(ctx, userID, email)
		}
	}
	mail := NewEmailService(&settingRepoStub{values: settings}, cache)
	profile := &UserService{userRepo: users}
	return func(ctx context.Context, userID int64, email string) error {
		return profile.SendNotifyEmailCode(ctx, userID, email, mail, cache)
	}
}

func TestAUserCannotMakeTheMailServerWriteToManyStrangers(t *testing.T) {
	const tries = 4 * notifyCodeUserRateLimit
	stranger := func(i int) string { return fmt.Sprintf("stranger%d@example.net", i) }

	for _, route := range userCodeRoutes {
		setUp := func(t *testing.T) (*fakeSMTPServer, map[string]string, sendUserCode) {
			smtpServer, port := startFakeSMTPServer(t, false, false)
			settings := map[string]string{
				SettingKeySMTPHost:     "127.0.0.1",
				SettingKeySMTPPort:     strconv.Itoa(port),
				SettingKeySMTPUsername: "mailer",
				SettingKeySMTPPassword: "secret",
				SettingKeySMTPFrom:     "noreply@example.com",
			}
			return smtpServer, settings, newUserCodeRoute(route, settings)
		}
		atOnce := func(send func(i int)) {
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < tries; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					send(i)
				}()
			}
			close(start)
			wg.Wait()
		}

		t.Run(route+", one after the other", func(t *testing.T) {
			smtpServer, _, send := setUp(t)
			for i := 0; i < notifyCodeUserRateLimit; i++ {
				require.NoError(t, send(context.Background(), 1, stranger(i)))
			}
			require.ErrorIs(t, send(context.Background(), 1, "next@example.net"), ErrNotifyCodeUserRateLimit)
			require.Equal(t, notifyCodeUserRateLimit, smtpServer.recipients())
			require.NoError(t, send(context.Background(), 2, "friend@example.net"), "the limit is per user")
		})

		t.Run(route+", all at once", func(t *testing.T) {
			smtpServer, _, send := setUp(t)
			atOnce(func(i int) { _ = send(context.Background(), 1, stranger(i)) })
			require.GreaterOrEqual(t, smtpServer.recipients(), 1)
			require.LessOrEqual(t, smtpServer.recipients(), notifyCodeUserRateLimit)
		})

		t.Run(route+", hanging up during each mail", func(t *testing.T) {
			smtpServer, _, send := setUp(t)
			for i := 0; i < tries; i++ {
				before := smtpServer.recipients()
				_ = send(hangingUpClient{context.Background(), func() bool { return smtpServer.recipients() > before }}, 1, stranger(i))
			}
			require.Equal(t, notifyCodeUserRateLimit, smtpServer.recipients())
		})

		t.Run(route+", a double click sends one mail", func(t *testing.T) {
			smtpServer, _, send := setUp(t)
			atOnce(func(int) { _ = send(context.Background(), 1, "friend@example.net") })
			require.Equal(t, 1, smtpServer.recipients())
		})

		t.Run(route+", a failing mail server does not use up the limit", func(t *testing.T) {
			smtpServer, settings, send := setUp(t)
			settings[SettingKeySMTPHost] = ""
			for i := 0; i < tries; i++ {
				require.ErrorIs(t, send(context.Background(), 1, stranger(i)), ErrEmailNotConfigured)
			}
			settings[SettingKeySMTPHost] = "127.0.0.1"
			require.NoError(t, send(context.Background(), 1, "friend@example.net"))
			require.Equal(t, 1, smtpServer.recipients())
		})
	}
}
