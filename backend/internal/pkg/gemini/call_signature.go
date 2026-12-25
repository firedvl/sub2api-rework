package gemini

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// Google continues its reasoning after a tool call with the signature of the call.
// Claude's format has no place for it, and Claude Code drops unknown fields of a call.
// So the thinking block before the call carries it, like Claude's own signatures. It
// names the account, because Google refuses signatures of some other accounts.
const callSignaturePrefix = "gemini-call:"

// WrapCallSignature makes the signature of a thinking block from that of a tool call.
func WrapCallSignature(accountID int64, signature string) string {
	return callSignaturePrefix + strconv.FormatInt(accountID, 10) + ":" + signature
}

// IsCallSignature tells if a thinking block carries the signature of a tool call. Only
// Gemini can read it.
func IsCallSignature(signature string) bool {
	return strings.HasPrefix(signature, callSignaturePrefix)
}

// RestoreCallSignatures takes the signatures of tool calls out of the thinking blocks of
// a Claude request. The calls that this account made get theirs back.
func RestoreCallSignatures(body []byte, accountID int64) []byte {
	if !bytes.Contains(body, []byte(callSignaturePrefix)) {
		return body
	}
	own := WrapCallSignature(accountID, "")

	restored := make([]byte, 0, len(body))
	done := 0
	replace := func(start, end int, text string) {
		restored = append(append(restored, body[done:start]...), text...)
		done = end
	}
	gjson.GetBytes(body, "messages").ForEach(func(_, message gjson.Result) bool {
		var signature string
		message.Get("content").ForEach(func(_, block gjson.Result) bool {
			switch block.Get("type").Str {
			case "thinking":
				if carried := block.Get("signature"); IsCallSignature(carried.Str) {
					if signature = ""; strings.HasPrefix(carried.Str, own) {
						signature = carried.Str[len(own):]
					}
					replace(carried.Index, carried.Index+len(carried.Raw), `""`)
				}
			case "tool_use":
				if signature != "" && !block.Get("signature").Exists() {
					quoted, _ := json.Marshal(signature)
					replace(block.Index+1, block.Index+1, `"signature":`+string(quoted)+`,`)
				}
				signature = ""
			}
			return true
		})
		return true
	})
	return append(restored, body[done:]...)
}
