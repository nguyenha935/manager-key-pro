package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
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
//
// Query đi RIÊNG, không nằm trong Path. Bỏ sót trường đó thì mọi tuyến mang mã
// định danh trên chuỗi truy vấn đều mất tham số và trả về "thiếu id": lộ key,
// sổ cái của một người dùng, chuỗi lượt gọi của một request. Bản trước đọc
// tham số thẳng từ trường này, nên phép so khớp đường dẫn tuyệt đối của nó vẫn
// chạy được trên máy thật.
type managementCall struct {
	Method string              `json:"Method"`
	Path   string              `json:"Path"`
	Query  map[string][]string `json:"Query"`
	Body   []byte              `json:"Body"`
}

// Handle điều phối một lời gọi.
func (m management) Handle(payload []byte) ([]byte, error) {
	var call managementCall
	if err := json.Unmarshal(payload, &call); err != nil {
		return api.Err("bad_request", "không đọc được yêu cầu"), nil
	}
	// Ghép chuỗi truy vấn trở lại vào đường dẫn: bảng tuyến nhận một đường dẫn
	// duy nhất và tự tách, nên nó chỉ cần biết một hình dạng.
	path := call.Path
	if len(call.Query) > 0 {
		path += "?" + url.Values(call.Query).Encode()
	}
	raw, err := m.app.Dispatch(call.Method, path, call.Body)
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
		DB:          a.DB,
		Secret:      a.Secret,
		SecretFault: a.SecretFault,
		PortalFault: a.PortalFault,
		DBPath:      a.DBLocation.Path,
		DBSource:    a.DBLocation.Source,
		DBWarning:   a.DBLocation.Warning,
		StartedAt:   a.Started,
		InFlight: func() int {
			if a.Engine == nil {
				return 0
			}
			return a.Engine.InFlight()
		},
		Sync: func(ctx context.Context, force bool) (catalog.Report, error) {
			report, err := catalog.Refresh(ctx, a.DB, catalog.Config{
				HostConfigPath: hostpath.Path(),
				FetchHostAuths: a.HostAuths,
			}, force)
			if err == nil {
				a.priceSyncIfNewModels(report)
				a.syncExtras()
			}
			return report, err
		},
		ProbeQuota: a.ProbeQuotaNow,
		Embed:      a.Embed,
		Live:       a.Live,
		SystemOne:  a.SystemOne,
		Rerank:     a.Rerank,
		Combo:      a.Combo,
		Router:     a.comboRouter,
	}}
}
