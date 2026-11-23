package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChuyenKhoaMaLaiCaKhoaNguonSystemOne canh bảng thứ ba giữ bản mã bằng
// cùng khoá: khoá riêng của nguồn System One. Nguồn mượn khoá của CPA không có
// bản mã nào để chuyển.
func TestChuyenKhoaMaLaiCaKhoaNguonSystemOne(t *testing.T) {
	đường := filepath.Join(t.TempDir(), "mkp.db")
	t.Setenv("MKP_TEST_CU", strings.Repeat("11", 32))
	t.Setenv("MKP_TEST_MOI", strings.Repeat("22", 32))
	cũ, _ := crypto.ParseSecret(strings.Repeat("11", 32))
	mới, _ := crypto.ParseSecret(strings.Repeat("22", 32))

	db, err := store.Open(đường)
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	cipher, nonce, err := crypto.EncryptKey("khoa-rieng-opencode", cũ)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO systemone_sources (id, name, base_url, key_from, key_cipher, key_nonce, key_last4,
			models, created_at, updated_at)
		VALUES ('mkp-systemone:a', 'khoá riêng', 'https://x/v1', '', ?, ?, 'code', '[]', 1, 1),
		       ('mkp-systemone:b', 'mượn CPA', 'https://x/v1', 'openai-compatibility:OpenCode:abc', NULL, NULL, '', '[]', 1, 1)`,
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
		`SELECT key_cipher, key_nonce FROM systemone_sources WHERE id = 'mkp-systemone:a'`).Scan(&c2, &n2); err != nil {
		t.Fatal(err)
	}
	if rõ, err := crypto.DecryptKey(c2, n2, mới); err != nil || rõ != "khoa-rieng-opencode" {
		t.Errorf("khoá mới giải khoá nguồn ra %d ký tự, lỗi %v", len(rõ), err)
	}
	if _, err := crypto.DecryptKey(c2, n2, cũ); err == nil {
		t.Error("khoá CŨ vẫn giải được khoá nguồn sau khi chuyển")
	}
	var trống []byte
	if err := db2.SQL().QueryRow(
		`SELECT key_cipher FROM systemone_sources WHERE id = 'mkp-systemone:b'`).Scan(&trống); err != nil || len(trống) != 0 {
		t.Errorf("nguồn mượn khoá CPA bị ghi bản mã: %v %d", err, len(trống))
	}
}
