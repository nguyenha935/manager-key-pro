package api

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ÁpNgônNgữ đọc thứ tiếng chung của hệ lúc khởi động.
//
// Tệp dữ liệu chưa từng chọn thì chọn một lần rồi ghi lại: hệ đang chạy từ trước khi MKP có
// tiếng Anh giữ tiếng Việt như khách của nó đang thấy, bản cài mới dùng tiếng Anh.
func ÁpNgônNgữ(db *store.DB) error {
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value)
		SELECT ?, CASE WHEN EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM keys) THEN ? ELSE ? END
		 WHERE NOT EXISTS (SELECT 1 FROM settings WHERE key = ?)`,
		ngonngu.CàiĐặt, ngonngu.Việt, ngonngu.Anh, ngonngu.CàiĐặt); err != nil {
		return fmt.Errorf("chọn ngôn ngữ mặc định: %w", err)
	}
	var ngữ string
	if err := db.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, ngonngu.CàiĐặt).Scan(&ngữ); err != nil {
		return fmt.Errorf("đọc ngôn ngữ mặc định: %w", err)
	}
	ngonngu.Đặt(ngữ)
	return nil
}
