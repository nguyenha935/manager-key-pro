package api

import (
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/ui"
)

// ------------------------------------------------------------------- ảnh nền

// uiBackgroundGet trả danh sách bộ nền dựng sẵn và bộ đang dùng.
//
// Nó KHÔNG trả ảnh: ảnh đi qua tuyến phục vụ tệp bên dưới, vì một ảnh gói trong
// JSON là ảnh không đệm được và phải giải mã lại ở mỗi lần mở màn hình.
func uiBackgroundGet(a *App, c *Ctx) (any, error) {
	values, errRead := readSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	name := values[ui.SettingBackground]
	if !ui.Known(name) {
		name = ui.DefaultBackground
	}
	version := ui.BackgroundVersion(a.DB)
	return map[string]any{
		"presets":    ui.Presets(),
		"current":    name,
		"has_upload": version > 0,
		"version":    version,
		"max_bytes":  ui.MaxBytes,
	}, nil
}

// uiBackgroundSet đặt bộ nền, và tải ảnh lên trong CÙNG một lời gọi khi có ảnh.
//
// Một lời gọi chứ không hai: tải ảnh xong rồi mới chọn là hai bước, và một lần
// hỏng giữa chừng để lại một cài đặt trỏ vào ảnh chưa có.
func uiBackgroundSet(a *App, c *Ctx) (any, error) {
	var in struct {
		Preset string `json:"preset"`
		Data   string `json:"data"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if !ui.Known(in.Preset) {
		return nil, fmt.Errorf("%w: không có bộ nền %q", errBadRequest, in.Preset)
	}
	if in.Data != "" {
		raw, errDecode := base64.StdEncoding.DecodeString(in.Data)
		if errDecode != nil {
			return nil, fmt.Errorf("%w: ảnh nền không đọc được: %v", errBadRequest, errDecode)
		}
		if _, errSave := ui.SaveBackground(a.DB, raw); errSave != nil {
			return nil, fmt.Errorf("%w: %v", errBadRequest, errSave)
		}
	}
	if in.Preset == ui.BackgroundUpload && ui.BackgroundVersion(a.DB) == 0 {
		return nil, fmt.Errorf("%w: chưa có ảnh nào được tải lên", errBadRequest)
	}
	if _, errExec := a.DB.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		ui.SettingBackground, in.Preset); errExec != nil {
		return nil, fmt.Errorf("ghi bộ nền: %w", errExec)
	}
	return uiBackgroundGet(a, c)
}

// uiBackgroundDelete bỏ ảnh đã tải lên và đưa nền về bộ mặc định.
//
// Đưa về mặc định là bắt buộc chứ không phải lịch sự: bỏ ảnh mà để cài đặt vẫn
// trỏ vào "upload" thì cả hai trang mất nền mà không ai hiểu vì sao.
func uiBackgroundDelete(a *App, c *Ctx) (any, error) {
	removed, errDelete := ui.DeleteBackground(a.DB)
	if errDelete != nil {
		return nil, errDelete
	}
	if !removed {
		return nil, store.ErrNotFound
	}
	if _, errExec := a.DB.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		ui.SettingBackground, ui.DefaultBackground); errExec != nil {
		return nil, fmt.Errorf("đưa nền về mặc định: %w", errExec)
	}
	return uiBackgroundGet(a, c)
}

// uiBackgroundFile phục vụ chính tệp ảnh.
//
// Đệm lâu là an toàn vì địa chỉ mang số hiệu bản: tải ảnh mới lên thì số hiệu
// đổi, tức địa chỉ đổi, tức trình duyệt hỏi lại.
func uiBackgroundFile(a *App, c *Ctx) (any, error) {
	asset, found, errLoad := ui.LoadBackground(a.DB)
	if errLoad != nil {
		return nil, errLoad
	}
	if !found {
		return nil, store.ErrNotFound
	}
	return Response{
		Status:      http.StatusOK,
		ContentType: asset.ContentType,
		Body:        asset.Bytes,
		Headers:     map[string]string{"Cache-Control": "public, max-age=604800, immutable"},
	}, nil
}
