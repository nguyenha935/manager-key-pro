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

// TestChuyenKhoaDongThoiExtraSourceKeysVaBangCu canh quy tắc 4C: rotate-secret
// phải mã lại ĐỒNG THỜI cả extra_source_keys lẫn các bảng cũ trong một giao dịch.
func TestChuyenKhoaDongThoiExtraSourceKeysVaBangCu(t *testing.T) {
	đường := filepath.Join(t.TempDir(), "mkp-both.db")
	t.Setenv("MKP_TEST_CU", strings.Repeat("33", 32))
	t.Setenv("MKP_TEST_MOI", strings.Repeat("44", 32))
	cũ, _ := crypto.ParseSecret(strings.Repeat("33", 32))
	mới, _ := crypto.ParseSecret(strings.Repeat("44", 32))

	db, err := store.Open(đường)
	if err != nil {
		t.Fatal(err)
	}
	c1, n1, err := crypto.EncryptKey("khoa-extra-moi", cũ)
	if err != nil {
		t.Fatal(err)
	}
	c2, n2, err := crypto.EncryptKey("khoa-embed-cu", cũ)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_source_keys (id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
		VALUES ('mkp-embed:e1', 'mkp-embed:e1', 0, '', ?, ?, 'moi', '', 0, 1, 1)`, c1, n1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO embed_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4, models, created_at, updated_at)
		VALUES ('mkp-embed:e1', 'E1', 'openai', 'https://x/v1', ?, ?, '-cu', '[]', 1, 1)`, c2, n2); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_CU", "--new-secret-env", "MKP_TEST_MOI"}); err != nil {
		t.Fatalf("rotateSecret: %v", err)
	}

	db2, err := store.Open(đường)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	var rc1, rn1, rc2, rn2 []byte
	if err := db2.SQL().QueryRow(`SELECT key_cipher, key_nonce FROM extra_source_keys WHERE id = 'mkp-embed:e1'`).Scan(&rc1, &rn1); err != nil {
		t.Fatal(err)
	}
	if got, err := crypto.DecryptKey(rc1, rn1, mới); err != nil || got != "khoa-extra-moi" {
		t.Fatalf("extra_source_keys không giải được bằng khoá mới: %v", err)
	}
	if _, err := crypto.DecryptKey(rc1, rn1, cũ); err == nil {
		t.Fatal("extra_source_keys vẫn giải được bằng khoá cũ")
	}
	if err := db2.SQL().QueryRow(`SELECT key_cipher, key_nonce FROM embed_providers WHERE id = 'mkp-embed:e1'`).Scan(&rc2, &rn2); err != nil {
		t.Fatal(err)
	}
	if got, err := crypto.DecryptKey(rc2, rn2, mới); err != nil || got != "khoa-embed-cu" {
		t.Fatalf("embed_providers không giải được bằng khoá mới: %v", err)
	}
}
