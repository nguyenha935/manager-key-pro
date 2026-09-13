package core

import (
	"encoding/json"
	"fmt"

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
	// Máy chủ trả về hoặc một mảng, hoặc một đối tượng bọc mảng. Nhận cả hai
	// thay vì đoán: hình dạng này do máy chủ quyết, và nó đã đổi một lần rồi.
	var direct []hostAuthRow
	if err := json.Unmarshal(raw, &direct); err == nil && len(direct) > 0 {
		return convert(direct), nil
	}
	var wrapped struct {
		Auths []hostAuthRow `json:"auths"`
		Items []hostAuthRow `json:"items"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, fmt.Errorf("đọc danh sách credential máy chủ trả về: %w", err)
	}
	if len(wrapped.Auths) > 0 {
		return convert(wrapped.Auths), nil
	}
	return convert(wrapped.Items), nil
}

type hostAuthRow struct {
	ID       string `json:"ID"`
	Provider string `json:"Provider"`
	Type     string `json:"Type"`
	Label    string `json:"Label"`
	Status   string `json:"Status"`
	Disabled bool   `json:"Disabled"`
}

func convert(rows []hostAuthRow) []catalog.HostAuth {
	out := make([]catalog.HostAuth, 0, len(rows))
	for _, r := range rows {
		out = append(out, catalog.HostAuth{
			ID: r.ID, Provider: r.Provider, Kind: r.Type,
			Label: r.Label, Status: r.Status, Disabled: r.Disabled,
		})
	}
	return out
}
