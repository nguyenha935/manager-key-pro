package core

import (
	"database/sql"
	"errors"
	"strconv"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// settingString đọc một cài đặt. Thiếu hàng là chuyện bình thường, không phải
// lỗi: nó nghĩa là chưa ai đặt, và nơi gọi có giá trị mặc định của mình.
func settingString(db *store.DB, key string) string {
	var v string
	if err := db.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return ""
	}
	return v
}

func settingInt(db *store.DB, key string) int {
	n, err := strconv.Atoi(settingString(db, key))
	if err != nil {
		return 0
	}
	return n
}

// SetSetting ghi một cài đặt.
func SetSetting(db *store.DB, key, value string) error {
	_, err := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func isNotFound(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows)
}

// toCode quy một giá trị mã lỗi về kiểu của gói outcome.
//
// Các gói canh trả về outcome.Code sẵn; chuỗi thường chỉ xuất hiện ở vài chỗ
// gọi trong chính gói này.
func toCode(v any) outcome.Code {
	switch c := v.(type) {
	case outcome.Code:
		return c
	case string:
		return outcome.Code(c)
	}
	return ""
}
