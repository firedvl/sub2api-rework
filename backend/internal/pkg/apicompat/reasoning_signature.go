package apicompat

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// OpenAI and xAI go on with their reasoning from the encrypted reasoning items of their
// earlier answers. In Claude's format a thinking block carries them, as its signature. It
// names the account, because other accounts cannot read them and refuse the request.
const reasoningSignaturePrefix = "responses-reasoning:"

func reasoningSignature(accountID int64, encrypted string) string {
	return reasoningSignaturePrefix + strconv.FormatInt(accountID, 10) + ":" + encrypted
}

// IsReasoningSignature tells if a thinking block carries reasoning for the Responses API.
// Claude refuses such a block.
func IsReasoningSignature(signature string) bool {
	return strings.HasPrefix(signature, reasoningSignaturePrefix)
}

// SignReasoning prepares the encrypted reasoning in an item of an answer for the thinking
// block that carries it. The item may be nil.
func SignReasoning(accountID int64, item *ResponsesOutput) {
	if item != nil && item.Type == "reasoning" && item.EncryptedContent != "" {
		item.EncryptedContent = reasoningSignature(accountID, item.EncryptedContent)
	}
}

// RestoreReasoning gives the account the encrypted reasoning back that it made and that is
// still usable. All other signatures of the thinking blocks in a Claude request go.
func RestoreReasoning(body []byte, accountID int64, usable func(encrypted string) bool) []byte {
	if !bytes.Contains(body, []byte(`"signature"`)) {
		return body
	}
	own := reasoningSignature(accountID, "")

	restored := make([]byte, 0, len(body))
	done := 0
	gjson.GetBytes(body, "messages").ForEach(func(_, message gjson.Result) bool {
		message.Get("content").ForEach(func(_, block gjson.Result) bool {
			signature := block.Get("signature")
			if signature.Type != gjson.String || block.Get("type").Str != "thinking" {
				return true
			}
			encrypted, ok := strings.CutPrefix(signature.Str, own)
			if !ok || !usable(encrypted) {
				encrypted = ""
			}
			quoted, _ := json.Marshal(encrypted)
			restored = append(append(restored, body[done:signature.Index]...), quoted...)
			done = signature.Index + len(signature.Raw)
			return true
		})
		return true
	})
	return append(restored, body[done:]...)
}
