package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// sendLateErrorsAsEvents turns an error reply into a stream event once an event
// stream has begun. A request that waits for a free slot gets pings, which settle
// the status at 200. A JSON error written after them would sit between the events,
// where clients ignore it. The caller must run the returned function at the end.
func sendLateErrorsAsEvents(c *gin.Context) (restore func()) {
	original := c.Writer
	w := &streamErrorWriter{ResponseWriter: original, c: c}
	c.Writer = w
	return func() {
		if c.Writer == w {
			c.Writer = original
		}
	}
}

type streamErrorWriter struct {
	gin.ResponseWriter
	c *gin.Context
	// The flags are atomic because heartbeats write from another goroutine.
	failed atomic.Bool
	// inStream tells that the client reads events. The header does not: error paths
	// change it after the stream began.
	inStream atomic.Bool
}

func (w *streamErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *streamErrorWriter) WriteHeader(status int) {
	if status >= http.StatusBadRequest && w.inStream.Load() {
		w.failed.Store(true)
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *streamErrorWriter) Flush() {
	w.begin()
	w.ResponseWriter.Flush()
}

func (w *streamErrorWriter) begin() {
	if !w.Written() && strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		w.inStream.Store(true)
	}
}

func (w *streamErrorWriter) Write(body []byte) (int, error) {
	w.begin()
	if w.failed.CompareAndSwap(true, false) {
		if err := w.writeErrorEvent(body); err != nil {
			return 0, err
		}
		return len(body), nil
	}
	if told, ok := w.tellPromptTooLong(body); ok {
		if _, err := w.ResponseWriter.Write(told); err != nil {
			return 0, err
		}
		return len(body), nil
	}
	return w.ResponseWriter.Write(body)
}

func (w *streamErrorWriter) WriteString(body string) (int, error) {
	return w.Write([]byte(body))
}

// tellPromptTooLong rewrites the error for a Claude client whose chat no longer fits,
// whichever provider refused it.
func (w *streamErrorWriter) tellPromptTooLong(body []byte) ([]byte, bool) {
	const name = "event: error\ndata: "
	reply, isEvent := bytes.CutPrefix(body, []byte(name))
	if !isEvent && (!bytes.HasPrefix(body, []byte("{")) || w.Status() < http.StatusBadRequest || w.Written()) {
		return nil, false
	}
	if GetInboundEndpoint(w.c) != EndpointMessages {
		return nil, false
	}
	if isEvent {
		data, rest, _ := bytes.Cut(reply, []byte("\n"))
		data, status := service.ClaudeSizeError(data)
		return slices.Concat([]byte(name), data, []byte("\n"), rest), status != 0
	}
	reply, status := service.ClaudeSizeError(reply)
	if status != 0 {
		w.ResponseWriter.WriteHeader(status)
	}
	return reply, status != 0
}

func (w *streamErrorWriter) writeErrorEvent(body []byte) error {
	service.MarkResponseCommitted(w.c)
	reported := gjson.GetBytes(body, "error")
	message := strings.TrimSpace(reported.Get("message").String())
	if !gjson.ValidBytes(body) || message == "" {
		message = "Upstream request failed"
		body, _ = json.Marshal(gin.H{"type": "error", "error": gin.H{"type": "upstream_error", "message": message}})
		reported = gjson.GetBytes(body, "error")
	}
	if inboundIsResponses(w.c) {
		writeResponsesFailedSSE(w.c, reported.Get("type").String(), reported.Get("code").String(), message)
		return nil
	}
	var event bytes.Buffer
	event.WriteString("event: error\ndata: ")
	if err := json.Compact(&event, body); err != nil {
		return err
	}
	event.WriteString("\n\n")
	_, err := w.Write(event.Bytes())
	w.Flush()
	return err
}
