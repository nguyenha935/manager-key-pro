package tokens

import (
	"encoding/json"
	"strings"
)

// IsFinalChunk báo một khung của luồng có phải khung KẾT THÚC hay không.
//
// ĐÂY LÀ BẢN LỀ CỦA CẢ KIẾN TRÚC. Máy chủ không đánh dấu khung cuối: nó gọi
// plugin cho từng khung rồi thôi, và chỉ báo "xong" ở một lượt riêng chạy bất
// đồng bộ sau đó. Mục tiêu của hệ này là kết thúc request thì số liệu đã đủ để
// ghi sổ, không chậm một nhịp; muốn vậy phải tự nhận ra khung cuối ngay trong
// lượt gọi đồng bộ, rồi chốt tiền tại chỗ.
//
// Bản trước không làm thế nên phải chờ lượt bất đồng bộ kia: đo trên 1.720
// request, 952 request chốt tiền muộn hơn năm giây sau khi dòng log đã hiện,
// chậm nhất năm phút.
//
// Mỗi định dạng trình khách tự nhận kết thúc một kiểu, và khung tới tay plugin
// đã được máy chủ dịch sang định dạng TRÌNH KHÁCH, nên phải hỏi theo định dạng
// đó chứ không theo nhà cung cấp.
//
// Định dạng lạ trả về false. Khi ấy request sẽ chốt ở lượt "xong" của máy chủ,
// muộn hơn nhưng không sai; cột ghi lại nơi chốt cho biết điều đó đang xảy ra
// bao nhiêu, để thêm định dạng mới vào đây.
func IsFinalChunk(sourceFormat, raw string) bool {
	switch normalizeFormat(sourceFormat) {
	case "openai":
		// Khung mang finish_reason CHƯA phải khung cuối: máy chủ bật tuỳ chọn
		// kèm số liệu dùng, nên còn một khung usage đi sau nó. Dấu chấm hết
		// thật là dòng [DONE].
		return hasDoneSentinel(raw)
	case "openai-response", "codex":
		return anyPayload(raw, func(f frame) bool {
			switch f.Type {
			case "response.completed", "response.done",
				"response.incomplete", "response.failed":
				return true
			}
			return false
		})
	case "claude", "anthropic":
		return anyPayload(raw, func(f frame) bool { return f.Type == "message_stop" })
	case "gemini", "gemini-cli", "antigravity":
		// finishReason một mình CHƯA phải kết thúc. Nguồn Gemini thật khai nó cùng
		// khung với usageMetadata, còn khung máy chủ dịch sang thì không: đo trên
		// CPA 8.1.2 ngày 2026-12-22, luồng dịch từ nguồn OpenAI mở đầu bằng một
		// khung STOP rỗng trước cả chữ đầu tiên và gửi số liệu ở một khung riêng
		// sau cùng, luồng dịch từ Claude ghi STOP sau mỗi lệnh gọi công cụ. Chốt
		// tại khung STOP ấy là bỏ cả câu trả lời lẫn lời khai. Luồng không có
		// khung nào đủ cả hai thì chốt ở lượt kết thúc của máy chủ, như luồng
		// OpenAI không có [DONE].
		return anyPayload(raw, func(f frame) bool {
			u := f.UsageMetadata
			if u == nil || (deref(u.PromptTokenCount) <= 0 && deref(u.TotalTokenCount) <= 0) {
				return false
			}
			for _, c := range f.Candidates {
				if strings.TrimSpace(c.FinishReason) != "" {
					return true
				}
			}
			return false
		})
	case "ollama":
		return anyPayload(raw, func(f frame) bool { return f.Done != nil && *f.Done })
	}
	return false
}

// KnownFormat báo định dạng này có luật nhận khung cuối hay chưa. Dùng để đo,
// không dùng để quyết.
func KnownFormat(sourceFormat string) bool {
	switch normalizeFormat(sourceFormat) {
	case "openai", "openai-response", "codex", "claude", "anthropic",
		"gemini", "gemini-cli", "antigravity", "ollama":
		return true
	}
	return false
}

func normalizeFormat(f string) string {
	return strings.ToLower(strings.TrimSpace(f))
}

// hasDoneSentinel tìm dòng [DONE]. Phải quét chuỗi thô chứ không qua Payloads,
// vì [DONE] không phải JSON nên Payloads bỏ nó.
func hasDoneSentinel(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if rest, isData := strings.CutPrefix(line, "data:"); isData {
			line = strings.TrimSpace(rest)
		}
		if line == "[DONE]" {
			return true
		}
	}
	return false
}

func anyPayload(raw string, match func(frame) bool) bool {
	for _, payload := range Payloads(raw) {
		if f, ok := parseFrame(payload); ok && match(f) {
			return true
		}
	}
	return false
}

// FinishReasonOf trả lý do kết thúc mà nhà cung cấp khai, rỗng khi không khai.
//
// Không dùng để quyết thành hay bại: một luồng dừng vì chạm giới hạn độ dài
// vẫn là đã phục vụ. Nó chỉ để hiển thị và để soi khi số liệu trông lạ.
func FinishReasonOf(raw string) string {
	for _, payload := range Payloads(raw) {
		var f struct {
			Choices []struct {
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Candidates []struct {
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			Delta *struct {
				StopReason *string `json:"stop_reason"`
			} `json:"delta"`
			Response *struct {
				Status string `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(payload), &f) != nil {
			continue
		}
		for _, c := range f.Choices {
			if c.FinishReason != nil && *c.FinishReason != "" {
				return *c.FinishReason
			}
		}
		for _, c := range f.Candidates {
			if c.FinishReason != "" {
				return c.FinishReason
			}
		}
		if f.Delta != nil && f.Delta.StopReason != nil && *f.Delta.StopReason != "" {
			return *f.Delta.StopReason
		}
		if f.Response != nil && f.Response.Status != "" {
			return f.Response.Status
		}
	}
	return ""
}
