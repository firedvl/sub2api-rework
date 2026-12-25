package httputil

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadRequestBodyRefusesJSONThatIsTooDeep(t *testing.T) {
	nested := func(levels int) string {
		return `{"messages":` + strings.Repeat("[", levels-1) + strings.Repeat("]", levels-1) + `}`
	}
	for name, test := range map[string]struct {
		body    string
		refused bool
	}{
		"as deep as encoding/json allows": {body: nested(MaxJSONDepth)},
		"one level more":                  {body: nested(MaxJSONDepth + 1), refused: true},
		"objects":                         {body: strings.Repeat(`{"a":`, 20000), refused: true},
		"behind spaces and a byte order mark": {
			body: "\ufeff \n" + strings.Repeat("[", 20000), refused: true,
		},
		"after strings with quotes and brackets": {
			body: `["\"]]]]\\","[\\\"",` + strings.Repeat("[", 20000), refused: true,
		},
		"brackets in a text":           {body: `{"text":"` + strings.Repeat(`[\"{`, 20000) + `"}`},
		"many small objects":           {body: `[` + strings.Repeat(`{"a":[]},`, 20000) + `{}]`},
		"a form with a file":           {body: "--x\r\n\r\n" + strings.Repeat("[", 20000)},
		"text that is cut off in a \"": {body: `{"a":"` + strings.Repeat("[", 20000) + `\`},
	} {
		t.Run(name, func(t *testing.T) {
			var compressed bytes.Buffer
			writer := gzip.NewWriter(&compressed)
			_, err := writer.Write([]byte(test.body))
			require.NoError(t, err)
			require.NoError(t, writer.Close())

			for encoding, sent := range map[string][]byte{"": []byte(test.body), "gzip": compressed.Bytes()} {
				req := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(sent))
				req.Header.Set("Content-Encoding", encoding)
				got, err := ReadRequestBodyWithPrealloc(req)
				if test.refused {
					require.ErrorIs(t, err, ErrJSONTooDeep)
					continue
				}
				require.NoError(t, err)
				require.Equal(t, test.body, string(got))
			}
		})
	}
}

func BenchmarkJSONTooDeep(b *testing.B) {
	code := strings.Repeat(`func main() {\n\tfmt.Println(\"list\", items[0], map[string]int{\"a\": 1})\n}\n`, 60)
	turn := `{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"` + code + `"}]},`
	for name, body := range map[string]string{
		"chat of 2 MB with code": `{"messages":[` + strings.Repeat(turn, 460) + `{}]}`,
		"chat of 2 MB with text": `{"messages":[` + strings.Repeat(strings.NewReplacer("{", "a", "[", "b").Replace(turn), 460) + `{}]}`,
		"picture of 20 MB":       `{"messages":[{"data":"` + strings.Repeat("iVBORw0KGgoAAAANSUhEUgAA", 850000) + `"}]}`,
	} {
		b.Run(name, func(b *testing.B) {
			text := []byte(body)
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				if JSONTooDeep(text) {
					b.Fatal("refused")
				}
			}
		})
	}
}
