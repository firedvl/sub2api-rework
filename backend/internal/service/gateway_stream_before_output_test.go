//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A provider that hangs up before its first event has not answered. Another account can
// do that, also if the client got pings while it waited for a free place.
func TestStreamThatEndsBeforeTheAnswerSwitchesAccounts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const start = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n\n"
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	loops := map[string]func(*GatewayService, *gin.Context, *http.Response) (*streamingResult, error){
		"normal": func(s *GatewayService, c *gin.Context, resp *http.Response) (*streamingResult, error) {
			return s.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "model", "model", false)
		},
		"pass-through": func(s *GatewayService, c *gin.Context, resp *http.Response) (*streamingResult, error) {
			return s.handleStreamingResponseAnthropicAPIKeyPassthrough(context.Background(), resp, c, account, time.Now(), "model")
		},
	}
	for loop, run := range loops {
		for ending, end := range map[string]error{"breaks": io.ErrUnexpectedEOF, "just ends": io.EOF} {
			for before, pings := range map[string]string{"": "", ", after pings": ": ping\n\n"} {
				t.Run(loop+", "+ending+before, func(t *testing.T) {
					serve := func(answer string) (*streamingResult, error) {
						c, _ := gin.CreateTestContext(httptest.NewRecorder())
						c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
						if pings != "" {
							_, _ = c.Writer.WriteString(pings)
						}
						return run(newMinimalGatewayService(), c, &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: &streamReadCloser{payload: []byte(answer), err: end}})
					}

					result, err := serve("")
					var failover *UpstreamFailoverError
					require.True(t, errors.As(err, &failover), "%v", err)
					require.Nil(t, result)
					require.Equal(t, http.StatusBadGateway, failover.StatusCode)
					require.NotEmpty(t, ExtractUpstreamErrorMessage(failover.ResponseBody))

					result, err = serve(start)
					require.Error(t, err)
					require.False(t, errors.As(err, &failover), "the client has a part of the answer")
					require.Equal(t, 5, result.usage.InputTokens)
				})
			}
		}
	}
}
