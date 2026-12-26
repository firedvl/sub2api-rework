package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type openAICompatSessionTurnStateBinding struct {
	TurnState string
	ExpiresAt time.Time
}

func openAICompatSessionKey(c *gin.Context, account *Account, promptCacheKey string) string {
	key := strings.TrimSpace(promptCacheKey)
	if account == nil || key == "" {
		return ""
	}
	apiKeyID := int64(0)
	if c != nil {
		apiKeyID = getAPIKeyIDFromContext(c)
	}
	return strings.Join([]string{
		strconv.FormatInt(account.ID, 10),
		strconv.FormatInt(apiKeyID, 10),
		key,
	}, "\x00")
}

func (s *OpenAIGatewayService) getOpenAICompatSessionTurnState(_ context.Context, c *gin.Context, account *Account, promptCacheKey string) string {
	if s == nil {
		return ""
	}
	key := openAICompatSessionKey(c, account, promptCacheKey)
	if key == "" {
		return ""
	}
	raw, ok := s.openaiCompatSessionTurnStates.Load(key)
	if !ok {
		return ""
	}
	binding, ok := raw.(openAICompatSessionTurnStateBinding)
	if ok && !binding.ExpiresAt.IsZero() && time.Now().After(binding.ExpiresAt) {
		s.openaiCompatSessionTurnStates.CompareAndDelete(key, binding)
		return ""
	}
	return binding.TurnState
}

func (s *OpenAIGatewayService) bindOpenAICompatSessionTurnState(_ context.Context, c *gin.Context, account *Account, promptCacheKey, turnState string) {
	if s == nil {
		return
	}
	key := openAICompatSessionKey(c, account, promptCacheKey)
	state := strings.TrimSpace(turnState)
	if key == "" || state == "" {
		return
	}
	now := time.Now()
	s.openaiCompatSessionTurnStates.Store(key, openAICompatSessionTurnStateBinding{
		TurnState: state,
		ExpiresAt: now.Add(s.openAIWSResponseStickyTTL()),
	})
	s.sweepOpenAICompatSessions(now)
}

// Ended chats do not read their bindings again. Let one writer per minute
// clean both maps, even if only one kind of binding is still being written.
func (s *OpenAIGatewayService) sweepOpenAICompatSessions(now time.Time) {
	next := s.openaiCompatNextSweep.Load()
	if now.Unix() < next || !s.openaiCompatNextSweep.CompareAndSwap(next, now.Unix()+60) {
		return
	}
	s.openaiCompatSessionTurnStates.Range(func(key, value any) bool {
		if binding, ok := value.(openAICompatSessionTurnStateBinding); ok && !binding.ExpiresAt.IsZero() && now.After(binding.ExpiresAt) {
			s.openaiCompatSessionTurnStates.CompareAndDelete(key, value)
		}
		return true
	})
	s.openaiCompatAnthropicDigestSessions.Range(func(key, value any) bool {
		if binding, ok := value.(openAICompatAnthropicDigestBinding); ok && !binding.ExpiresAt.IsZero() && !now.Before(binding.ExpiresAt) {
			s.openaiCompatAnthropicDigestSessions.CompareAndDelete(key, value)
		}
		return true
	})
}
