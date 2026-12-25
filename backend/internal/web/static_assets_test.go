//go:build unit

package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testScriptPath = "assets/index-AbCd1234.js"
	testFontPath   = "assets/font-AbCd1234.woff2"
)

var (
	testScript = strings.Repeat("export const answer = 42;\n", 400)
	testFont   = strings.Repeat("already compressed ", 100)
)

func init() {
	gin.SetMode(gin.TestMode)
}

func newTestStaticRouter() *gin.Engine {
	assets := newStaticAssets(fstest.MapFS{
		testScriptPath:            {Data: []byte(testScript)},
		testFontPath:              {Data: []byte(testFont)},
		"assets/tiny-AbCd1234.js": {Data: []byte("1")},
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		assets.serve(c, strings.TrimPrefix(c.Request.URL.Path, "/"))
	})
	return router
}

func getStatic(router http.Handler, method, path, acceptEncoding string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/"+path, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func decodeStatic(t *testing.T, encoding string, body []byte) string {
	t.Helper()
	var reader io.Reader = bytes.NewReader(body)
	switch encoding {
	case "br":
		reader = brotli.NewReader(reader)
	case "gzip":
		gz, err := gzip.NewReader(reader)
		require.NoError(t, err)
		reader = gz
	}
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	return string(decoded)
}

func TestStaticAssetsNegotiateCompression(t *testing.T) {
	t.Parallel()
	router := newTestStaticRouter()

	cases := []struct {
		name           string
		path           string
		acceptEncoding string
		wantEncoding   string
		wantVary       string
	}{
		{"browser_over_https", testScriptPath, "gzip, deflate, br, zstd", "br", "Accept-Encoding"},
		{"browser_over_http", testScriptPath, "gzip, deflate", "gzip", "Accept-Encoding"},
		{"weights", testScriptPath, "br;q=0.5, gzip;q=1.0", "br", "Accept-Encoding"},
		{"refused_brotli", testScriptPath, "br;q=0, GZIP", "gzip", "Accept-Encoding"},
		{"refused_all", testScriptPath, "br; q=0.0, gzip; q=0", "", "Accept-Encoding"},
		{"no_header", testScriptPath, "", "", "Accept-Encoding"},
		{"unknown_encoding", testScriptPath, "brotli, x-gzip-like", "", "Accept-Encoding"},
		{"font_is_already_compressed", testFontPath, "gzip, br", "", ""},
		{"no_gain", "assets/tiny-AbCd1234.js", "gzip, br", "", "Accept-Encoding"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := getStatic(router, http.MethodGet, tc.path, tc.acceptEncoding)
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tc.wantEncoding, w.Header().Get("Content-Encoding"))
			assert.Equal(t, tc.wantVary, w.Header().Get("Vary"))
			assert.Equal(t, staticAssetsCacheControl, w.Header().Get("Cache-Control"))
			assert.Equal(t, strconv.Itoa(w.Body.Len()), w.Header().Get("Content-Length"))

			plain := getStatic(router, http.MethodGet, tc.path, "")
			assert.Equal(t, plain.Header().Get("Content-Type"), w.Header().Get("Content-Type"))
			assert.Equal(t, plain.Body.String(), decodeStatic(t, tc.wantEncoding, w.Body.Bytes()))
			if tc.wantEncoding != "" {
				assert.Less(t, w.Body.Len(), plain.Body.Len()/2)
			}
		})
	}
}

func TestStaticAssetsHeadAndRangeUseTheEncodedBytes(t *testing.T) {
	t.Parallel()
	router := newTestStaticRouter()
	full := getStatic(router, http.MethodGet, testScriptPath, "gzip")

	head := getStatic(router, http.MethodHead, testScriptPath, "gzip")
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Empty(t, head.Body.Bytes())
	assert.Equal(t, full.Header().Get("Content-Length"), head.Header().Get("Content-Length"))

	part := getStatic(router, http.MethodGet, testScriptPath, "gzip", "Range", "bytes=2-9")
	assert.Equal(t, http.StatusPartialContent, part.Code)
	assert.Equal(t, "gzip", part.Header().Get("Content-Encoding"))
	assert.Equal(t, full.Body.Bytes()[2:10], part.Body.Bytes())
}

func TestStaticAssetsCompressOnceForConcurrentRequests(t *testing.T) {
	t.Parallel()
	router := newTestStaticRouter()

	bodies := make([]*bytes.Buffer, 16)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Go(func() {
			bodies[i] = getStatic(router, http.MethodGet, testScriptPath, "br").Body
		})
	}
	wg.Wait()
	for _, body := range bodies {
		assert.Equal(t, testScript, decodeStatic(t, "br", body.Bytes()))
	}
}
