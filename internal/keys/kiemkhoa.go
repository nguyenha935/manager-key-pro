package keys

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// KiemKhoa giải một key đã lưu rồi băm lại bản rõ và so với key_hash.
//
// Nó bắt ca mà ParseSecret KHÔNG thấy được: một encryption_key đọc được, đúng
// 32 byte, nhưng không phải khoá đã bọc dữ liệu. Ca ấy đã xảy ra thật ngày
// 2026-09-19: một lượt xoay khoá ghi sai giá trị vào cấu hình, plugin khởi
// động bình thường, và hai tuyến tạo key với lộ lại key lặng lẽ hỏng. Phép
// gác theo độ dài không bắt được, vì độ dài vẫn đúng.
//
// Không có key nào thì không có gì để kiểm, và đó không phải lỗi.
func KiemKhoa(db *store.DB, secret []byte) error {
	var hash string
	var cipher, nonce []byte
	row := db.SQL().QueryRow(
		`SELECT key_hash, key_cipher, key_nonce FROM keys ORDER BY created_at LIMIT 1`)
	if err := row.Scan(&hash, &cipher, &nonce); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("đọc key để kiểm khoá mã hoá: %w", err)
	}
	// KHÔNG đưa bản rõ hay khoá vào thông điệp lỗi: thông điệp này đi vào
	// journal và đi ra /health.
	plaintext, errDecrypt := crypto.DecryptKey(cipher, nonce, secret)
	if errDecrypt != nil {
		return errors.New("khoá mã hoá không giải được key đã lưu")
	}
	if crypto.HashKey(plaintext) != hash {
		return errors.New("khoá mã hoá giải ra bản rõ không khớp key_hash")
	}
	return nil
}
