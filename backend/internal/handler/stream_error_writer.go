package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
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
	// failed is atomic because heartbeats write from another goroutine.
	failed atomic.Bool
}

func (w *streamErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *streamErrorWriter) WriteHeader(status int) {
	if status >= http.StatusBadRequest && w.Written() && strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		w.failed.Store(true)
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *streamErrorWriter) Write(body []byte) (int, error) {
	if !w.failed.CompareAndSwap(true, false) {
		return w.ResponseWriter.Write(body)
	}
	if err := w.writeErrorEvent(body); err != nil {
		return 0, err
	}
	return len(body), nil
}

func (w *streamErrorWriter) WriteString(body string) (int, error) {
	return w.Write([]byte(body))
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
	_, err := w.ResponseWriter.Write(event.Bytes())
	w.Flush()
	return err
}
