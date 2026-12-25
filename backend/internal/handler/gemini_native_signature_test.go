//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// signatureCheck answers 400 to a thought signature of another Google backend, as
// Google does, and keeps the signatures of every request.
type signatureCheck struct {
	service.HTTPUpstream
	accepts string
	seen    []string
}

func (u *signatureCheck) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	signature := gjson.GetBytes(body, "contents.1.parts.0.thoughtSignature").Str
	u.seen = append(u.seen, signature)
	status, answer := http.StatusOK, geminiHello
	if signature != u.accepts && signature != "skip_thought_signature_validator" {
		status, answer = http.StatusBadRequest, `{"error":{"code":400,"message":"Corrupted thought signature.","status":"INVALID_ARGUMENT"}}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(answer))}, nil
}

func (u *signatureCheck) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// Google continues its reasoning with the signature of the last call. Replacing it
// with the placeholder costs that reasoning and the cached prompt behind it.
func TestGeminiClientsKeepTheirThoughtSignatures(t *testing.T) {
	const toolRound = `{"contents":[
		{"role":"user","parts":[{"text":"What does Leo eat?"}]},
		{"role":"model","parts":[{"functionCall":{"name":"look_up","args":{}},"thoughtSignature":"real"}]},
		{"role":"user","parts":[{"functionResponse":{"name":"look_up","response":{"content":"fish"}}}]}]}`

	for name, test := range map[string]struct {
		accepts string
		sent    []string
	}{
		"the gateway no longer knows the chat": {"real", []string{"real"}},
		"the chat began on another account":    {"other", []string{"real", "skip_thought_signature_validator"}},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &signatureCheck{accepts: test.accepts}

			rec := testGroup{platform: service.PlatformGemini}.serve(t, "/v1beta/models/gemini-3.1-pro-preview:generateContent", toolRound, upstream, geminiGroupAccounts()["Gemini"])

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, test.sent, upstream.seen)
		})
	}
}
