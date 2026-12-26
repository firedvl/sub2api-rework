package httputil

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// A body that is cut off looks like broken JSON. The client has to learn that it is too
// large.
func TestCompressedBodyIsNeverCutOff(t *testing.T) {
	encoders := map[string]func(io.Writer) io.WriteCloser{
		"zstd":    func(w io.Writer) io.WriteCloser { e, _ := zstd.NewWriter(w); return e },
		"gzip":    func(w io.Writer) io.WriteCloser { return gzip.NewWriter(w) },
		"deflate": func(w io.Writer) io.WriteCloser { return zlib.NewWriter(w) },
	}
	compress := func(encoding string, size int) *http.Request {
		var body bytes.Buffer
		encoder := encoders[encoding](&body)
		_, _ = encoder.Write(bytes.Repeat([]byte(" "), size))
		_ = encoder.Close()
		req := httptest.NewRequest(http.MethodPost, "/", &body)
		req.Header.Set("Content-Encoding", encoding)
		return req
	}
	for encoding := range encoders {
		t.Run(encoding, func(t *testing.T) {
			_, err := ReadRequestBodyWithPrealloc(compress(encoding, maxDecompressedBodySize+1))
			var tooLarge *http.MaxBytesError
			require.ErrorAs(t, err, &tooLarge)
			require.Equal(t, int64(maxDecompressedBodySize), tooLarge.Limit)
		})
	}
	t.Run("the limit itself is allowed", func(t *testing.T) {
		body, err := ReadRequestBodyWithPrealloc(compress("zstd", maxDecompressedBodySize))
		require.NoError(t, err)
		require.Len(t, body, maxDecompressedBodySize)
	})
}
