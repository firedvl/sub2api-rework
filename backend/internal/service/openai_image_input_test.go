package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIImageInputChecks(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		image, empty bool
	}{
		{"empty", "", false, false},
		{"malformed", `{"input": [`, false, false},
		{"lenient prefix", `prefix{"input":{"type":"input_image","image_url":"data:image/png;base64,"}}`, true, true},
		{"plain text", `{"input":"describe this image"}`, false, false},
		{"literal tokens", `{"input":[{"type":"function_call_output","output":"input_image image_url"}]}`, false, false},
		{"unrelated field", `{"metadata":{"image_url":"example"}}`, false, false},
		{"url only", `{"input":[{"content":[{"image_url":null}]}]}`, true, false},
		{"escaped url only", `{"input":{"image_\u0075rl":"url"}}`, true, false},
		{"escaped type only", `{"input":[{"type":" input_\u0069mage " }]}`, true, false},
		{"escaped empty", `{"\u0069nput":[{"type":"input_\u0069mage","image_\u0075rl":"data:image/png;base64,"}]}`, true, true},
		{"tool output", `{"input":[{"type":"function_call_output","output":[{"type":"input_image","image_url":"data:image/png;base64,"}]}]}`, true, false},
		{"duplicate input", `{"input":"text","input":[{"type":"input_image"}]}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.Equal(t, tc.image, OpenAIRequestBodyMayContainImageInput(body))
			require.Equal(t, tc.empty, openAIRequestBodyMayContainEmptyBase64InputImage(body))
			require.Equal(t, tc.body, string(body))
		})
	}
}

func BenchmarkOpenAIImageInputChecks(b *testing.B) {
	for _, size := range []struct {
		name string
		n    int
	}{{"1KiB", 1 << 10}, {"16KiB", 16 << 10}, {"1MiB", 1 << 20}} {
		payload := strings.Repeat("S", size.n)
		for _, sample := range []struct {
			name, body   string
			image, empty bool
		}{
			{"text", `{"input":[{"role":"user","content":[{"type":"input_text","text":"` + payload + `"}]}]}`, false, false},
			{"image", `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + payload + `"}]}]}`, true, false},
			{"empty", `{"input":[{"role":"user","content":[{"type":"input_text","text":"` + payload + `"},{"type":"input_image","image_url":"data:image/png;base64,"}]}]}`, true, true},
		} {
			body := []byte(sample.body)
			for _, check := range []struct {
				name string
				fn   func([]byte) bool
				want bool
			}{
				{"vision", OpenAIRequestBodyMayContainImageInput, sample.image},
				{"emptyBase64", openAIRequestBodyMayContainEmptyBase64InputImage, sample.empty},
			} {
				b.Run(size.name+"/"+sample.name+"/"+check.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if check.fn(body) != check.want {
							b.Fatal("unexpected image classification")
						}
					}
				})
			}
		}
	}
}
