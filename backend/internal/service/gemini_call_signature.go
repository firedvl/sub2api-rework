package service

import (
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
)

const geminiCallSignatureAccountKey = "gemini_call_signature_account"

// carryGeminiCallSignatures lets the signatures of Gemini's tool calls travel through a
// Claude client that turned thinking on. Other clients do not expect thinking blocks.
func carryGeminiCallSignatures(c *gin.Context, account *Account, isGemini bool) {
	var accountID int64
	if thinks, _ := ThinkingEnabledFromContext(c.Request.Context()); thinks && isGemini {
		accountID = account.ID
	}
	c.Set(geminiCallSignatureAccountKey, accountID)
}

// wrapGeminiCallSignatures prepares the signatures of the tool calls in an answer for
// the thinking blocks that carry them.
func wrapGeminiCallSignatures(c *gin.Context, parts []map[string]any) {
	accountID := c.GetInt64(geminiCallSignatureAccountKey)
	if accountID == 0 {
		return
	}
	for _, part := range parts {
		if signature, _ := part["thoughtSignature"].(string); signature != "" && part["functionCall"] != nil {
			part["thoughtSignature"] = gemini.WrapCallSignature(accountID, signature)
		}
	}
}

// dropSignaturesFromClaudeRequest lets a Gemini model go on after it refused a signature:
// the converter then sends the placeholder. The reasoning and the tool calls stay.
func dropSignaturesFromClaudeRequest(req *antigravity.ClaudeRequest) (bool, error) {
	changed := false
	for i, message := range req.Messages {
		var blocks []map[string]any
		if json.Unmarshal(message.Content, &blocks) != nil {
			continue // a plain text
		}
		dropped := false
		for _, block := range blocks {
			if signature, _ := block["signature"].(string); signature != "" {
				delete(block, "signature")
				dropped = true
			}
		}
		if !dropped {
			continue
		}
		content, err := json.Marshal(blocks)
		if err != nil {
			return false, err
		}
		req.Messages[i].Content = content
		changed = true
	}
	return changed, nil
}
