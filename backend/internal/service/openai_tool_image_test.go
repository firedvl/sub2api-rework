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
	"strconv"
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

func TestOpenAIToolImageRejectionRecovery(t *testing.T) {
	good := toolImageFixture(t)
	corrupt, err := base64.StdEncoding.DecodeString(strings.SplitN(good, ",", 2)[1])
	require.NoError(t, err)
	data := bytes.Index(corrupt, []byte("IDAT"))
	require.Positive(t, data)
	corrupt[data+4] ^= 0xff // Broken compressed data, valid PNG signature and IEND.
	broken := "data:image/png;base64," + base64.StdEncoding.EncodeToString(corrupt)
	for _, tc := range []struct {
		name, image, param, reason string
	}{
		{"corrupt", broken, "input", "invalid_png"},
		{"indexed", good, "input[1].output[33].image_url", "provider_index"},
		{"wrong_mime", strings.Replace(good, "image/png", "image/jpeg", 1), "input", "data_url"},
	} {
		for _, mode := range []string{"normal", "passthrough"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				parts := make([]string, 56)
				for i := range parts {
					url := good
					if i == 33 {
						url = tc.image
					}
					parts[i] = `{"type":"input_image","image_url":"` + url + `","detail":"original"}`
				}
				body := []byte(`{"model":"gpt-6.3-astra","stream":true,"store":false,"instructions":"preserve","input":[
					{"type":"function_call","name":"view_image","arguments":"{}","call_id":"call_fixture"},
					{"type":"function_call_output","call_id":"call_fixture","output":[` + strings.Join(parts, ",") + `,{"type":"input_text","text":"keep this text"}]},
					{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]}`)
				response := `{"error":{"code":"invalid_value","message":"The image data you provided does not represent a valid image. private-value","param":"` + tc.param + `"}}`
				upstream := &httpUpstreamRecorder{responses: []*http.Response{
					newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, response),
					{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
						Body: io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}}\n\ndata: [DONE]\n\n"))},
				}}
				account := newOpenAIOAuthNamespaceTestAccount()
				account.Extra = map[string]any{"openai_passthrough": mode == "passthrough"}
				svc := newOpenAIRejectedFieldTestService(upstream)
				svc.cfg.Gateway.ForceCodexCLI = true
				web := newOpenAIRejectedFieldTestContext(body)
				web.Set("api_key", &APIKey{Group: &Group{AllowImageGeneration: false}})
				SetOpenAIClientTransport(web, OpenAIClientTransportHTTP)
				core, entries := observer.New(zap.WarnLevel)
				result, err := svc.Forward(logger.IntoContext(context.Background(), zap.New(core)), web, account, body)
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Len(t, upstream.bodies, 2)
				before, after := upstream.bodies[0], upstream.bodies[1]
				require.True(t, gjson.ValidBytes(after))
				require.Equal(t, int64(57), gjson.GetBytes(after, "input.1.output.#").Int())
				require.Equal(t, gjson.GetBytes(before, "input.1.call_id").String(), gjson.GetBytes(after, "input.1.call_id").String())
				require.Equal(t, "keep this text", gjson.GetBytes(after, "input.1.output.56.text").String())
				require.Equal(t, "continue", gjson.GetBytes(after, "input.2.content.0.text").String())
				original := gjson.GetBytes(before, "input.1.output").Array()
				for i, part := range gjson.GetBytes(after, "input.1.output").Array() {
					if i != 33 {
						require.Equal(t, original[i].Raw, part.Raw)
					} else if tc.reason == "data_url" {
						require.Equal(t, good, part.Get("image_url").String())
						require.Equal(t, "original", part.Get("detail").String())
					} else {
						require.Equal(t, "input_text", part.Get("type").String())
						require.Contains(t, part.Get("text").String(), "Tool image unavailable")
					}
				}
				retries := entries.FilterMessage("openai.tool_image_recovery").All()
				require.Len(t, retries, 1)
				fields := retries[0].ContextMap()
				require.EqualValues(t, 1, fields["changed"])
				require.EqualValues(t, 33, fields["part_index"])
				require.Equal(t, tc.reason, fields["reason"])
				encoded, err := json.Marshal(fields)
				require.NoError(t, err)
				require.NotContains(t, string(encoded), "private-value")
				require.NotContains(t, string(encoded), "data:image")
				require.NotContains(t, string(encoded), "call_fixture")
			})
		}
	}
}

func TestOpenAIToolImageReplayedHistory(t *testing.T) {
	good := toolImageFixture(t)
	pixels, err := base64.StdEncoding.DecodeString(strings.SplitN(good, ",", 2)[1])
	require.NoError(t, err)
	i := bytes.Index(pixels, []byte("IDAT"))
	require.Positive(t, i)
	pixels[i+5] ^= 1
	bad := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pixels)
	var history []string
	for idx := 0; idx < 56; idx++ {
		id := strconv.Itoa(idx)
		url := good
		if idx == 27 {
			url = bad
		}
		history = append(history,
			`{"type":"function_call","call_id":"call_`+id+`","name":"view_image","arguments":"{}"}`,
			`{"type":"function_call_output","call_id":"call_`+id+`","output":[{"type":"input_text","text":"result `+id+`"},{"type":"input_image","image_url":"`+url+`"}]}`)
	}
	body := []byte(`{"input":[` + strings.Join(history, ",") + `,{"type":"message","role":"user","content":"continue"}]}`)
	web := newOpenAIRejectedFieldTestContext(body)
	state := openAIResponsesRejectedFieldRetryStateForRequest(web, body)
	generic := []byte(`{"error":{"code":"invalid_value","message":"The image data you provided does not represent a valid image.","param":"input"}}`)
	require.Equal(t, body, normalizeOpenAIToolImages(context.Background(), body))
	recovered := retryRejectedOpenAIToolImages(context.Background(), web, newOpenAIRejectedFieldTestAccount(), state, 400, body, generic)
	require.NotNil(t, recovered)
	brokenPart := []byte(`{"type":"input_image","image_url":"` + bad + `"}`)
	require.Equal(t, bytes.Replace(body, brokenPart, []byte(unavailableToolImage), 1), recovered)
	require.Equal(t, 55, bytes.Count(recovered, []byte(good)))
}

func TestOpenAIToolImageRetryBoundaries(t *testing.T) {
	good := toolImageFixture(t)
	body := []byte(`{"input":[
		{"type":"message","role":"user","content":[{"type":"input_image","image_url":"` + good + `"}]},
		{"type":"function_call_output","call_id":"call_1","output":[
			{"type":"input_text","text":"before"},
			{"type":"input_image","image_url":"` + good + `"},
			{"type":"input_image","image_url":"https://private.example/path"},
			{"type":"input_image","file_id":"file_private"}]}]}`)
	account := newOpenAIRejectedFieldTestAccount()
	other := *account
	other.Platform = PlatformAnthropic
	targeted := []byte(`{"error":{"code":"invalid_image","param":"input.1.output.1.image_url"}}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name     string
		status   int
		response string
	}{
		{"generic", 400, `{"error":{"code":"invalid_image","param":"input"}}`},
		{"unrelated", 400, `{"error":{"code":"invalid_value","param":"input[1].output[1].image_url","message":"bad field"}}`},
		{"user_attachment", 400, `{"error":{"code":"invalid_image","param":"input[0].content[0].image_url"}}`},
		{"wrong_item", 400, `{"error":{"code":"invalid_image","param":"input[0].output[0]"}}`},
		{"text", 400, `{"error":{"code":"invalid_image_url","param":"input[1].output[0]"}}`},
		{"out_of_range", 400, `{"error":{"code":"image_parse_error","param":"input[1].output[99]"}}`},
		{"oversized", 400, `{"error":{"code":"image_too_large","param":"input[1].output[1].image_url"}}`},
		{"unrelated_field", 400, `{"error":{"code":"invalid_image","param":"input[1].output[1].detail"}}`},
		{"bad_index", 400, `{"error":{"code":"invalid_image","param":"input[9999999999999999999999999].output[1]"}}`},
		{"rate_limit", 429, string(targeted)},
		{"server_error", 500, string(targeted)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			web := newOpenAIRejectedFieldTestContext(body)
			state := openAIResponsesRejectedFieldRetryStateForRequest(web, body)
			require.Nil(t, retryRejectedOpenAIToolImages(context.Background(), web, account, state, tc.status, body, []byte(tc.response)))
			require.Zero(t, state.budget.attempts)
		})
	}

	web := newOpenAIRejectedFieldTestContext(body)
	state := openAIResponsesRejectedFieldRetryStateForRequest(web, body)
	require.Nil(t, retryRejectedOpenAIToolImages(ctx, web, account, state, 400, body, targeted))
	require.Nil(t, retryRejectedOpenAIToolImages(context.Background(), web, &other, state, 400, body, targeted))
	require.Zero(t, state.budget.attempts)
	recovered := retryRejectedOpenAIToolImages(context.Background(), web, account, state, 400, body, targeted)
	require.NotEmpty(t, recovered)
	for _, path := range []string{"input.0", "input.1.call_id", "input.1.output.0", "input.1.output.2", "input.1.output.3"} {
		require.Equal(t, gjson.GetBytes(body, path).Raw, gjson.GetBytes(recovered, path).Raw, path)
	}
	require.Equal(t, "input_text", gjson.GetBytes(recovered, "input.1.output.1.type").String())
	second := openAIResponsesRejectedFieldRetryStateForRequest(web, body)
	require.Nil(t, retryRejectedOpenAIToolImages(context.Background(), web, account, second, 400, body, targeted))
	require.Equal(t, 1, second.budget.attempts)
	require.True(t, second.Allow([]byte(`{"input":[]}`)), "other request repairs still use the shared budget")

	web = newOpenAIRejectedFieldTestContext(body)
	state = openAIResponsesRejectedFieldRetryStateForRequest(web, body)
	MarkResponseCommitted(web)
	require.Nil(t, retryRejectedOpenAIToolImages(context.Background(), web, account, state, 400, body, targeted))
	web = newOpenAIRejectedFieldTestContext(body)
	web.Writer.WriteHeaderNow()
	require.Nil(t, retryRejectedOpenAIToolImages(context.Background(), web, account, state, 400, body, targeted))
}

func TestOpenAIToolImageRecoveryStopsOnSecondRejection(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		good := toolImageFixture(t)
		body := []byte(`{"model":"gpt-6.3-astra","stream":false,"input":[
			{"type":"function_call","name":"view_image","call_id":"call_1","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_image","image_url":"` + good + `"},{"type":"input_image","image_url":"` + good + `"}]}]}`)
		upstream := &httpUpstreamRecorder{responses: []*http.Response{
			newOpenAIRejectedFieldTestResponse(400, `{"error":{"code":"invalid_image","param":"input[1].output[0]"}}`),
			newOpenAIRejectedFieldTestResponse(400, `{"error":{"code":"invalid_image","param":"input[1].output[1]","message":"private body"}}`),
		}}
		account := newOpenAIRejectedFieldTestAccount()
		account.Extra["openai_passthrough"] = passthrough
		writer := httptest.NewRecorder()
		web, _ := gin.CreateTestContext(writer)
		web.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
		web.Request.Header.Set("Content-Type", "application/json")
		SetOpenAIClientTransport(web, OpenAIClientTransportHTTP)
		_, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), web, account, body)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private body")
		require.Len(t, upstream.bodies, 2)
		require.Equal(t, 400, web.Writer.Status())
		require.Contains(t, writer.Body.String(), "input[1].output[1]")
		require.NotContains(t, writer.Body.String(), "private body")
		require.NotContains(t, writer.Body.String(), "data:image")
	}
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
