//go:build unit

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Bedrock, Vertex and proxies have error formats of their own. Claude clients look for
// the reason in error.message and for the kind in error.type.
func TestClaudeClientsReadWhyARequestWasRefused(t *testing.T) {
	bedrock := service.Account{
		Platform: service.PlatformAnthropic, Type: service.AccountTypeBedrock,
		Credentials: map[string]any{"auth_mode": "apikey", "api_key": "key", "aws_region": "us-east-1"},
	}
	relay := service.Account{
		Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://upstream.example"},
	}
	for _, tt := range []struct {
		name        string
		account     service.Account
		status      int
		reply, want string
	}{
		{"Bedrock", bedrock, http.StatusBadRequest, `{"message":"messages.1.content.0: extraneous key [foo] is not permitted"}`, "messages.1.content.0: extraneous key [foo] is not permitted"},
		{"Bedrock, chat too long", bedrock, http.StatusBadRequest, `{"message":"Input is too long for requested model."}`, "Input is too long for requested model."},
		{"Google", relay, http.StatusBadRequest, `{"error":{"code":400,"message":"Invalid JSON payload received.","status":"INVALID_ARGUMENT"}}`, "Invalid JSON payload received."},
		{"proxy", relay, http.StatusBadRequest, `<html><head><title>400 Bad Request</title></head></html>`, "Upstream rejected the request"},
		{"plain text", relay, http.StatusBadRequest, "invalid beta flag\n", "invalid beta flag"},
		{"Claude", relay, http.StatusBadRequest, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"},"request_id":"req_1"}`, "max_tokens: Field required"},
		{"DeepSeek", relay, http.StatusUnprocessableEntity, `{"error":{"message":"Failed to deserialize the JSON body","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`, "Failed to deserialize the JSON body"},
		{"FastAPI server", relay, http.StatusUnprocessableEntity, `{"detail":[{"loc":["body","tools",0],"msg":"Input tag 'advisor_20260301' found using 'type'"}]}`, `[{"loc":["body","tools",0],"msg":"Input tag 'advisor_20260301' found using 'type'"}]`},
	} {
		request := strings.Replace(messagesRequest(true), "gpt-5.4", "claude-sonnet-4-6", 1)
		serve := func(t *testing.T, userSlot ...func(context.Context, int64, int, string) (bool, error)) (int, string) {
			upstream := &cannedUpstream{status: tt.status, contentType: "application/json", body: strings.NewReader(tt.reply)}
			rec := serveClaudeHandler(t, "/v1/messages", request, upstream, tt.account, userSlot...)
			return rec.Code, rec.Body.String()
		}
		t.Run(tt.name, func(t *testing.T) {
			status, reply := serve(t)

			require.Equal(t, tt.status, status, reply)
			require.Equal(t, "invalid_request_error", gjson.Get(reply, "error.type").String(), reply)
			require.Equal(t, tt.want, gjson.Get(reply, "error.message").String(), reply)
			if tt.name == "Claude" {
				require.Equal(t, tt.reply, reply, "Claude's own reply is not touched")
			}
		})
		t.Run(tt.name+", after pings", func(t *testing.T) {
			_, stream := serve(t, busyOnce())

			_, failure, found := strings.Cut(stream, "event: error")
			require.True(t, found, stream)
			events := messagesEvents(t, "event: error"+failure)
			require.Len(t, events, 1, stream)
			require.Equal(t, "invalid_request_error", gjson.Get(events[0].data, "error.type").String())
			require.Equal(t, tt.want, gjson.Get(events[0].data, "error.message").String())
		})
	}
}

// busyOnce refuses the first try for a slot, so that the client gets pings.
func busyOnce() func(context.Context, int64, int, string) (bool, error) {
	tries := 0
	return func(context.Context, int64, int, string) (bool, error) {
		tries++
		return tries > 1, nil
	}
}
