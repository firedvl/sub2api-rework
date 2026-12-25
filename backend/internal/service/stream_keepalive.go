package service

import (
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

const (
	// Clients of the OpenAI formats must not see an event they do not know.
	sseKeepaliveComment = ":\n\n"
	sseKeepaliveClaude  = "event: ping\ndata: {\"type\": \"ping\"}\n\n"
)

// keepStreamAlive sends frame to the client when its event stream was silent for
// gateway.stream_keepalive_interval. Proxies and clients otherwise close the
// connection while a model thinks for minutes.
//
// It watches what the client receives, not what the upstream sends, because some
// upstream events, such as Claude's pings, never reach a client of another format.
//
// Frames follow the first event and only go between whole events. Errors and
// account switching before the answer starts therefore work as without it.
//
// Call it before the first event, write only to c.Writer, and call stop at the end.
func keepStreamAlive(c *gin.Context, cfg *config.Config, frame string) (stop func()) {
	if cfg == nil || cfg.Gateway.StreamKeepaliveInterval <= 0 {
		return func() {}
	}
	return startStreamKeepalive(c, time.Duration(cfg.Gateway.StreamKeepaliveInterval)*time.Second, frame)
}

// keepStreamAliveFromStart also covers the time before the first event, for providers
// that queue a request and answers that are held back. Its first frame commits the reply
// as an event stream, so a later error must be an event. The early frames do not count
// as output, see OpenAICompactKeepaliveAdjustedWrittenSize.
func keepStreamAliveFromStart(c *gin.Context, cfg *config.Config, frame string) (stop func()) {
	if cfg == nil {
		return func() {}
	}
	stopEarly := startOpenAISSEKeepalive(c, time.Duration(cfg.Gateway.StreamKeepaliveInterval)*time.Second)
	stopLater := keepStreamAlive(c, cfg, frame)
	return func() {
		stopLater()
		stopEarly()
	}
}

func startStreamKeepalive(c *gin.Context, interval time.Duration, frame string) (stop func()) {
	w := &streamKeepaliveWriter{ResponseWriter: c.Writer, interval: interval, frame: frame}
	c.Writer = w
	w.mu.Lock()
	w.timer = time.AfterFunc(interval, w.beat)
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.stopped = true
		w.timer.Stop()
		w.mu.Unlock()
		c.Writer = w.ResponseWriter
	}
}

// streamKeepaliveWriter lets the timer and the request share one connection.
type streamKeepaliveWriter struct {
	gin.ResponseWriter
	interval time.Duration
	frame    string

	mu        sync.Mutex
	timer     *time.Timer
	stopped   bool
	lastWrite time.Time
	tail      [3]byte // the last bytes written, to find the blank line after an event
}

func (w *streamKeepaliveWriter) betweenEvents() bool {
	return w.tail[2] == '\n' && (w.tail[1] == '\n' || w.tail[1] == '\r' && w.tail[0] == '\n')
}

func (w *streamKeepaliveWriter) beat() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	wait := w.interval - time.Since(w.lastWrite)
	if wait <= 0 {
		wait = w.interval
		if w.betweenEvents() {
			if _, err := w.ResponseWriter.WriteString(w.frame); err != nil {
				return // the next event fails too, and the stream loop handles that
			}
			w.ResponseWriter.Flush()
			w.lastWrite = time.Now()
		}
	}
	w.timer.Reset(wait)
}

func (w *streamKeepaliveWriter) wrote(end string) {
	w.lastWrite = time.Now()
	for i := range len(end) {
		w.tail = [3]byte{w.tail[1], w.tail[2], end[i]}
	}
}

func (w *streamKeepaliveWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wrote(string(data[max(0, len(data)-3):]))
	return w.ResponseWriter.Write(data)
}

func (w *streamKeepaliveWriter) WriteString(s string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wrote(s[max(0, len(s)-3):])
	return w.ResponseWriter.WriteString(s)
}

func (w *streamKeepaliveWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseWriter.WriteHeader(code)
}

func (w *streamKeepaliveWriter) WriteHeaderNow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *streamKeepaliveWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseWriter.Flush()
}

func (w *streamKeepaliveWriter) Status() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseWriter.Status()
}

func (w *streamKeepaliveWriter) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseWriter.Size()
}

func (w *streamKeepaliveWriter) Written() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseWriter.Written()
}
