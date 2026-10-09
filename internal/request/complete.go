package request

import (
	"encoding/json"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// Complete chạy ở hook request.complete. Máy chủ bắn hook này trên một luồng
// riêng, sau khi request đã kết thúc, và nó KHÔNG mang token.
//
// Vai trò của nó hẹp và rõ: nó là nguồn kết luận về LỖI và HUỶ, và là lưới đỡ
// cho những định dạng khung mà lớp token chưa nhận ra khung kết thúc. Nó không
// bao giờ được sửa một request đã chốt, kể cả khi nó mang tin khác.
//
// Lý do phải hẹp như vậy: hook này và bản ghi mức dùng tới không theo thứ tự
// nào cả. Bản trước cho cả hai cùng quyền tính lại tiền, và đó là nguồn của
// những request bị hoàn rồi trừ lại ngay sau đó.
func (e *Engine) Complete(payload []byte) ([]byte, error) {
	var in CompletionPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	if !ok {
		// Không có trong bộ nhớ: đã chốt và dọn xong, hoặc không phải request
		// của plugin. Không làm gì.
		return noChange, nil
	}
	if f.Kind == KindCount {
		e.countCompleted(f, in)
		return noChange, nil
	}
	e.finalize(f, finalInput{
		By:         ByComplete,
		Host:       hostOutcomeOf(in.Outcome),
		HTTPStatus: in.StatusCode,
		HostError:  in.Error,
	})
	return noChange, nil
}

// hostOutcomeOf quy chuỗi máy chủ gửi về một trong bốn giá trị đã biết.
func hostOutcomeOf(raw string) outcome.HostOutcome {
	switch raw {
	case "succeeded":
		return outcome.HostSucceeded
	case "failed":
		return outcome.HostFailed
	case "rejected":
		return outcome.HostRejected
	case "canceled", "cancelled":
		return outcome.HostCanceled
	}
	return outcome.HostFailed
}
