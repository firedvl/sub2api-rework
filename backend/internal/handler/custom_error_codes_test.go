//go:build unit

package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// An operator can choose the provider errors that may stop an account. All others are
// tried again on the same account, which only makes sense if the answer can change.
func TestCustomErrorCodesDoNotHideMistakesOfTheClient(t *testing.T) {
	const tooLong = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 213462 tokens > 200000 maximum"},"request_id":"req_1"}`
	const tooLarge = `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`
	const noModel = `{"type":"error","error":{"type":"not_found_error","message":"model: claude-sonnet-4-6"}}`

	for name, passthrough := range map[string]bool{"": false, ", passthrough": true} {
		account := service.Account{
			Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
			Credentials: map[string]any{
				"api_key": "sk-test", "base_url": "https://upstream.example",
				"custom_error_codes_enabled": true, "custom_error_codes": []any{float64(http.StatusTooManyRequests)},
			},
			Extra: map[string]any{"anthropic_passthrough": passthrough},
		}
		for _, tt := range []struct {
			name        string
			status      int
			reply, want string
			wantStatus  int
		}{
			{"chat too long", http.StatusBadRequest, tooLong, "prompt is too long: 213462 tokens > 200000 maximum", http.StatusBadRequest},
			{"request too large", http.StatusRequestEntityTooLarge, tooLarge, "Request exceeds the maximum size", http.StatusRequestEntityTooLarge},
			{"unknown model", http.StatusNotFound, noModel, "Upstream request failed", http.StatusBadGateway},
		} {
			t.Run(tt.name+name, func(t *testing.T) {
				upstream := &refusingUpstream{cannedUpstream: cannedUpstream{status: tt.status, contentType: "application/json"}, reply: tt.reply}

				rec := serveClaudeHandler(t, "/v1/messages", strings.Replace(messagesRequest(true), "gpt-5.4", "claude-sonnet-4-6", 1), upstream, account)

				require.Equal(t, 1, upstream.requests, "the same request gets the same answer")
				require.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
				require.Equal(t, tt.want, gjson.Get(rec.Body.String(), "error.message").String())
			})
		}
	}
}
