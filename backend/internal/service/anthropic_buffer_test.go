package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const bufferedStart = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-5-6","content":[],"usage":{"input_tokens":10}}}` + "\n\n"
const bufferedEnd = "event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n" +
	"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"

func bufferedBlock(index int, block string) string {
	return fmt.Sprintf("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":%d,\"content_block\":%s}\n\n", index, block)
}

func bufferedDelta(index int, delta string) string {
	return fmt.Sprintf("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":%d,\"delta\":%s}\n\n", index, delta)
}

func runBufferedBridge(bridge claudeBridge, body string) (*httptest.ResponseRecorder, int, int, error) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	input, output, err := bridge.run(c, resp)
	return rec, input, output, err
}

func TestAnthropicBufferedBlocks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := bufferedStart +
		bufferedBlock(0, `{"type":"thinking","thinking":"initial "}`) +
		bufferedBlock(1, `{"type":"text","text":"answer "}`) +
		bufferedDelta(1, `{"type":"text_delta","text":"part "}`) +
		bufferedBlock(2, `{"type":"tool_use","name":"lookup","id":"tool_1","input":{ }}`) +
		bufferedDelta(2, `{"type":"input_json_delta","partial_json":"{\"query\":"}`) +
		bufferedDelta(0, `{"type":"thinking_delta","thinking":"thought"}`) +
		bufferedDelta(1, `{"type":"text_delta","text":"two"}`) +
		bufferedDelta(2, `{"type":"input_json_delta","partial_json":"\"done\"}"}`) +
		bufferedDelta(999, `{"type":"text_delta","text":"invalid"}`)
	for _, bridge := range claudeBridges() {
		if bridge.stream {
			continue
		}
		t.Run(bridge.name, func(t *testing.T) {
			rec, input, output, err := runBufferedBridge(bridge, body+bufferedEnd)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, 10, input)
			require.Equal(t, 5, output)
			require.Contains(t, rec.Body.String(), "answer part two")
			require.Contains(t, rec.Body.String(), "initial thought")
			require.Contains(t, rec.Body.String(), `{\"query\":\"done\"}`)
			require.NotContains(t, rec.Body.String(), "invalid")
			require.NotPanics(t, func() {
				other, _, _, err := runBufferedBridge(bridge, body+bufferedDelta(-1, `{"type":"text_delta","text":"invalid"}`)+bufferedEnd)
				require.NoError(t, err)
				require.NotContains(t, other.Body.String(), "invalid")
			})
		})
	}
}

func TestAnthropicBufferedMessageReset(t *testing.T) {
	for _, keepSignatures := range []bool{false, true} {
		buffered := bufferedAnthropicResponse{keepSignatures: keepSignatures}
		index := 0
		for _, seed := range []string{"first", "second"} {
			buffered.observe(&apicompat.AnthropicStreamEvent{
				Type: "message_start", Message: &apicompat.AnthropicResponse{
					Content: []apicompat.AnthropicContentBlock{{Type: "thinking", Thinking: seed, Signature: seed}},
				},
			})
			for _, part := range []string{"A", "B"} {
				buffered.observe(&apicompat.AnthropicStreamEvent{
					Type: "content_block_delta", Index: &index, Delta: &apicompat.AnthropicDelta{Type: "thinking_delta", Thinking: part},
				})
				buffered.observe(&apicompat.AnthropicStreamEvent{
					Type: "content_block_delta", Index: &index, Delta: &apicompat.AnthropicDelta{Type: "signature_delta", Signature: part},
				})
			}
			require.Equal(t, seed+"AB", buffered.message.Content[0].Thinking)
			wantSignature := seed
			if keepSignatures {
				wantSignature += "AB"
			}
			require.Equal(t, wantSignature, buffered.message.Content[0].Signature)
		}
	}
}

func BenchmarkAnthropicBufferedResponse(b *testing.B) {
	gin.SetMode(gin.TestMode)
	bridge := claudeBridges()[1]
	fragment := strings.Repeat("x", 32)
	for _, sample := range []struct{ name, initial, delta, end string }{
		{"text", `{"type":"text"}`, `{"type":"text_delta","text":"` + fragment + `"}`, ""},
		{"thinking", `{"type":"thinking"}`, `{"type":"thinking_delta","thinking":"` + fragment + `"}`, ""},
		{"json", `{"type":"tool_use","name":"lookup","id":"tool_1","input":{}}`, `{"type":"input_json_delta","partial_json":"` + fragment + `"}`, bufferedDelta(0, `{"type":"input_json_delta","partial_json":"\"}"}`)},
	} {
		for _, count := range []int{4, 4096} {
			body := bufferedStart + bufferedBlock(0, sample.initial)
			if sample.name == "json" {
				body += bufferedDelta(0, `{"type":"input_json_delta","partial_json":"{\"query\":\""}`)
			}
			body += strings.Repeat(bufferedDelta(0, sample.delta), count) + sample.end + bufferedEnd
			b.Run(fmt.Sprintf("%s/%d", sample.name, count), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rec, input, output, err := runBufferedBridge(bridge, body)
					if err != nil || rec.Code != http.StatusOK || input != 10 || output != 5 || rec.Body.Len() < count*32 {
						b.Fatalf("unexpected result: status=%d bytes=%d usage=%d/%d error=%v", rec.Code, rec.Body.Len(), input, output, err)
					}
				}
			})
		}
	}
}
