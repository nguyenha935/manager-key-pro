package keys

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// KiemKhoa giải một key đã lưu rồi băm lại bản rõ và so với key_hash.
// Nếu bảng keys chưa có hàng nào, kiểm tiếp bản mã ở ba bảng nguồn riêng
// (embed_providers, systemone_sources, rerank_providers) bằng DecryptKey để
// bắt ca sai encryption_key ngay cả khi hệ thống chỉ mới khai nguồn API bổ sung.
//
// Không có bản mã nào thì không có gì để kiểm, và đó không phải lỗi.
func KiemKhoa(db *store.DB, secret []byte) error {
	var hash string
	var cipher, nonce []byte
	row := db.SQL().QueryRow(
		`SELECT key_hash, key_cipher, key_nonce FROM keys ORDER BY created_at LIMIT 1`)
	if err := row.Scan(&hash, &cipher, &nonce); err == nil {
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
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("đọc key để kiểm khoá mã hoá: %w", err)
	}

	// Không có key khách nào: kiểm bản mã khoá nguồn của các đường API bổ sung.
	// Các bảng này không có cột key_hash; AES-256-GCM đã tự xác thực tính toàn vẹn.
	for _, tbl := range []string{"extra_source_keys", "embed_providers", "systemone_sources", "rerank_providers"} {
		var c, n []byte
		err := db.SQL().QueryRow(
			`SELECT key_cipher, key_nonce FROM `+tbl+` WHERE key_cipher IS NOT NULL AND length(key_cipher) > 0 ORDER BY id LIMIT 1`,
		).Scan(&c, &n)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("đọc %s để kiểm khoá mã hoá: %w", tbl, err)
		}
		if _, errDecrypt := crypto.DecryptKey(c, n, secret); errDecrypt != nil {
			return errors.New("khoá mã hoá không giải được khoá nguồn đã lưu")
		}
		return nil
	}
	return nil
}
