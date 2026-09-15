package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/plugin"
)

// HostAuths hỏi máy chủ danh sách credential của nó.
//
// Đây là callback DUY NHẤT máy chủ cho phép gọi ngược. Nó KHÔNG mang danh sách
// model, nên phần model phải lấy riêng qua cổng loopback. Bản trước thiếu vế
// đó, và hậu quả đo được là 147 trên 161 credential không có model nào, tức
// màn hình danh mục gần như trống.
func HostAuths() ([]catalog.HostAuth, error) {
	raw, err := plugin.HostRPC("host.auth.list", map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("hỏi máy chủ danh sách credential: %w", err)
	}
	// Máy chủ trả {"files": [HostAuthFileEntry...]} — đúng tên trường của gói
	// pluginapi, đã đối chiếu với mã nguồn máy chủ. Bản trước đi tìm "auths" và
	// "items", không thấy thì trả danh sách RỖNG mà không báo gì, nên nguồn máy
	// chủ chưa bao giờ đóng góp một credential nào và mọi credential đang phục
	// vụ đều bị danh mục đánh dấu là đã biến mất. Giờ không có khoá "files" là
	// lỗi, không phải là "không có gì".
	var wrapped struct {
		Files *[]hostAuthRow `json:"files"`
	}
	if errDecode := json.Unmarshal(raw, &wrapped); errDecode != nil {
		return nil, fmt.Errorf("đọc danh sách credential máy chủ trả về: %w", errDecode)
	}
	if wrapped.Files == nil {
		return nil, fmt.Errorf("máy chủ trả lời không có khoá files: %.200s", string(raw))
	}
	return convert(*wrapped.Files), nil
}

// hostAuthRow là pluginapi.HostAuthFileEntry, chép đúng tên trường. Plugin
// không nhập gói SDK của máy chủ, nên hình dạng này phải giữ khớp bằng tay.
type hostAuthRow struct {
	ID             string `json:"id"`
	AuthIndex      string `json:"auth_index"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Provider       string `json:"provider"`
	Label          string `json:"label"`
	Status         string `json:"status"`
	StatusMessage  string `json:"status_message"`
	Disabled       bool   `json:"disabled"`
	Unavailable    bool   `json:"unavailable"`
	NextRetryAfter string `json:"next_retry_after"`
	RuntimeOnly    bool   `json:"runtime_only"`
}

func convert(rows []hostAuthRow) []catalog.HostAuth {
	out := make([]catalog.HostAuth, 0, len(rows))
	for _, r := range rows {
		id := r.ID
		if id == "" {
			// Credential chỉ có trong bộ nhớ không mang id; tên tệp hay định danh
			// lúc chạy là thứ duy nhất nhận ra nó, và cũng là thứ lượt chọn
			// credential ghi lại.
			id = r.Name
		}
		out = append(out, catalog.HostAuth{
			ID: id, AuthIndex: r.AuthIndex, Provider: r.Provider, Kind: r.Type,
			Label: r.Label, Status: r.Status, Disabled: r.Disabled,
			Unavailable: r.Unavailable, StatusMessage: r.StatusMessage,
			RetryAfter: retryAfterMillis(r.NextRetryAfter),
		})
	}
	return out
}

// retryAfterMillis đọc mốc thử lại máy chủ ghi dạng RFC 3339. Mốc rỗng hay mốc
// không của Go ("0001-01-01") đều là "không có mốc".
func retryAfterMillis(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || at.IsZero() || at.Year() < 2000 {
		return 0
	}
	return at.UnixMilli()
}
