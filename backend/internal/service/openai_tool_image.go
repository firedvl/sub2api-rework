package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const rejectedToolImage = `{"type":"input_text","text":"[Tool image unavailable: the provider rejected this image. No image was received for this part.]"}`
const unavailableToolImage = `{"type":"input_text","text":"[Tool image unavailable: invalid image data. No image was received for this part.]"}`

// Only provider image validation errors are eligible. Size, policy, quota
// and authentication failures must keep their original handling.
func openAIImageRejectionCode(status int, response []byte) string {
	if status != http.StatusBadRequest {
		return ""
	}
	code := extractUpstreamErrorCode(response)
	switch code {
	case "invalid_image", "invalid_image_url", "invalid_image_format", "invalid_base64_image", "image_parse_error":
		return code
	case "", "invalid_value":
		if strings.Contains(strings.ToLower(extractUpstreamErrorMessage(response)), "does not represent a valid image") {
			return "invalid_image"
		}
	}
	return ""
}

func sanitizeOpenAIImageRejection(ctx context.Context, status int, request, response []byte) []byte {
	code := openAIImageRejectionCode(status, response)
	if code == "" {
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
	fields := []zap.Field{zap.String("reason", code), zap.Int("tool_images", toolImages),
		zap.Int("message_images", messageImages), zap.String("first_tool", firstTool)}
	hint := "Check the image format and send the image again."
	if toolImages > 0 && messageImages == 0 {
		hint = "The images came from tool results. Regenerate the screenshot or start a fresh conversation without the old tool results."
	}
	if i, j, ok := rejectedToolImageIndex(response); ok {
		fields = append(fields, zap.Int("input_index", i), zap.Int("part_index", j))
		hint = fmt.Sprintf("Check the image at input[%d].output[%d].", i, j)
	}
	logger.FromContext(ctx).Warn("openai.input_image_rejected", fields...)
	return fmt.Appendf(nil, `{"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"The provider rejected an input image (%s). This request contained %d tool images and %d message images. %s"}}`, code, toolImages, messageImages, hint)
}

var toolImageParam = regexp.MustCompile(`^input(?:\[([0-9]+)\]|\.([0-9]+))\.output(?:\[([0-9]+)\]|\.([0-9]+))(?:\.image_url|\.file_id)?$`)

func rejectedToolImageIndex(response []byte) (int, int, bool) {
	m := toolImageParam.FindStringSubmatch(strings.TrimSpace(gjson.GetBytes(response, "error.param").String()))
	if m == nil {
		return 0, 0, false
	}
	i, errI := strconv.Atoi(m[1] + m[2])
	j, errJ := strconv.Atoi(m[3] + m[4])
	return i, j, errI == nil && errJ == nil
}

// Inspect the final wire body, before sanitizing the provider error. Never
// discard an entire tool history just because a provider rejected one image.
func retryRejectedOpenAIToolImages(ctx context.Context, c *gin.Context, account *Account, state *openAIResponsesRejectedFieldRetryState, status int, body, response []byte) []byte {
	if status != http.StatusBadRequest || account == nil || !account.IsOpenAI() || ctx.Err() != nil ||
		c == nil || IsResponseCommitted(c) || c.Writer.Written() || c.Request.Context().Err() != nil {
		return nil
	}
	code := openAIImageRejectionCode(status, response)
	if code == "" {
		return nil
	}
	target, targetPart, indexed := rejectedToolImageIndex(response)
	param := strings.TrimSpace(gjson.GetBytes(response, "error.param").String())
	if !indexed && param != "" && param != "input" {
		return nil
	}

	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return nil
	}
	var result []byte
	var firstReason string
	var firstInput, firstPart, changed, offset int
	inputIndex := -1
	input.ForEach(func(_, item gjson.Result) bool {
		inputIndex++
		if ctx.Err() != nil {
			return false
		}
		if (indexed && inputIndex != target) || !isCodexToolCallOutputItemType(item.Get("type").String()) {
			return true
		}
		output := item.Get("output")
		if !output.IsArray() {
			return true
		}
		partIndex := -1
		output.ForEach(func(_, part gjson.Result) bool {
			partIndex++
			if (indexed && partIndex != targetPart) || part.Get("type").String() != "input_image" {
				return true
			}
			replacement, reason := repairRejectedToolImage(part, indexed)
			if reason == "" {
				return true
			}
			if changed == 0 {
				firstInput, firstPart, firstReason = inputIndex, partIndex, reason
			}
			changed++
			result = append(result, body[offset:part.Index]...)
			result = append(result, replacement...)
			offset = part.Index + len(part.Raw)
			return !indexed && ctx.Err() == nil
		})
		return !indexed
	})
	if changed == 0 || ctx.Err() != nil || c.Request.Context().Err() != nil {
		return nil
	}
	result = append(result, body[offset:]...)
	if !state.allow(result, true) {
		return nil
	}
	logger.FromContext(ctx).Warn("openai.tool_image_recovery", zap.String("code", code),
		zap.String("reason", firstReason), zap.Int("changed", changed),
		zap.Int("input_index", firstInput), zap.Int("part_index", firstPart))
	return result
}

func repairRejectedToolImage(part gjson.Result, indexed bool) (string, string) {
	url := part.Get("image_url").String()
	header, payload, ok := strings.Cut(strings.TrimSpace(url), ",")
	if ok && strings.HasPrefix(strings.ToLower(header), "data:") && strings.HasSuffix(strings.ToLower(header), ";base64") {
		payload = strings.TrimSpace(payload)
		encoding := base64.StdEncoding
		if !strings.HasSuffix(payload, "=") {
			encoding = base64.RawStdEncoding
		}
		r := bufio.NewReader(base64.NewDecoder(encoding, strings.NewReader(payload)))
		prefix, _ := r.Peek(512)
		format := http.DetectContentType(prefix)
		if format == "image/png" && !validToolPNGChunks(r) {
			return unavailableToolImage, "invalid_png"
		}
		if _, supported := openAIImageBackfillContentTypes[format]; supported {
			prefix := "data:" + format + ";base64,"
			if header == prefix[:len(prefix)-1] && len(payload)%4 == 0 && len(url) == len(prefix)+len(payload) && !strings.ContainsAny(payload, "\r\n") {
				if !indexed {
					return "", ""
				}
				return rejectedToolImage, "provider_index"
			}
			payload = strings.NewReplacer("\r", "", "\n", "").Replace(payload)
			canonical := prefix + payload + strings.Repeat("=", (4-len(payload)%4)%4)
			if canonical != url {
				if repaired, err := sjson.Set(part.Raw, "image_url", canonical); err == nil {
					return repaired, "data_url"
				}
			}
		}
	}
	if indexed {
		return rejectedToolImage, "provider_index"
	}
	return "", ""
}

// Verify chunk lengths and CRCs in one bounded-memory pass. A valid signature
// and IEND alone miss damage in the middle of a screenshot. Do not inflate pixels.
func validToolPNGChunks(r io.Reader) bool {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return false
	}
	var checksum [4]byte
	hash := crc32.NewIEEE()
	buf := make([]byte, 32*1024)
	hasData := false
	for first := true; ; first = false {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return false
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if first && (kind != "IHDR" || n != 13) {
			return false
		}
		hash.Reset()
		_, _ = hash.Write(header[4:])
		read, err := io.CopyBuffer(hash, io.LimitReader(r, n), buf)
		if err != nil || read != n {
			return false
		}
		if _, err := io.ReadFull(r, checksum[:]); err != nil || binary.BigEndian.Uint32(checksum[:]) != hash.Sum32() {
			return false
		}
		if kind == "IDAT" && n > 0 {
			hasData = true
		}
		if kind == "IEND" {
			return hasData && n == 0
		}
	}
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
