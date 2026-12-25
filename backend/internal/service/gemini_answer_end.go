package service

import (
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/gin-gonic/gin"
)

// geminiAnswerFailover lets another account try when Google's answer broke off before
// the client got any of it. It blames the answer, not the account.
func geminiAnswerFailover(failure *gemini.AnswerError) *UpstreamFailoverError {
	body, _ := json.Marshal(gin.H{"error": gin.H{"code": failure.Status, "status": failure.Reason, "message": failure.Message}})
	return &UpstreamFailoverError{StatusCode: failure.Status, ResponseBody: body}
}

// geminiStreamFailure is the event that tells a client in the middle of a stream that
// Google's answer broke off. It also shows operators the failure.
//
// Return the result of such a stream without an error: the client knows, and Google
// charges for the tokens.
func geminiStreamFailure(c *gin.Context, failure *gemini.AnswerError) *apicompat.AnthropicStreamEvent {
	message := sanitizeUpstreamErrorMessage(failure.Message)
	MarkResponseCommitted(c)
	MarkOpsStreamFailure(c, "upstream_error", failure.Reason, message, failure.Status)
	return &apicompat.AnthropicStreamEvent{
		Type:  "error",
		Error: &apicompat.AnthropicStreamError{Type: failure.ClaudeType(), Message: message},
	}
}
