package api

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ÁpNgônNgữ đọc thứ tiếng chung của hệ lúc khởi động.
//
// Hệ đang chạy từ trước khi MKP có nhiều thứ tiếng thì giữ tiếng Việt như khách của nó đang
// thấy. Bản cài mới để ngỏ: trang quản trị ghi thứ tiếng của panel CPA vào ở lần mở đầu, còn
// trang người dùng theo ngôn ngữ máy của khách.
func ÁpNgônNgữ(db *store.DB) error {
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value)
		SELECT k, v FROM (
			SELECT ? AS k, ? AS v, 1 AS cu UNION ALL SELECT ?, 'true', 0)
		 WHERE cu = (EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM keys))
		   AND NOT EXISTS (SELECT 1 FROM settings WHERE key IN (?, ?))`,
		ngonngu.CàiĐặt, ngonngu.Việt, portal.CàiĐặtNgữTheoMáy,
		ngonngu.CàiĐặt, portal.CàiĐặtNgữTheoMáy); err != nil {
		return fmt.Errorf("chọn ngôn ngữ mặc định: %w", err)
	}
	ngữ, err := đọcNgônNgữ(db)
	if err != nil {
		return fmt.Errorf("đọc ngôn ngữ mặc định: %w", err)
	}
	ngonngu.Đặt(ngữ)
	return nil
}

func đọcNgônNgữ(db *store.DB) (string, error) {
	var ngữ string
	err := db.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, ngonngu.CàiĐặt).Scan(&ngữ)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return ngữ, err
}

// ngônNgữĐãChọn là thứ tiếng chung, trống khi hệ chưa có ai chọn. Đọc lỗi thì coi như đã
// chọn: trang chỉ dùng câu trống để ghi lựa chọn đầu tiên.
func ngônNgữĐãChọn(db *store.DB) string {
	if db != nil {
		if ngữ, err := đọcNgônNgữ(db); err == nil && ngữ == "" {
			return ""
		}
	}
	return ngonngu.Chung()
}

// tệpTrang là đường dẫn trang quản trị của một thứ tiếng. Menu của CPA mở index.html, và CPA
// chỉ phục vụ những đường dẫn đã khai nguyên văn nên mỗi thứ tiếng là một tệp.
func tệpTrang(ngữ string) string {
	if ngữ == ngonngu.Anh {
		return "/index.html"
	}
	return "/" + ngữ + ".html"
}

func ngônNgữCủaTệp(đường string) string {
	ngữ, _ := ngonngu.Nhận(strings.TrimSuffix(strings.TrimPrefix(đường, "/"), ".html"))
	return ngonngu.ChuẩnHoá(ngữ)
}
