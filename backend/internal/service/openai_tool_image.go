package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const unavailableToolImage = `{"type":"input_text","text":"[Tool image unavailable: invalid image data. No image was received for this part.]"}`

func sanitizeOpenAIImageRejection(ctx context.Context, status int, request, response []byte) []byte {
	if status != http.StatusBadRequest {
		return response
	}
	switch extractUpstreamErrorCode(response) {
	case "invalid_image", "invalid_image_url", "invalid_image_format", "invalid_base64_image", "image_parse_error":
	case "", "invalid_value":
		if !strings.Contains(strings.ToLower(extractUpstreamErrorMessage(response)), "does not represent a valid image") {
			return response
		}
	default:
		return response
	}
	input := gjson.GetBytes(request, "input")
	toolImages, messageImages := 0, 0
	firstTool := "none"
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			if isCodexToolCallOutputItemType(item.Get("type").String()) {
				count := openAIInputImageCount(item.Get("output"))
				if count > 0 && toolImages == 0 {
					firstTool = openAIImageToolLabel(input, item)
				}
				toolImages += count
			} else {
				messageImages += openAIInputImageCount(item.Get("content"))
				if item.Get("type").String() == "input_image" {
					messageImages++
				}
			}
			return true
		})
	}
	logger.FromContext(ctx).Warn("openai.input_image_rejected", zap.Int("tool_images", toolImages),
		zap.Int("message_images", messageImages), zap.String("first_tool", firstTool))
	return fmt.Appendf(nil, `{"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"The provider rejected an input image. This request contained %d tool images and %d message images."}}`, toolImages, messageImages)
}

func openAIInputImageCount(parts gjson.Result) int {
	count := 0
	if parts.IsArray() {
		parts.ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").String() == "input_image" {
				count++
			}
			return true
		})
	}
	return count
}

func normalizeOpenAIToolImages(ctx context.Context, body []byte) []byte {
	if !openAIRequestBodyMayContainInputImageToken(body) {
		return body
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body
	}
	var result []byte
	var fields []zap.Field
	offset, invalid, inputIndex := 0, 0, -1
	input.ForEach(func(_, item gjson.Result) bool {
		inputIndex++
		if !isCodexToolCallOutputItemType(item.Get("type").String()) {
			return true
		}
		output := item.Get("output")
		if !output.IsArray() {
			return true
		}
		partIndex := -1
		output.ForEach(func(_, part gjson.Result) bool {
			partIndex++
			if part.Get("type").String() != "input_image" {
				return true
			}
			reason := invalidOpenAIToolImage(part)
			if reason == "" {
				return true
			}
			if invalid == 0 {
				fields = []zap.Field{zap.Int("input_index", inputIndex), zap.Int("part_index", partIndex),
					zap.String("reason", reason), zap.String("tool", openAIImageToolLabel(input, item))}
			}
			invalid++
			result = append(result, body[offset:part.Index]...)
			result = append(result, unavailableToolImage...)
			offset = part.Index + len(part.Raw)
			return true
		})
		return true
	})
	if invalid == 0 {
		return body
	}
	logger.FromContext(ctx).Warn("openai.tool_image_invalid", append(fields, zap.Int("invalid_count", invalid))...)
	return append(result, body[offset:]...)
}

func openAIImageToolLabel(input, output gjson.Result) string {
	callID := output.Get("call_id").String()
	if callID == "" {
		return "unknown"
	}
	label := "unknown"
	input.ForEach(func(_, item gjson.Result) bool {
		if !isCodexToolCallContextItemType(item.Get("type").String()) || item.Get("call_id").String() != callID {
			return true
		}
		switch name := item.Get("name").String(); name {
		case "view_image", "exec", "js", "browser_screenshot", "take_screenshot", "screenshot":
			label = name
		default:
			label = "other"
		}
		return false
	})
	return label
}

func invalidOpenAIToolImage(part gjson.Result) string {
	if strings.TrimSpace(part.Get("file_id").String()) != "" {
		return ""
	}
	url := strings.TrimSpace(part.Get("image_url").String())
	if url == "" {
		return "empty"
	}
	if len(url) < 5 || !strings.EqualFold(url[:5], "data:") {
		return ""
	}
	header, payload, ok := strings.Cut(url, ",")
	if !ok || len(header) < 7 || !strings.EqualFold(header[len(header)-7:], ";base64") {
		return "invalid_data_url"
	}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return "empty"
	}
	encoding := base64.StdEncoding
	if !strings.HasSuffix(payload, "=") {
		encoding = base64.RawStdEncoding
	}
	return checkOpenAIToolImageBytes(base64.NewDecoder(encoding, strings.NewReader(payload)))
}

// Check framing without decompressing untrusted pixels or buffering the whole file.
func checkOpenAIToolImageBytes(reader io.Reader) string {
	var block [8192]byte
	var tail [12]byte
	var format string
	var webpSize int64
	var size int64
	for {
		count, err := io.ReadFull(reader, block[:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return "invalid_base64"
		}
		if size == 0 {
			format = http.DetectContentType(block[:count])
			if _, ok := openAIImageBackfillContentTypes[format]; !ok {
				return "invalid_header"
			}
			if format == "image/webp" {
				if _, _, ok := detectOpenAIWebPDimensions(block[:count]); !ok {
					return "invalid_header"
				}
				webpSize = int64(binary.LittleEndian.Uint32(block[4:8])) + 8
			}
		}
		size += int64(count)
		if count >= len(tail) {
			copy(tail[:], block[count-len(tail):count])
		} else {
			copy(tail[:], tail[count:])
			copy(tail[len(tail)-count:], block[:count])
		}
		if err != nil {
			break
		}
	}
	switch format {
	case "image/png":
		if size < 57 || !bytes.Equal(tail[:], []byte("\x00\x00\x00\x00IEND\xaeB\x60\x82")) {
			return "truncated"
		}
	case "image/jpeg":
		if size < 14 || tail[10] != 0xff || tail[11] != 0xd9 {
			return "truncated"
		}
	case "image/gif":
		if size < 20 || tail[11] != 0x3b {
			return "truncated"
		}
	case "image/webp":
		if size < webpSize {
			return "truncated"
		}
	}
	return ""
}
