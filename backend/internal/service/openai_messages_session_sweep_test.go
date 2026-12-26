//go:build unit

package service

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAICompatDigestFindsLongestPrefixWithinScope(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 10}
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 2, "first", "short", "")
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 2, "first-second", "long", "")
	history := "first-second" + strings.Repeat("-more", 256)
	key, prefix := svc.findOpenAICompatAnthropicDigestPromptCacheKey(account, 2, history)
	require.Equal(t, "long", key)
	require.Equal(t, "first-second", prefix)
	key, _ = svc.findOpenAICompatAnthropicDigestPromptCacheKey(account, 3, history)
	require.Empty(t, key)
	key, _ = svc.findOpenAICompatAnthropicDigestPromptCacheKey(&Account{ID: 11}, 2, history)
	require.Empty(t, key)
}

func TestOpenAICompatDigestAdvanceKeepsReplacement(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 1}
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old", "a", "")
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old", "b", "")
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old-more", "a", "old")
	key, _ := svc.findOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old")
	require.Equal(t, "b", key)
	svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old-other", "b", "old")
	key, _ = svc.findOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "old")
	require.Empty(t, key)
}

func TestOpenAICompatExpiredSessions(t *testing.T) {
	for _, source := range []string{"state", "digest"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				svc := &OpenAIGatewayService{}
				account := &Account{ID: 1}
				for i := range 1000 {
					key := strconv.Itoa(i)
					svc.bindOpenAICompatSessionTurnState(t.Context(), nil, account, key, "state")
					svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, key, "prompt", "")
				}
				time.Sleep(45 * time.Minute)
				svc.bindOpenAICompatSessionTurnState(t.Context(), nil, account, "1", "new")
				svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "1", "new", "")
				time.Sleep(20 * time.Minute)
				if source == "state" {
					svc.bindOpenAICompatSessionTurnState(t.Context(), nil, account, "2", "state")
				} else {
					svc.bindOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "2", "prompt", "")
				}
				for _, sessions := range []*sync.Map{&svc.openaiCompatSessionTurnStates, &svc.openaiCompatAnthropicDigestSessions} {
					count := 0
					sessions.Range(func(any, any) bool { count++; return true })
					require.LessOrEqual(t, count, 2)
				}
				require.Equal(t, "new", svc.getOpenAICompatSessionTurnState(t.Context(), nil, account, "1"))
				key, _ := svc.findOpenAICompatAnthropicDigestPromptCacheKey(account, 1, "1")
				require.Equal(t, "new", key)
			})
		})
	}
}
