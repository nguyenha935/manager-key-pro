package api

import "encoding/json"

// Envelope là vỏ trả lời của mọi lời gọi plugin.
//
// Hình dạng này cũng có ở gói cổng ABI (plugin.OK, plugin.OKRaw, plugin.Err,
// plugin.ErrStatus), và bản sao ở đây là CÓ CHỦ ĐÍCH: gói đó mang cgo, nên
// nhập nó sẽ kéo cgo vào mọi phép kiểm thử của bảng tuyến — đúng lý do phần lõi
// cũng không nhập nó. Ba trường JSON dưới đây là giao thức với máy chủ; đổi
// chúng ở một nơi mà không đổi ở nơi kia là đổi giao thức.
type Envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *EnvelopeError  `json:"error,omitempty"`
}

// EnvelopeError là phần lỗi của vỏ trả lời.
type EnvelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// http_status là tên trường máy chủ đọc. Có nó thì lỗi tới trình khách mang
	// đúng mã trạng thái; thiếu nó máy chủ chỉ có một câu chữ.
	HTTPStatus int `json:"http_status,omitempty"`
}

// OK bọc một giá trị đã đóng gói được.
func OK(result any) ([]byte, error) {
	raw, errMarshal := json.Marshal(result)
	if errMarshal != nil {
		return nil, errMarshal
	}
	return json.Marshal(Envelope{OK: true, Result: json.RawMessage(raw)})
}

// Err là vỏ lỗi không kèm mã trạng thái.
func Err(code, message string) []byte {
	raw, _ := json.Marshal(Envelope{OK: false, Error: &EnvelopeError{Code: code, Message: message}})
	return raw
}

// ErrStatus là Err kèm mã HTTP, cho những chỗ "từ chối" là câu trả lời hợp lệ
// chứ không phải sự cố.
func ErrStatus(code, message string, status int) []byte {
	raw, _ := json.Marshal(Envelope{OK: false,
		Error: &EnvelopeError{Code: code, Message: message, HTTPStatus: status}})
	return raw
}
