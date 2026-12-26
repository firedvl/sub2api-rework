//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// xAI, LM Studio and others put the text directly into "error".
func TestClientsLearnWhyAProviderWithPlainErrorTextRefused(t *testing.T) {
	const (
		tooLong = `{"code":"Client specified an invalid argument","error":"This model's maximum prompt length is 131072 but the request contains 537812 tokens."}`
		noTools = `{"error":"The model does not support tools"}`
	)
	grok := apiKeyAccount(service.PlatformGrok, map[string]any{}, nil)
	for _, tt := range []struct {
		name, path, body string
		account          service.Account
		reply, want      string
	}{
		{"Codex on Grok", "/v1/responses", `{"model":"grok-4.5","stream":true,"input":"hi"}`, grok, tooLong, "This model's maximum prompt length is 131072 but the request contains 537812 tokens."},
		{"Chat on Grok", "/v1/chat/completions", `{"model":"grok-4.5","stream":true,"messages":[{"role":"user","content":"hi"}]}`, grok, tooLong, "This model's maximum prompt length is 131072 but the request contains 537812 tokens."},
		{"Claude Code on Grok", "/v1/messages", `{"model":"grok-4.5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, grok, tooLong, "prompt is too long: 537812 tokens > 131072 maximum"},
		{"Codex on LM Studio", "/v1/responses", `{"model":"gpt-5.4","stream":true,"input":"hi"}`, chatOnlyAccount(), noTools, "The model does not support tools"},
		{"Chat on LM Studio", "/v1/chat/completions", `{"model":"gpt-5.4","messages":[{"role":"user","content":"hi"}]}`, chatOnlyAccount(), noTools, "The model does not support tools"},
		{"Claude Code on LM Studio", "/v1/messages", `{"model":"gpt-5.4","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`, chatOnlyAccount(), noTools, "The model does not support tools"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := &refusingUpstream{cannedUpstream: cannedUpstream{status: http.StatusBadRequest, contentType: "application/json"}, reply: tt.reply}

			rec := serveOpenAIAccounts(t, tt.path, tt.body, []service.Account{tt.account}, upstream, nil)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, tt.want, gjson.Get(rec.Body.String(), "error.message").String())
		})
	}
}
