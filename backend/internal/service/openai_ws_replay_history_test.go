package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A follow-up request names the last answer by its ID. Where the gateway has to
// send the whole chat instead, the model must find its own answers in it.
func TestOpenAIWSRebuiltChatKeepsTheAnswers(t *testing.T) {
	const (
		reasoning = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"secret"}`
		answer    = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"Paris","annotations":[]}]}`
		call      = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather","arguments":"{}"}`
	)
	done := func(item string) string {
		return `{"type":"response.output_item.done","item":` + item + `}`
	}
	firstAnswer := []string{
		done(reasoning), done(answer), done(call),
		`{"type":"response.completed","response":{"id":"resp_1","model":"gpt-5.1","output":[` + reasoning + `,` + answer + `,` + call + `],"usage":{"input_tokens":1,"output_tokens":1}}}`,
	}
	const notFound = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response with id 'resp_1' not found.","param":"previous_response_id"}}`

	for _, tt := range []struct {
		name   string
		mode   string
		second string
		script [][]string
	}{
		{
			name:   "HTTP bridge",
			mode:   OpenAIWSIngressModeHTTPBridge,
			script: [][]string{firstAnswer, {wsCompleted("resp_2")}},
		},
		{
			name:   "instructions changed",
			mode:   OpenAIWSIngressModeCtxPool,
			second: `"instructions":"Be brief.",`,
			script: [][]string{firstAnswer, {wsCompleted("resp_2")}},
		},
		{
			name:   "provider lost the last answer",
			mode:   OpenAIWSIngressModeCtxPool,
			script: [][]string{firstAnswer, {notFound}, {wsCompleted("resp_2")}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := newScriptedWSUpstream(t, tt.script...)
			session := openErrorTurnSession(t, tt.mode, upstream,
				`{"type":"response.create","model":"gpt-5.1","store":false,"input":[{"role":"user","content":"Capital of France?"}]}`)
			for range firstAnswer[:3] {
				session.receive("response.output_item.done")
			}
			session.receive("response.completed")

			session.send(`{"type":"response.create","model":"gpt-5.1","store":false,` + tt.second + `"previous_response_id":"resp_1","input":[{"role":"user","content":"And of Italy?"}]}`)
			require.Equal(t, "resp_2", session.receive("response.completed").Get("response.id").String())

			requests := upstream.received()
			last := requests[len(requests)-1].payload
			require.False(t, gjson.Get(last, "previous_response_id").Exists())
			require.JSONEq(t, `[
				{"role":"user","content":"Capital of France?"},
				{"type":"reasoning","summary":[],"encrypted_content":"secret"},
				{"type":"message","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"Paris","annotations":[]}]},
				{"role":"user","content":"And of Italy?"}
			]`, gjson.Get(last, "input").Raw)
		})
	}
}

func replayItems(items ...string) []json.RawMessage {
	raw := []json.RawMessage{}
	for _, item := range items {
		raw = append(raw, json.RawMessage(item))
	}
	return raw
}

func TestOpenAIWSReplayCollectorKeepsPortableItems(t *testing.T) {
	const (
		message  = `{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Paris"}]}`
		call     = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather","arguments":"{}"}`
		image    = `{"type":"image_generation_call","id":"ig_1","status":"completed","result":"aGk="}`
		noIDs    = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Paris"}]}`
		callNoID = `{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{}"}`
	)
	for _, tt := range []struct {
		name   string
		output []string
		want   []json.RawMessage
	}{
		{
			name:   "encrypted reasoning travels along",
			output: []string{`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"secret"}`, image, message, call},
			want:   replayItems(`{"type":"reasoning","summary":[],"encrypted_content":"secret"}`, image, noIDs, callNoID),
		},
		{
			name:   "reasoning that only the provider has is left out with the items tied to it",
			output: []string{`{"type":"reasoning","id":"rs_1","summary":[]}`, image, message, call},
			want:   replayItems(noIDs, callNoID),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			collector := &openAIWSReplayCollector{}
			for _, item := range tt.output {
				collector.AddEvent("response.output_item.done", []byte(`{"item":`+item+`}`))
			}
			collector.AddEvent("response.completed", []byte(`{"response":{"output":[`+strings.Join(tt.output, ",")+`]}}`))
			require.Equal(t, tt.want, collector.Items())
		})
	}
}

func TestBuildOpenAIWSReplayInputSequenceWithAnswers(t *testing.T) {
	const (
		question   = `{"role":"user","content":"continue"}`
		answer     = `{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Paris","annotations":[]}]}`
		sameAnswer = `{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Paris"}]}`
		next       = `{"role":"user","content":"next"}`
	)
	for _, tt := range []struct {
		name    string
		history []json.RawMessage
		current []json.RawMessage
		want    []json.RawMessage
	}{
		{"new message", replayItems(question, answer), replayItems(next), replayItems(question, answer, next)},
		{"the same message again", replayItems(question, answer), replayItems(question), replayItems(question, answer, question)},
		{"client repeats the whole chat", replayItems(question, answer), replayItems(question, sameAnswer, next), replayItems(question, sameAnswer, next)},
		{"chat that began with an answer", replayItems(answer), replayItems(next), replayItems(answer, next)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, exists := buildOpenAIWSReplayInputSequenceFromItems(tt.history, true, tt.current, true, true)
			require.True(t, exists)
			require.Equal(t, tt.want, got)
		})
	}
}

// A chat goes on from its last good answer. The message that failed is not part
// of it, or a message that was too long would make every later request fail.
func TestOpenAIWSChatContinuesAfterFailedAnswer(t *testing.T) {
	const failed = `{"type":"response.failed","response":{"id":"resp_2","error":{"code":"context_length_exceeded","message":"too long"}}}`
	request := func(previous, text string) string {
		if previous != "" {
			previous = `"previous_response_id":"` + previous + `",`
		}
		return `{"type":"response.create","model":"gpt-5.1","store":false,` + previous + `"input":[{"type":"input_text","text":"` + text + `"}]}`
	}
	for _, tt := range []struct {
		name         string
		mode         string
		failure      []string
		failedOn     string
		wantPrevious string
		want         []string
	}{
		{"error event", OpenAIWSIngressModeCtxPool, []string{wsErrorEvent}, "resp_1", "", []string{"question", "fixed message"}},
		{"response.failed", OpenAIWSIngressModeCtxPool, []string{failed}, "resp_1", "", []string{"question", "fixed message"}},
		{"response.failed over HTTP", OpenAIWSIngressModeHTTPBridge, []string{failed}, "resp_1", "", []string{"question", "fixed message"}},
		{"failure outside the chat", OpenAIWSIngressModeCtxPool, []string{failed}, "", "resp_1", []string{"fixed message"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := newScriptedWSUpstream(t, []string{wsCompleted("resp_1")}, tt.failure, []string{wsCompleted("resp_3")})
			session := openErrorTurnSession(t, tt.mode, upstream, request("", "question"))
			session.receive("response.completed")
			session.turnFinished(1)

			session.send(request(tt.failedOn, "rejected message"))
			session.receive(gjson.Get(tt.failure[0], "type").String())
			session.turnFinished(2)

			session.send(request("resp_1", "fixed message"))
			require.Equal(t, "resp_3", session.receive("response.completed").Get("response.id").String())
			session.turnFinished(3)

			requests := upstream.received()
			require.Len(t, requests, 3)
			last := gjson.Parse(requests[2].payload)
			require.Equal(t, tt.wantPrevious, last.Get("previous_response_id").String())
			texts := []string{}
			for _, item := range last.Get("input").Array() {
				texts = append(texts, item.Get("text").String())
			}
			require.Equal(t, tt.want, texts)
		})
	}
}
