package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
)

// setupRoutes là các tuyến về chỗ đặt tệp: config.yaml của CPA và tệp dữ liệu.
func setupRoutes(app *App) []Route {
	return []Route{
		{"GET", "/setup/paths", bind(app, setupPaths), ""},
		{"POST", "/setup/cpa-config/check", bind(app, setupCPAConfigCheck), ""},
		{"POST", "/setup/cpa-config", bind(app, setupCPAConfigSave), "setup.cpa_config"},
	}
}

// setupPaths tìm lại config.yaml rồi mới trả lời: tệp có thể vừa được tạo,
// hay người vận hành vừa sửa cấu hình plugin, và trang quản trị phải nói đúng
// điều đang xảy ra chứ không phải điều đúng lúc khởi động.
func setupPaths(a *App, c *Ctx) (any, error) {
	return setupState(a), nil
}

func setupState(a *App) map[string]any {
	var db *sql.DB
	if a.DB != nil {
		db = a.DB.SQL()
	}
	return map[string]any{
		"cpa_config": hostpath.Refresh(db),
		"db": map[string]string{
			"path":    a.DBPath,
			"source":  a.DBSource,
			"warning": a.DBWarning,
		},
	}
}

// setupCPAConfigCheck kiểm một đường dẫn mà KHÔNG lưu, cho nút Kiểm tra.
func setupCPAConfigCheck(a *App, c *Ctx) (any, error) {
	path, errPath := c.Require("path")
	if errPath != nil {
		return nil, errPath
	}
	port, errCheck := hostpath.Check(path)
	if errCheck != nil {
		return map[string]any{"ok": false, "reason": errCheck.Error()}, nil
	}
	return map[string]any{"ok": true, "port": port}, nil
}

// setupCPAConfigSave lưu đường dẫn nhập tay, hoặc xoá nó để về tự tìm khi
// path rỗng. Đường dẫn hỏng bị từ chối TRƯỚC khi lưu: một đường dẫn sai nằm
// trong bảng cài đặt sẽ không làm gì (Resolve bỏ qua nó) nhưng trang quản trị
// sẽ hiện nó như thể người vận hành đã chọn.
func setupCPAConfigSave(a *App, c *Ctx) (any, error) {
	if a.DB == nil {
		return nil, fmt.Errorf("%w: cơ sở dữ liệu chưa mở", errUnavailable)
	}
	path := c.Str("path")
	if path != "" {
		if _, errCheck := hostpath.Check(path); errCheck != nil {
			return nil, fmt.Errorf("%w: %v", errBadRequest, errCheck)
		}
	}
	var old sql.NullString
	if errOld := a.DB.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, hostpath.SettingKey).
		Scan(&old); errOld != nil && !errors.Is(errOld, sql.ErrNoRows) {
		return nil, fmt.Errorf("đọc đường dẫn cũ: %w", errOld)
	}
	if path == "" {
		if _, errDel := a.DB.SQL().Exec(`DELETE FROM settings WHERE key = ?`, hostpath.SettingKey); errDel != nil {
			return nil, fmt.Errorf("xoá đường dẫn nhập tay: %w", errDel)
		}
		c.auditDetail = "về tự tìm, bỏ " + old.String
	} else {
		if _, errSet := a.DB.SQL().Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, hostpath.SettingKey, path); errSet != nil {
			return nil, fmt.Errorf("lưu đường dẫn: %w", errSet)
		}
		c.auditDetail = old.String + " → " + path
	}
	state := setupState(a)
	// Danh mục credential và model đọc từ chính tệp này: làm tươi ngay để
	// trang Credential không phải chờ lượt kế. Chạy nền vì nó gọi cổng máy chủ.
	if a.Sync != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, errSync := a.Sync(ctx, true); errSync != nil {
				log.Printf("[mkp] làm tươi danh mục sau khi đổi đường dẫn config: %v", errSync)
			}
		}()
	}
	return state, nil
}
