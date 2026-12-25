//go:build embed || unit

package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
)

type staticEncoding struct {
	name      string
	newWriter func(io.Writer) io.WriteCloser
}

// staticEncodings is in order of preference. Browsers offer Brotli only over
// HTTPS and on localhost, so gzip covers plain HTTP.
var staticEncodings = []staticEncoding{
	{"br", func(w io.Writer) io.WriteCloser { return brotli.NewWriterLevel(w, brotli.DefaultCompression) }},
	{"gzip", func(w io.Writer) io.WriteCloser { return gzip.NewWriter(w) }},
}

// staticAssets serves the embedded build output. Embedded files never change
// while the process runs, so each text file is compressed once per encoding, on
// the first request that accepts it, and kept in memory.
type staticAssets struct {
	fsys       fs.FS
	fileServer http.Handler
	compressed sync.Map // encoding name + path -> func() []byte
}

func newStaticAssets(fsys fs.FS) *staticAssets {
	return &staticAssets{fsys: fsys, fileServer: http.FileServer(http.FS(fsys))}
}

// serve sends one existing file. Hashed files get long-lived cache headers.
func (a *staticAssets) serve(c *gin.Context, cleanPath string) {
	defer c.Abort()
	header := c.Writer.Header()
	applyStaticAssetCacheHeaders(header, cleanPath)

	switch path.Ext(cleanPath) {
	case ".js", ".css", ".svg":
		header.Add("Vary", "Accept-Encoding")
		accepted := c.GetHeader("Accept-Encoding")
		for _, encoding := range staticEncodings {
			if !acceptsEncoding(accepted, encoding.name) {
				continue
			}
			if body := a.compress(cleanPath, encoding); body != nil {
				header.Set("Content-Encoding", encoding.name)
				// ServeContent leaves the length out of encoded responses.
				header.Set("Content-Length", strconv.Itoa(len(body)))
				http.ServeContent(c.Writer, c.Request, cleanPath, time.Time{}, bytes.NewReader(body))
				return
			}
		}
	}
	a.fileServer.ServeHTTP(c.Writer, c.Request)
}

// compress returns nil when the file cannot be read or does not get smaller.
func (a *staticAssets) compress(cleanPath string, encoding staticEncoding) []byte {
	once, _ := a.compressed.LoadOrStore(encoding.name+" "+cleanPath, sync.OnceValue(func() []byte {
		content, err := fs.ReadFile(a.fsys, cleanPath)
		if err != nil {
			return nil
		}
		var buf bytes.Buffer
		w := encoding.newWriter(&buf)
		if _, err := w.Write(content); err != nil {
			return nil
		}
		if err := w.Close(); err != nil || buf.Len() >= len(content) {
			return nil
		}
		return bytes.Clone(buf.Bytes())
	}))
	return once.(func() []byte)() //nolint:forcetypeassert // only this function stores values
}

// acceptsEncoding reports whether an Accept-Encoding header names the encoding
// without refusing it through a zero weight.
func acceptsEncoding(header, name string) bool {
	for item := range strings.SplitSeq(header, ",") {
		token, params, _ := strings.Cut(item, ";")
		if !strings.EqualFold(strings.TrimSpace(token), name) {
			continue
		}
		weight, weighted := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		if !weighted {
			return true
		}
		q, err := strconv.ParseFloat(weight, 64)
		return err == nil && q > 0
	}
	return false
}
