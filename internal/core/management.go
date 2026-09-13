package core

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// management nối bảng tuyến quản trị vào vòng đời plugin.
//
// Bảng tuyến không tự nói chuyện được với máy chủ và không tự đếm được request
// đang chạy, nên hai việc đó đi vào từ đây dưới dạng hàm. Nhờ vậy bảng tuyến
// kiểm thử được mà không cần dựng cả plugin.
type management struct{ app *api.App }

// Registration khai các tuyến với máy chủ.
func (m management) Registration() ([]byte, error) { return api.Registration() }

// managementCall là thân máy chủ gửi khi có người gọi một tuyến quản trị.
type managementCall struct {
	Method string `json:"Method"`
	Path   string `json:"Path"`
	Body   []byte `json:"Body"`
}

// Handle điều phối một lời gọi.
func (m management) Handle(payload []byte) ([]byte, error) {
	var call managementCall
	if err := json.Unmarshal(payload, &call); err != nil {
		return api.Err("bad_request", "không đọc được yêu cầu"), nil
	}
	raw, err := m.app.Dispatch(call.Method, call.Path, call.Body)
	if err != nil {
		return nil, fmt.Errorf("điều phối %s %s: %w", call.Method, call.Path, err)
	}
	return raw, nil
}

// AttachManagement gắn bảng tuyến quản trị vào App.
//
// Gọi sau khi App đã khởi động, vì bảng tuyến cần kết nối cơ sở dữ liệu.
func AttachManagement(a *App) {
	if a == nil || a.DB == nil {
		return
	}
	a.Mgmt = management{app: &api.App{
		DB:        a.DB,
		Secret:    a.Secret,
		StartedAt: a.Started,
		InFlight: func() int {
			if a.Engine == nil {
				return 0
			}
			return a.Engine.InFlight()
		},
		Sync: func(ctx context.Context, force bool) (catalog.Report, error) {
			return catalog.Refresh(ctx, a.DB, catalog.Config{
				HostConfigPath: a.Cfg.CPAConfigPath,
				FetchHostAuths: a.HostAuths,
			}, force)
		},
	}}
}
