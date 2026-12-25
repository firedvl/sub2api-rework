//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func bedrockChunk(event string) []byte {
	payload := `{"bytes":"` + base64.StdEncoding.EncodeToString([]byte(event)) + `"}`
	return eventStreamFrame([]byte(payload), ":event-type", "chunk", ":content-type", "application/json", ":message-type", "event")
}

func bedrockException(kind, message string) []byte {
	return eventStreamFrame([]byte(`{"message":"`+message+`"}`), ":exception-type", kind, ":content-type", "application/json", ":message-type", "exception")
}

func bedrockStreamOf(frames ...[]byte) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type":     []string{"application/vnd.amazon.eventstream"},
			"X-Amzn-Requestid": []string{"aws-request-1"},
		},
		Body: io.NopCloser(bytes.NewReader(bytes.Join(frames, nil))),
	}
}

var (
	bedrockAnswerStart = [][]byte{
		bedrockChunk(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-8","content":[],"stop_reason":null,"usage":{"input_tokens":21,"cache_read_input_tokens":5,"output_tokens":1}}}`),
		bedrockChunk(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		bedrockChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello from Bedrock"}}`),
	}
	bedrockAnswerEnd = [][]byte{
		bedrockChunk(`{"type":"content_block_stop","index":0}`),
		bedrockChunk(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}`),
		bedrockChunk(`{"type":"message_stop","amazon-bedrock-invocationMetrics":{"inputTokenCount":21,"outputTokenCount":9,"invocationLatency":10,"firstByteLatency":5}}`),
	}
)

// openAIClientFormats sends the same request in both OpenAI formats: high effort, a
// function, and the web search tool that Codex always offers.
var openAIClientFormats = map[string]func(s *GatewayService, c *gin.Context, account *Account, model string, stream string) (*ForwardResult, error){
	"responses": func(s *GatewayService, c *gin.Context, account *Account, model, stream string) (*ForwardResult, error) {
		return s.ForwardAsResponses(context.Background(), c, account, []byte(`{"model":"`+model+`","stream":`+stream+`,"input":"hi","reasoning":{"effort":"high"},
			"tool_choice":"auto","tools":[{"type":"web_search"},{"type":"function","name":"shell","parameters":{"type":"object","properties":{}}}]}`), nil)
	},
	"chat": func(s *GatewayService, c *gin.Context, account *Account, model, stream string) (*ForwardResult, error) {
		return s.ForwardAsChatCompletions(context.Background(), c, account, []byte(`{"model":"`+model+`","stream":`+stream+`,"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high",
			"tool_choice":"auto","tools":[{"type":"web_search"},{"type":"function","function":{"name":"shell","parameters":{"type":"object","properties":{}}}}]}`), nil)
	},
}

func bedrockTestAccount(auth string, mapping map[string]any) *Account {
	account := bedrockAccountIn("eu-west-1", false, mapping)
	account.ID, account.Name, account.Concurrency = 31, "bedrock", 1
	if auth == "key" {
		account.Credentials["auth_mode"] = "apikey"
		account.Credentials["api_key"] = "bedrock-secret"
	} else {
		account.Credentials["aws_access_key_id"] = "AKIDEXAMPLE"
		account.Credentials["aws_secret_access_key"] = "bedrock-secret"
	}
	return account
}

func newBedrockTestContext() (*httptest.ResponseRecorder, *gin.Context) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	return rec, c
}

func TestBedrockAnswersOpenAIClients(t *testing.T) {
	const profile = "arn:aws:bedrock:eu-west-1:123456789012:application-inference-profile/a1b2c3d4e5f6"
	for format, send := range openAIClientFormats {
		for _, tt := range []struct {
			name, auth, stream, sentTo string
			mapping                    map[string]any
		}{
			{"key, streamed", "key", "true", "eu.anthropic.claude-opus-4-8", nil},
			{"key, whole answer", "key", "false", "eu.anthropic.claude-opus-4-8", nil},
			{"access key, streamed", "sigv4", "true", "eu.anthropic.claude-opus-4-8", nil},
			{"access key, whole answer", "sigv4", "false", "eu.anthropic.claude-opus-4-8", nil},
			{"profile ARN", "key", "true", profile, map[string]any{"claude-opus-4-8": profile}},
		} {
			t.Run(format+"/"+tt.name, func(t *testing.T) {
				upstream := &anthropicHTTPUpstreamRecorder{resp: bedrockStreamOf(append(append([][]byte{}, bedrockAnswerStart...), bedrockAnswerEnd...)...)}
				s := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				rec, c := newBedrockTestContext()

				result, err := send(s, c, bedrockTestAccount(tt.auth, tt.mapping), "claude-opus-4-8", tt.stream)

				require.NoError(t, err)
				require.Equal(t, "bedrock-runtime.eu-west-1.amazonaws.com", upstream.lastReq.URL.Host)
				require.Equal(t, "/model/"+tt.sentTo+"/invoke-with-response-stream", upstream.lastReq.URL.Path)
				if tt.auth == "key" {
					require.Equal(t, "Bearer bedrock-secret", upstream.lastReq.Header.Get("Authorization"))
				} else {
					require.Contains(t, upstream.lastReq.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/")
				}
				sent := gjson.ParseBytes(upstream.lastBody)
				require.Equal(t, "bedrock-2023-05-31", sent.Get("anthropic_version").String())
				require.Equal(t, "high", sent.Get("output_config.effort").String())
				require.Equal(t, "adaptive", sent.Get("thinking.type").String())
				require.Equal(t, `["shell"]`, sent.Get("tools.#.name").Raw)
				require.Equal(t, "auto", sent.Get("tool_choice.type").String())
				for _, refused := range []string{"model", "stream", "metadata"} {
					require.False(t, sent.Get(refused).Exists(), refused)
				}

				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Body.String(), "Hello from Bedrock")
				require.NotContains(t, rec.Body.String(), "invocationMetrics")
				require.Equal(t, "aws-request-1", result.RequestID)
				require.Equal(t, "claude-opus-4-8", result.Model)
				require.Equal(t, tt.sentTo, result.UpstreamModel)
				require.Equal(t, "high", *result.ReasoningEffort)
				require.Equal(t, 21, result.Usage.InputTokens)
				require.Equal(t, 5, result.Usage.CacheReadInputTokens)
				require.Equal(t, 9, result.Usage.OutputTokens)
				require.Nil(t, result.UsageObservationComplete)
			})
		}
	}
}

func TestBedrockStreamFailuresReachOpenAIClients(t *testing.T) {
	for format, send := range openAIClientFormats {
		for _, tt := range []struct {
			name    string
			frames  [][]byte
			message string
		}{
			{"exception", [][]byte{bedrockException("throttlingException", "Too many tokens per day")}, "Too many tokens per day"},
			{"error frame", [][]byte{eventStreamFrame(nil, ":message-type", "error", ":error-code", "InternalError", ":error-message", "Something broke")}, "Something broke"},
			{"cut off", nil, "Upstream response stream ended before completion"},
			{"cut off inside a frame", [][]byte{bedrockAnswerEnd[0][:20]}, "Upstream response stream ended before completion"},
		} {
			for _, stream := range []string{"true", "false"} {
				t.Run(format+"/"+tt.name+"/stream="+stream, func(t *testing.T) {
					upstream := &anthropicHTTPUpstreamRecorder{resp: bedrockStreamOf(append(append([][]byte{}, bedrockAnswerStart...), tt.frames...)...)}
					s := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
					rec, c := newBedrockTestContext()

					result, err := send(s, c, bedrockTestAccount("key", nil), "claude-opus-4-8", stream)

					require.NoError(t, err)
					require.Contains(t, rec.Body.String(), tt.message)
					require.Equal(t, 21, result.Usage.InputTokens)
					require.NotNil(t, result.UsageObservationComplete)
					if stream == "false" {
						require.Equal(t, http.StatusBadGateway, rec.Code)
					}
				})
			}
		}
	}
}

func TestBedrockRefusalsForOpenAIClients(t *testing.T) {
	for format, send := range openAIClientFormats {
		for status, failsOver := range map[int]bool{
			http.StatusBadRequest:         false,
			http.StatusForbidden:          true,
			http.StatusTooManyRequests:    true,
			http.StatusServiceUnavailable: true,
		} {
			t.Run(format+"/"+http.StatusText(status), func(t *testing.T) {
				upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
					StatusCode: status,
					Header:     http.Header{"Content-Type": []string{"application/json"}, "X-Amzn-Requestid": []string{"aws-request-1"}},
					Body:       io.NopCloser(strings.NewReader(`{"message":"said by Bedrock"}`)),
				}}
				s := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				rec, c := newBedrockTestContext()

				_, err := send(s, c, bedrockTestAccount("key", nil), "claude-opus-4-8", "true")

				var failover *UpstreamFailoverError
				if !failsOver {
					require.False(t, errors.As(err, &failover))
					require.Equal(t, status, rec.Code)
					require.Contains(t, rec.Body.String(), "said by Bedrock")
					return
				}
				require.True(t, errors.As(err, &failover), "%v", err)
				require.Equal(t, status, failover.StatusCode)
				require.Zero(t, rec.Body.Len())
				events := upstreamErrorEventsFromContext(t, c)
				require.Len(t, events, 1)
				require.Equal(t, "aws-request-1", events[0].UpstreamRequestID)
				require.Equal(t, "said by Bedrock", events[0].Message)
			})
		}
	}
}

// Only the web search tool is offered: without it no choice of tools is left.
func TestDropBedrockWebSearch(t *testing.T) {
	require.JSONEq(t, `{"max_tokens":1}`,
		string(dropBedrockWebSearch([]byte(`{"max_tokens":1,"tools":[{"type":"web_search_20250305","name":"web_search"}],"tool_choice":{"type":"auto"}}`))))
	function := `{"tools":[{"name":"web_search","input_schema":{"type":"object"}}],"tool_choice":{"type":"tool","name":"web_search"}}`
	require.JSONEq(t, function, string(dropBedrockWebSearch([]byte(function))))
}

// A cooldown is saved for the model that was called. Every name that leads to it
// has to wait, other models of the account do not.
func TestBedrockModelCooldownCoversEveryName(t *testing.T) {
	account := bedrockTestAccount("key", map[string]any{"my-model": "claude-opus-4-8", "claude-opus-4-8": "us.anthropic.claude-opus-4-8", "claude-sonnet-4-6": "claude-sonnet-4-6"})
	called := resolveAnthropicResponsesModel(account, "my-model")
	require.Equal(t, "eu.anthropic.claude-opus-4-8", called)
	setAccountModelRateLimitSnapshot(account, called, time.Now().Add(time.Minute), "", time.Now())

	require.True(t, account.isModelRateLimitedWithContext(context.Background(), "my-model"))
	require.True(t, account.isModelRateLimitedWithContext(context.Background(), "claude-opus-4-8"))
	require.False(t, account.isModelRateLimitedWithContext(context.Background(), "claude-sonnet-4-6"))
}
