// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// modelPaths là mọi chỗ một câu trả lời nêu tên model.
var modelPaths = []string{"model", "modelVersion", "response.model", "response.modelVersion", "message.model"}

const (
	// maxFrame là cỡ lớn nhất của một khung còn được gom để đổi tên model.
	maxFrame = 8 << 20
	// bigFrame là cỡ mà từ đó mẩu không thể kết thúc khung được nối thẳng, khỏi quét lại cả khung.
	bigFrame = 64 << 10
)

// Phép kiểm JSON dùng encoding/json chứ không dùng gjson: gjson đệ quy theo độ lồng, và thân lồng vài
// triệu lớp làm tràn ngăn xếp của cả tiến trình CPA, thứ recover không bắt được.
func renameModel(body []byte, model string) []byte {
	if model == "" || !json.Valid(bytes.TrimSpace(body)) {
		return body
	}
	out := body
	for _, path := range modelPaths {
		if gjson.GetBytes(out, path).Exists() {
			if updated, err := sjson.SetBytes(out, path, model); err == nil {
				out = updated
			}
		}
	}
	return out
}

type streamRenamer struct {
	model       string
	pending     []byte
	commentOpen bool
}

func newStreamRenamer(model string) *streamRenamer {
	return &streamRenamer{model: model}
}

func (rewriter *streamRenamer) Write(chunk []byte) []byte {
	if rewriter == nil || rewriter.model == "" || len(chunk) == 0 {
		return chunk
	}
	if n := len(rewriter.pending); n > bigFrame && n < maxFrame && !bytes.ContainsAny(chunk, "\n}") {
		rewriter.pending = append(rewriter.pending, chunk...)
		return nil
	}
	if rewriter.commentOpen {
		rewriter.commentOpen = !startsStreamField(chunk)
		if rewriter.commentOpen {
			end := bytes.IndexByte(chunk, '\n') + 1
			if end == 0 {
				return chunk
			}
			rewriter.commentOpen = false
			return append(bytes.Clone(chunk[:end]), rewriter.Write(chunk[end:])...)
		}
	}
	if isSSECommentChunk(chunk) {
		if output := rewriter.forwardSSEComment(chunk); output != nil {
			rewriter.commentOpen = chunk[len(chunk)-1] != '\n'
			return output
		}
	}
	if len(rewriter.pending) > 0 {
		needsLineBreak := sseChunksNeedLineBreak(rewriter.pending, chunk)
		combined := make([]byte, 0, len(rewriter.pending)+len(chunk)+1)
		combined = append(combined, rewriter.pending...)
		if needsLineBreak {
			combined = append(combined, '\n')
		}
		combined = append(combined, chunk...)
		chunk = combined
		rewriter.pending = nil
	}
	chunk = normalizeGluedSSEEvents(chunk)
	trimmed := bytes.TrimSpace(chunk)
	if len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed) {
		return renameModel(trimmed, rewriter.model)
	}
	complete, remainder := splitCompleteSSE(chunk)
	if len(remainder) > maxFrame {
		return append(renameLines(complete, rewriter.model), remainder...)
	}
	if len(complete) == 0 {
		if payload := lastSSEDataPayload(chunk); json.Valid(payload) {
			return renameLines(chunk, rewriter.model)
		}
		rewriter.pending = append([]byte(nil), chunk...)
		return nil
	}
	if isSSECommentChunk(remainder) {
		rewriter.commentOpen = remainder[len(remainder)-1] != '\n'
		return append(renameLines(complete, rewriter.model), remainder...)
	}
	rewriter.pending = append([]byte(nil), remainder...)
	return renameLines(complete, rewriter.model)
}

func (rewriter *streamRenamer) forwardSSEComment(chunk []byte) []byte {
	pending := rewriter.pending
	if len(pending) == 0 {
		return chunk
	}

	comment := bytes.TrimLeft(chunk, "\r\n")
	if prefixLen := len(chunk) - len(comment); prefixLen > 0 {
		pending = append(pending, chunk[:prefixLen]...)
		if complete, remainder := splitCompleteSSE(pending); len(complete) > 0 {
			rewriter.pending = nil
			return append(append(renameLines(complete, rewriter.model), remainder...), comment...)
		}
	}
	if !pendingEndsLine(pending) {
		return nil
	}
	if payload := lastSSEDataPayload(pending); json.Valid(payload) || bytes.Equal(bytes.TrimSpace(payload), []byte("[DONE]")) {
		rewriter.pending = nil
		return append(renameLines(pending, rewriter.model), comment...)
	}
	rewriter.pending = pending
	return comment
}

func (rewriter *streamRenamer) Finish() []byte {
	if rewriter == nil {
		return nil
	}
	rewriter.commentOpen = false
	pending := rewriter.pending
	rewriter.pending = nil
	if len(pending) == 0 {
		return nil
	}
	return renameLines(pending, rewriter.model)
}

func splitCompleteSSE(chunk []byte) ([]byte, []byte) {
	lastLF := bytes.LastIndex(chunk, []byte("\n\n"))
	lastCRLF := bytes.LastIndex(chunk, []byte("\r\n\r\n"))
	index, width := lastLF, 2
	if lastCRLF > lastLF {
		index, width = lastCRLF, 4
	}
	if index < 0 {
		return nil, chunk
	}
	end := index + width
	return chunk[:end], chunk[end:]
}

func renameLines(payload []byte, model string) []byte {
	lines := bytes.Split(payload, []byte("\n"))
	for index, line := range lines {
		prefix, data, ok := sseDataLine(line)
		if !ok || len(data) == 0 || data[0] != '{' || !json.Valid(data) {
			continue
		}
		lines[index] = append(append([]byte(nil), prefix...), renameModel(data, model)...)
	}
	return bytes.Join(lines, []byte("\n"))
}

func lastSSEDataPayload(chunk []byte) []byte {
	lines := bytes.Split(chunk, []byte("\n"))
	for index := len(lines) - 1; index >= 0; index-- {
		if _, data, ok := sseDataLine(lines[index]); ok && len(data) > 0 {
			return data
		}
	}
	return nil
}

func sseDataLine(line []byte) ([]byte, []byte, bool) {
	if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
		return []byte("data: "), data, true
	}
	if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
		return []byte("data:"), data, true
	}
	return nil, nil, false
}

func sseChunksNeedLineBreak(pending, chunk []byte) bool {
	if len(pending) == 0 || len(chunk) == 0 || !bytes.HasPrefix(chunk, []byte("data:")) {
		return false
	}
	lineStart := bytes.LastIndexByte(pending, '\n') + 1
	return lineStart < len(pending) && bytes.HasPrefix(pending[lineStart:], []byte("event:"))
}

func startsStreamField(chunk []byte) bool {
	for _, prefix := range []string{"event:", "data:", "id:", "retry:", ":"} {
		if bytes.HasPrefix(chunk, []byte(prefix)) {
			return true
		}
	}
	return bytes.HasPrefix(bytes.TrimLeft(chunk, " \t"), []byte("{"))
}

// isSSECommentChunk nói mọi dòng của mẩu đều là chú thích SSE, như ": keep-alive".
func isSSECommentChunk(chunk []byte) bool {
	if start := bytes.TrimLeft(chunk, "\r\n"); len(start) == 0 || start[0] != ':' {
		return false
	}
	for line := range bytes.SplitSeq(chunk, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			continue
		}
		if line[0] != ':' {
			return false
		}
	}
	return true
}

// pendingEndsLine nói phần đang giữ dừng ở ranh giới dòng, tức dấu ":" kế tiếp mở một dòng mới.
func pendingEndsLine(pending []byte) bool {
	if len(pending) == 0 || pending[len(pending)-1] == '\n' {
		return true
	}
	lineStart := bytes.LastIndexByte(pending, '\n') + 1
	return bytes.HasPrefix(pending[lineStart:], []byte("event:"))
}

func normalizeGluedSSEEvents(chunk []byte) []byte {
	chunk = replaceGluedSSE(chunk, []byte("}event:"), []byte("}\n\nevent:"))
	chunk = replaceGluedSSE(chunk, []byte("}\r\nevent:"), []byte("}\r\n\r\nevent:"))
	chunk = replaceGluedSSE(chunk, []byte("}data:"), []byte("}\ndata:"))
	return replaceGluedSSE(chunk, []byte("}\r\ndata:"), []byte("}\r\ndata:"))
}

func replaceGluedSSE(chunk, old, replacement []byte) []byte {
	if len(chunk) == 0 || !bytes.Contains(chunk, old) {
		return chunk
	}
	var out []byte
	remaining := chunk
	for {
		index := bytes.Index(remaining, old)
		if index < 0 {
			return append(out, remaining...)
		}
		lineStart := bytes.LastIndexByte(remaining[:index], '\n')
		candidate := remaining[:index+1]
		if lineStart >= 0 {
			candidate = remaining[lineStart+1 : index+1]
		}
		_, data, ok := sseDataLine(candidate)
		if ok && len(data) > 0 && json.Valid(data) {
			out = append(out, remaining[:index]...)
			out = append(out, replacement...)
			remaining = remaining[index+len(old):]
			continue
		}
		out = append(out, remaining[:index+len(old)]...)
		remaining = remaining[index+len(old):]
	}
}

// bodyFor thay đúng trường model của thân, mọi byte khác giữ nguyên.
func bodyFor(body []byte, model string) []byte {
	if !json.Valid(body) || !gjson.GetBytes(body, "model").Exists() {
		return body
	}
	out, err := sjson.SetBytes(body, "model", model)
	if err != nil {
		return body
	}
	return out
}

// Protocol đưa tên định dạng của CPA về một cách gọi.
func Protocol(raw string) string {
	switch name := strings.ToLower(strings.TrimSpace(raw)); name {
	case "anthropic":
		return "claude"
	case "responses", "openai-responses", "openai_responses":
		return "openai-response"
	case "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions":
		return "openai"
	case "gemini-cli":
		return "interactions"
	default:
		return name
	}
}

// ProtocolOf đoán định dạng từ thân khi CPA không nói.
func ProtocolOf(body []byte) string {
	for _, probe := range []struct{ field, protocol string }{
		{"input", "openai-response"}, {"instructions", "openai-response"}, {"system", "claude"},
		{"messages", "openai"}, {"contents", "gemini"},
	} {
		if gjson.GetBytes(body, probe.field).Exists() {
			return probe.protocol
		}
	}
	return ""
}
