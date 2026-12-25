package service

import (
	"encoding/json"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// decodeAnthropicStreamEvent parses one upstream event. Error texts are cleaned
// here because they reach clients and logs.
func decodeAnthropicStreamEvent(payload string) (apicompat.AnthropicStreamEvent, error) {
	var event apicompat.AnthropicStreamEvent
	err := json.Unmarshal([]byte(payload), &event)
	if event.Error != nil {
		event.Error.Message = sanitizeUpstreamErrorMessage(event.Error.Message)
	}
	return event, err
}

func anthropicBridgeClientGone(c *gin.Context) bool {
	return c.Request != nil && c.Request.Context().Err() != nil
}

// anthropicBridgeFailureStatus is the HTTP status for a client that waits for the
// whole answer when the upstream stream broke off.
func anthropicBridgeFailureStatus(c *gin.Context) int {
	if anthropicBridgeClientGone(c) {
		return antigravityStatusClientClosed
	}
	return http.StatusBadGateway
}

// reportAnthropicStreamFailure shows operators a failure that the client received
// inside an HTTP 200 stream.
func reportAnthropicStreamFailure(c *gin.Context, failure *apicompat.ResponsesError, requestID string) {
	logger.L().Warn("upstream Claude stream broke off",
		zap.String("request_id", requestID),
		zap.String("code", failure.Code),
		zap.String("message", failure.Message),
	)
	MarkOpsStreamFailure(c, "upstream_error", failure.Code, failure.Message, http.StatusBadGateway)
}
