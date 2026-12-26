//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

// At this depth gjson overflows the stack, which ends the process for everyone.
func TestOneDeeplyNestedRequestDoesNotStopTheGateway(t *testing.T) {
	deep := `{"model":"gpt-5.4","messages":` + strings.Repeat("[", 10_000_000)
	unused := &cannedUpstream{status: http.StatusOK, contentType: "application/json", body: strings.NewReader(`{}`)}

	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		t.Run("OpenAI group "+path, func(t *testing.T) {
			rec := serveOpenAI(t, path, deep, responsesAPIAccount(), unused)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		})
		t.Run("Claude group "+path, func(t *testing.T) {
			rec := serveClaude(t, path, deep, unused, false)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
	t.Run("Grok voice", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/tts", strings.NewReader(deep))
		_, err := readGrokVoiceGatewayBody(c)
		require.ErrorIs(t, err, pkghttputil.ErrJSONTooDeep)
	})
}
