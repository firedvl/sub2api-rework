//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	preContentCreatedFrame   = `data: {"type":"response.created","response":{"id":"resp_pre","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n"
	preContentFailoverFailed = `data: {"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"An error occurred while processing your request."}}}` + "\n\n"
	preContentRefused        = `data: {"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"invalid_value","message":"Invalid value for 'effort'."}}}` + "\n\n"
)

func forwardPreContent(t *testing.T, cfg *config.Config, header http.Header, upstreamBody io.ReadCloser) (*httptest.ResponseRecorder, *gin.Context, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	body := []byte(`{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if header == nil {
		header = http.Header{}
	}
	header.Set("Content-Type", "text/event-stream")
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: header, Body: upstreamBody}}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
	_, err := svc.ForwardAsAnthropic(context.Background(), c, rawChatCompletionsTestAccount(), body, "", "")
	return rec, c, err
}

func TestForwardAsAnthropic_PreContentFailureFailsOver(t *testing.T) {
	const inProgress = `data: {"type":"response.in_progress","response":{"id":"resp_pre","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[]}}` + "\n\n"
	for name, stream := range map[string]io.Reader{
		"failed":           strings.NewReader(preContentCreatedFrame + inProgress + preContentFailoverFailed),
		"no terminal":      strings.NewReader(preContentCreatedFrame),
		"connection reset": &errTailReader{data: []byte(preContentCreatedFrame + inProgress), err: io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			rec, c, err := forwardPreContent(t, rawChatCompletionsTestConfig(), nil, io.NopCloser(stream))

			var failoverErr *UpstreamFailoverError
			require.ErrorAs(t, err, &failoverErr)
			require.Empty(t, rec.Body.String())
			require.False(t, c.Writer.Written())
		})
	}
}

func TestForwardAsAnthropic_PreContentPingKeepsFailover(t *testing.T) {
	cfg := rawChatCompletionsTestConfig()
	cfg.Gateway.StreamKeepaliveInterval = 1
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, preContentCreatedFrame)
		time.Sleep(1300 * time.Millisecond)
		_, _ = io.WriteString(pw, preContentFailoverFailed)
		_ = pw.Close()
	}()
	rec, c, err := forwardPreContent(t, cfg, http.Header{"X-Request-Id": []string{"attempt-1"}}, pr)

	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	body := rec.Body.String()
	require.GreaterOrEqual(t, strings.Count(body, "event: ping"), 1)
	require.NotContains(t, body, "message_start")
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Empty(t, rec.Header().Get("X-Request-Id"), "account headers must stay private while the prelude is held")
	require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c))
}

// A refused request keeps its place as an HTTP error, although the stream had opened.
func TestForwardAsAnthropic_PreContentRefusalIsAnHTTPError(t *testing.T) {
	rec, _, err := forwardPreContent(t, rawChatCompletionsTestConfig(), nil, io.NopCloser(strings.NewReader(preContentCreatedFrame+preContentRefused)))

	require.Error(t, err)
	require.GreaterOrEqual(t, rec.Code, http.StatusBadRequest)
	require.True(t, gjson.Valid(rec.Body.String()), rec.Body.String())
	require.Equal(t, "Invalid value for 'effort'.", gjson.Get(rec.Body.String(), "error.message").String())
}

func TestForwardAsAnthropic_ContentReleasedNeverFailsOver(t *testing.T) {
	stream := preContentCreatedFrame +
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"partial"}` + "\n\n" +
		preContentFailoverFailed
	rec, _, err := forwardPreContent(t, rawChatCompletionsTestConfig(), nil, io.NopCloser(strings.NewReader(stream)))

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.NotErrorAs(t, err, &failoverErr)
	body := rec.Body.String()
	start := strings.Index(body, "event: message_start")
	text := strings.Index(body, `"text":"partial"`)
	errEvt := strings.Index(body, "event: error")
	require.True(t, start >= 0 && text > start && errEvt > text, "body order: %q", body)
}

func TestForwardAsAnthropic_TerminalBeforeContentReleasesPrelude(t *testing.T) {
	stream := preContentCreatedFrame +
		`data: {"type":"response.completed","response":{"id":"resp_pre","object":"response","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":0,"total_tokens":3}}}` + "\n\n"
	rec, _, err := forwardPreContent(t, rawChatCompletionsTestConfig(), nil, io.NopCloser(strings.NewReader(stream)))

	require.NoError(t, err)
	body := rec.Body.String()
	start := strings.Index(body, "event: message_start")
	delta := strings.Index(body, "event: message_delta")
	stop := strings.Index(body, "event: message_stop")
	require.True(t, start >= 0 && delta > start && stop > delta, "body order: %q", body)
}
