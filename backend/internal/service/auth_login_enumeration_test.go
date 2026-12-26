//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestAWrongPasswordDoesNotTellWhichAddressesHaveAnAccount(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("right-password"), bcrypt.DefaultCost)
	require.NoError(t, err)
	auth := newAuthService(&userRepoStub{usersByEmail: map[string]*User{
		"member@example.com":  {ID: 1, Email: "member@example.com", PasswordHash: string(hash), Status: StatusActive},
		"blocked@example.com": {ID: 2, Email: "blocked@example.com", PasswordHash: string(hash), Status: StatusDisabled},
	}}, nil, nil, nil)

	for route, signIn := range map[string]func(email, password string) error{
		"sign-in": func(email, password string) error {
			_, _, err := auth.Login(context.Background(), email, password)
			return err
		},
		"linking a third-party account": func(email, password string) error {
			_, err := auth.ValidatePasswordCredentials(context.Background(), email, password)
			return err
		},
	} {
		t.Run(route, func(t *testing.T) {
			// The fastest of three tries, taken in turns, so that a busy computer does not decide the result.
			fastest := map[string]time.Duration{}
			for i := 0; i < 3; i++ {
				for _, email := range []string{"member@example.com", "blocked@example.com", "nobody@example.com"} {
					start := time.Now()
					require.ErrorIs(t, signIn(email, "wrong-password"), ErrInvalidCredentials, email)
					if took := time.Since(start); fastest[email] == 0 || took < fastest[email] {
						fastest[email] = took
					}
				}
			}
			t.Log(fastest)
			require.Greater(t, fastest["nobody@example.com"], fastest["member@example.com"]/5)

			require.NoError(t, signIn("member@example.com", "right-password"))
			require.ErrorIs(t, signIn("blocked@example.com", "right-password"), ErrUserNotActive)
		})
	}
}
