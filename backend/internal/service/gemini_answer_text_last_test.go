//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// `claude -p` and the Agent SDK report the last content block as the result. A block
// after the answer, or an answer in two blocks, makes them print nothing or half of it.
func TestTheAnswerOfGeminiIsOneBlockAtTheEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const signed = `"thoughtSignature":"sig"`
	for name, chunks := range map[string][]string{
		"no signature":                  {`{"text":"Leo eats "}`, `{"text":"fish."}`},
		"in an empty part at the end":   {`{"text":"Leo eats "}`, `{"text":"fish."}`, `{"text":"",` + signed + `}`},
		"on the last part":              {`{"text":"Leo eats "}`, `{"text":"fish.",` + signed + `}`},
		"on the first part":             {`{"text":"Leo eats ",` + signed + `}`, `{"text":"fish."}`},
		"on the thought and at the end": {`{"text":"Hm.","thought":true,` + signed + `}`, `{"text":"Leo eats fish.",` + signed + `}`},
	} {
		for _, account := range []*Account{geminiSignalTestAccount(), newAntigravityCompatAccount(AccountTypeOAuth)} {
			for _, stream := range []string{"true", "false"} {
				t.Run(name+"/"+account.Platform+"/stream="+stream, func(t *testing.T) {
					var answer strings.Builder
					for i, chunk := range chunks {
						finish := ""
						if i == len(chunks)-1 {
							finish = `,"finishReason":"STOP"`
						}
						_, _ = answer.WriteString(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[` + chunk + `]}` + finish + `}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}` + "\n\n")
					}
					body := []byte(`{"model":"gemini-3.1-pro-high","max_tokens":1000,"stream":` + stream + `,"thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"What does Leo eat?"}]}`)
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
					upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(answer.String()))}}

					var err error
					if account.Platform == PlatformAntigravity {
						_, err = newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, upstream).Forward(c.Request.Context(), c, account, body, false)
					} else {
						if stream == "false" {
							t.Skip("Google answers these in one piece")
						}
						_, err = (&GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}}).Forward(c.Request.Context(), c, account, body)
					}

					require.NoError(t, err)
					blocks := claudeBlocks(t, rec.Body.String())
					require.NotEmpty(t, blocks, rec.Body.String())
					require.Equal(t, "text: Leo eats fish.", blocks[len(blocks)-1])
				})
			}
		}
	}
}
