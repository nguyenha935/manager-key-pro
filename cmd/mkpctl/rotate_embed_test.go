package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChuyenKhoaMaLaiCaKhoaNguonEmbedding canh bảng thứ hai giữ bản mã bằng
// cùng khoá. Thiếu nó trong lệnh chuyển khoá thì sau lần xoay kế tiếp, khoá
// nhà cung cấp của nguồn riêng không giải được nữa, và không ai biết cho tới
// khi nguồn ấy thôi chạy. Nguồn không có khoá thì không có gì để chuyển.
func TestChuyenKhoaMaLaiCaKhoaNguonEmbedding(t *testing.T) {
	đường := filepath.Join(t.TempDir(), "mkp.db")
	t.Setenv("MKP_TEST_CU", strings.Repeat("11", 32))
	t.Setenv("MKP_TEST_MOI", strings.Repeat("22", 32))
	cũ, _ := crypto.ParseSecret(strings.Repeat("11", 32))
	mới, _ := crypto.ParseSecret(strings.Repeat("22", 32))

	db, err := store.Open(đường)
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	cipher, nonce, err := crypto.EncryptKey("khoa-nha-cung-cap", cũ)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO embed_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4,
			models, created_at, updated_at)
		VALUES ('mkp-embed:a', 'có khoá', 'openai', 'https://x/v1', ?, ?, 'ung', '[]', 1, 1),
		       ('mkp-embed:b', 'không khoá', 'openai', 'http://127.0.0.1:11434/v1', NULL, NULL, '', '[]', 1, 1)`,
		cipher, nonce); err != nil {
		t.Fatalf("dựng nguồn: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_CU",
		"--new-secret-env", "MKP_TEST_MOI"}); err != nil {
		t.Fatalf("chuyển khoá: %v", err)
	}

	db2, err := store.Open(đường)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	var c2, n2 []byte
	if err := db2.SQL().QueryRow(
		`SELECT key_cipher, key_nonce FROM embed_providers WHERE id = 'mkp-embed:a'`).Scan(&c2, &n2); err != nil {
		t.Fatal(err)
	}
	if rõ, err := crypto.DecryptKey(c2, n2, mới); err != nil || rõ != "khoa-nha-cung-cap" {
		t.Errorf("khoá mới giải khoá nguồn ra %d ký tự, lỗi %v", len(rõ), err)
	}
	if _, err := crypto.DecryptKey(c2, n2, cũ); err == nil {
		t.Error("khoá CŨ vẫn giải được khoá nguồn sau khi chuyển")
	}
	var trống []byte
	if err := db2.SQL().QueryRow(
		`SELECT key_cipher FROM embed_providers WHERE id = 'mkp-embed:b'`).Scan(&trống); err != nil || len(trống) != 0 {
		t.Errorf("nguồn không khoá bị ghi bản mã: %v %d", err, len(trống))
	}
}
