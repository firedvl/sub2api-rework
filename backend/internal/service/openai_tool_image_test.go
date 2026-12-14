package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func toolImageFixture(test *testing.T) string {
	test.Helper()
	var buffer bytes.Buffer
	require.NoError(test, png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 24, 24))))
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes())
}

func TestOpenAIToolImageVision(test *testing.T) {
	for _, kind := range []string{"function_call_output", "custom_tool_call_output", "mcp_tool_call_output"} {
		body := []byte(`{"input":[{"type":"` + kind + `","output":[{"type":"input_\u0069mage","file_id":"file_1"}]}]}`)
		require.True(test, OpenAIRequestBodyMayContainImageInput(body), kind)
		var decoded map[string]any
		require.NoError(test, json.Unmarshal(body, &decoded))
		require.Error(test, validateCodexSparkInput(decoded, "gpt-5.3-codex-spark"), kind)
	}
	require.False(test, OpenAIRequestBodyMayContainImageInput([]byte(`{"input":[{"type":"function_call_output","output":"input_image data:image/png;base64,"},{"type":"message","output":[{"type":"input_image"}]}]}`)))
}

func TestForwardOpenAIToolImages(test *testing.T) {
	gin.SetMode(gin.TestMode)
	good := toolImageFixture(test)
	for _, mode := range []string{"normal", "passthrough"} {
		test.Run(mode, func(check *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}}\n\ndata: [DONE]\n\n")),
			}}
			cfg := &config.Config{}
			cfg.Gateway.ForceCodexCLI = true
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			account := &Account{ID: 9, Name: "fixture", Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1,
				Credentials: map[string]any{"access_token": "fixture", "chatgpt_account_id": "fixture"},
				Extra:       map[string]any{"openai_passthrough": mode == "passthrough"}}
			web, _ := gin.CreateTestContext(httptest.NewRecorder())
			web.Request = httptest.NewRequest("POST", "/responses", nil)
			web.Request.Header.Set("User-Agent", "Codex Desktop/0.177.4")
			web.Set("api_key", &APIKey{Group: &Group{AllowImageGeneration: false}})
			SetOpenAIClientTransport(web, OpenAIClientTransportHTTP)
			body := []byte(`{"model":"gpt-6.3-astra","stream":true,"store":false,"instructions":"fixture","input":[
                {"type":"message","role":"user","content":[{"type":"input_text","text":"private-prompt"}]},
                {"type":"function_call","name":"view_image","arguments":"{}","call_id":"call_private"},
                {"type":"function_call_output","call_id":"call_private","output":[
                    {"type":"input_text","text":"private-text"},
                    {"type":"input_image","image_url":"` + good + `","detail":"original"},
                    {"type":"input_image","image_url":"data:image/png;base64,"},
                    {"type":"input_image","image_url":"data:image/png;base64,private-bad-data"},
                    {"type":"input_image","image_url":"` + good[:len(good)-28] + `"}]},
                {"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]}`)
			core, entries := observer.New(zap.WarnLevel)
			_, err := svc.Forward(logger.IntoContext(context.Background(), zap.New(core)), web, account, body)
			require.NoError(check, err)
			result := gjson.GetBytes(upstream.lastBody, "input.2")
			require.Equal(check, "function_call_output", result.Get("type").String())
			require.Equal(check, gjson.GetBytes(upstream.lastBody, "input.1.call_id").String(), result.Get("call_id").String())
			require.Equal(check, "private-text", result.Get("output.0.text").String())
			require.Equal(check, good, result.Get("output.1.image_url").String())
			require.Equal(check, "original", result.Get("output.1.detail").String())
			require.Len(check, result.Get("output").Array(), 5)
			for _, part := range result.Get("output").Array()[2:] {
				require.Equal(check, "input_text", part.Get("type").String())
				require.Contains(check, part.Get("text").String(), "Tool image unavailable")
				require.False(check, part.Get("image_url").Exists())
			}
			require.Equal(check, "continue", gjson.GetBytes(upstream.lastBody, "input.3.content.0.text").String())
			warnings := entries.FilterMessage("openai.tool_image_invalid").All()
			require.Len(check, warnings, 1)
			fields := warnings[0].ContextMap()
			require.EqualValues(check, 3, fields["invalid_count"])
			require.EqualValues(check, 2, fields["input_index"])
			require.EqualValues(check, 2, fields["part_index"])
			require.Equal(check, "view_image", fields["tool"])
			encoded, err := json.Marshal(fields)
			require.NoError(check, err)
			require.NotContains(check, string(encoded), "private")
			require.NotContains(check, string(encoded), "data:image")
		})
	}
}

func TestOpenAIRejectedImageDiagnostics(test *testing.T) {
	request := []byte(`{"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://private.example/image"}]},
        {"type":"function_call","name":"private-name","call_id":"private-id"},
        {"type":"function_call_output","call_id":"private-id","output":[{"type":"input_image","file_id":"private-file"}]}]}`)
	core, entries := observer.New(zap.WarnLevel)
	ctx := logger.IntoContext(context.Background(), zap.New(core))
	body := []byte(`{"error":{"code":"invalid_value","message":"The image data you provided does not represent a valid image. private-data","param":"input"}}`)
	require.Equal(test, body, sanitizeOpenAIImageRejection(ctx, 500, request, body))
	unrelated := []byte(`{"error":{"code":"invalid_value","message":"Bad request"}}`)
	require.Equal(test, unrelated, sanitizeOpenAIImageRejection(ctx, 400, request, unrelated))
	require.NotContains(test, string(sanitizeOpenAIImageRejection(ctx, 400, request, body)), "private")
	warnings := entries.All()
	require.Len(test, warnings, 1)
	require.Equal(test, "openai.input_image_rejected", warnings[0].Message)
	fields := warnings[0].ContextMap()
	require.EqualValues(test, 1, fields["tool_images"])
	require.EqualValues(test, 1, fields["message_images"])
	require.Equal(test, "other", fields["first_tool"])
	encoded, err := json.Marshal(fields)
	require.NoError(test, err)
	require.NotContains(test, string(encoded), "private")
}

func TestOpenAIToolImageNoRewrite(test *testing.T) {
	body := []byte(`{"input":[
        {"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,bad!"}]},
        {"type":"function_call_output","output":"literal input_image data:image/png;base64,"},
        {"type":"custom_tool_call_output","output":[{"type":"input_image","image_url":"https://example.org/file"}]},
        {"type":"mcp_tool_call_output","output":[{"type":"input_image","file_id":"file_1"}]},
        {"type":"function_call_output","output":[{"type":"input_image","image_url":"` + toolImageFixture(test) + `"}]}
    ]}`)
	core, entries := observer.New(zap.WarnLevel)
	require.Equal(test, body, normalizeOpenAIToolImages(logger.IntoContext(context.Background(), zap.New(core)), body))
	require.Empty(test, entries.All())
}

func TestOpenAIToolImageFraming(test *testing.T) {
	var gifData, jpegData bytes.Buffer
	pixels := image.NewRGBA(image.Rect(0, 0, 32, 32))
	require.NoError(test, gif.Encode(&gifData, pixels, nil))
	require.NoError(test, jpeg.Encode(&jpegData, pixels, nil))
	for _, data := range [][]byte{gifData.Bytes(), jpegData.Bytes()} {
		require.Empty(test, checkOpenAIToolImageBytes(bytes.NewReader(data)))
		require.Equal(test, "truncated", checkOpenAIToolImageBytes(bytes.NewReader(data[:len(data)-3])))
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	require.NoError(test, err)
	require.Empty(test, checkOpenAIToolImageBytes(bytes.NewReader(webp)))
	require.Equal(test, "truncated", checkOpenAIToolImageBytes(bytes.NewReader(webp[:len(webp)-4])))
	comment := make([]byte, 8193-jpegData.Len())
	comment[0], comment[1] = 0xff, 0xfe
	binary.BigEndian.PutUint16(comment[2:], uint16(len(comment)-2))
	split := bytes.Join([][]byte{jpegData.Bytes()[:2], comment, jpegData.Bytes()[2:]}, nil)
	_, err = jpeg.Decode(bytes.NewReader(split))
	require.NoError(test, err)
	require.Empty(test, checkOpenAIToolImageBytes(bytes.NewReader(split)))
}

func TestOpenAIToolImageOnlyResult(test *testing.T) {
	for _, kind := range []string{"function_call_output", "custom_tool_call_output", "mcp_tool_call_output"} {
		request := []byte(`{"input":[{"type":"` + kind + `","call_id":"example","output":[{"type":"input_\u0069mage","image_url":"data:image/png;base64,YWJj"}]}]}`)
		result := normalizeOpenAIToolImages(context.Background(), request)
		require.True(test, gjson.ValidBytes(result))
		require.Equal(test, "input_text", gjson.GetBytes(result, "input.0.output.0.type").String())
		require.False(test, OpenAIRequestBodyMayContainImageInput(result))
		require.Equal(test, "example", gjson.GetBytes(result, "input.0.call_id").String())
	}
}
