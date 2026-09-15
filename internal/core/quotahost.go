package core

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/plugin"
	"github.com/nguyenha935/manager-key-pro/internal/quota"
)

// quotaHost nối gói quota với máy chủ qua ABI.
//
// Gói quota chỉ biết một giao diện hẹp gồm hai hàm, không biết ABI C nào cả.
// Nhờ thế phép kiểm dựng được máy chủ giả, và một probe mới kiểm được trên
// phản hồi thật đã ghi lại mà không cần máy chủ chạy.
type quotaHost struct{}

// AuthJSON lấy trọn tệp xác thực của một credential.
//
// TỆP NÀY CHỨA ACCESS TOKEN VÀ REFRESH TOKEN. Không dòng nào được in nó ra
// nhật ký, và nó không được rời khỏi gói quota: probe đọc trường cần dùng rồi
// thả, không cất lại.
func (quotaHost) AuthJSON(_ context.Context, authIndex string) ([]byte, error) {
	raw, err := plugin.HostRPC("host.auth.get", map[string]any{"auth_index": authIndex})
	if err != nil {
		return nil, fmt.Errorf("hỏi máy chủ tệp xác thực: %w", err)
	}
	// Máy chủ trả {"auth_index":..., "name":..., "path":..., "json": {...}} —
	// tên trường của pluginapi.HostAuthGetResponse, đã đối chiếu mã máy chủ.
	var wrapped struct {
		JSON json.RawMessage `json:"json"`
	}
	if errDecode := json.Unmarshal(raw, &wrapped); errDecode != nil {
		return nil, fmt.Errorf("đọc tệp xác thực máy chủ trả về: %w", errDecode)
	}
	if len(wrapped.JSON) == 0 {
		return nil, fmt.Errorf("máy chủ trả lời không có khoá json")
	}
	return wrapped.JSON, nil
}

// HTTPDo gửi lời gọi ra ngoài QUA máy chủ, không bằng http.Client của plugin.
//
// Ba lý do, và cả ba đều là lý do máy chủ mở callback này ra:
// chính sách proxy của máy chủ được áp, nhật ký request của máy chủ ghi được
// lời gọi, và plugin không tự mở kết nối ra ngoài sau lưng người vận hành.
func (quotaHost) HTTPDo(_ context.Context, req quota.HTTPRequest) (quota.HTTPResponse, error) {
	raw, err := plugin.HostRPC("host.http.do", req)
	if err != nil {
		return quota.HTTPResponse{}, fmt.Errorf("máy chủ gọi ra ngoài: %w", err)
	}
	var resp quota.HTTPResponse
	if errDecode := json.Unmarshal(raw, &resp); errDecode != nil {
		return quota.HTTPResponse{}, fmt.Errorf("đọc phản hồi máy chủ trả về: %w", errDecode)
	}
	return resp, nil
}
