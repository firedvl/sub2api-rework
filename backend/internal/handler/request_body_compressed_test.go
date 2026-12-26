//go:build unit

package handler

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestClientsLearnThatACompressedRequestIsTooLarge(t *testing.T) {
	var body bytes.Buffer
	encoder := gzip.NewWriter(&body)
	_, _ = encoder.Write([]byte(`{"model":"gpt-5.4","stream":true,"input":"` + strings.Repeat("x", 64<<20) + `"}`))
	require.NoError(t, encoder.Close())

	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/responses"} {
		rec := send(openAIRoutes(t, []service.Account{responsesAPIAccount()}, nil, nil), path, body.String(), "Content-Encoding", "gzip")

		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, path)
		require.Equal(t, "Request body too large, limit is 64MB", gjson.Get(rec.Body.String(), "error.message").String(), path)
	}

	rec := send(openAIRoutes(t, []service.Account{responsesAPIAccount()}, nil, nil), "/v1/responses", body.String(),
		"Content-Encoding", "gzip", "User-Agent", "codex_exec/0.180.0 (Mac OS 27.2.1; arm64)", "Originator", "codex_exec")

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "context_length_exceeded", gjson.Get(rec.Body.String(), "error.code").String(), "Codex sums up the chat only for this code")
}
