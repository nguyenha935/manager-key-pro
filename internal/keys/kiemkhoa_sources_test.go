package keys

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestKiemKhoaKhiBangKeysRongNhungCoNguonRerank(t *testing.T) {
	good, _ := crypto.ParseSecret("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	bad, _ := crypto.ParseSecret("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210")

	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if err := KiemKhoa(db, good); err != nil {
		t.Fatalf("DB trống không được báo lỗi: %v", err)
	}
	c, n, err := crypto.EncryptKey("secret-rerank-key", good)
	if err != nil {
		t.Fatal(err)
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO rerank_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4, created_at, updated_at)
		VALUES ('mkp-rerank:1', 'Cohere', 'cohere', 'https://api.cohere.com', ?, ?, 'key', ?, ?)`,
		c, n, now, now); err != nil {
		t.Fatal(err)
	}
	if err := KiemKhoa(db, good); err != nil {
		t.Fatalf("đúng secret phải qua KiemKhoa: %v", err)
	}
	if err := KiemKhoa(db, bad); err == nil {
		t.Fatalf("sai secret phải báo lỗi khi rerank_providers có bản mã")
	}
}

func TestKiemKhoaKhiBangKeysRongNhungCoExtraSourceKeys(t *testing.T) {
	good, _ := crypto.ParseSecret("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	bad, _ := crypto.ParseSecret("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210")

	db, err := store.Open(filepath.Join(t.TempDir(), "mkp-extra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	c, n, err := crypto.EncryptKey("secret-extra-key", good)
	if err != nil {
		t.Fatal(err)
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_source_keys (id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
		VALUES ('mkp-live:1', 'mkp-live:1', 0, '', ?, ?, 'key', '', 0, ?, ?)`,
		c, n, now, now); err != nil {
		t.Fatal(err)
	}
	if err := KiemKhoa(db, good); err != nil {
		t.Fatalf("đúng secret phải qua KiemKhoa với extra_source_keys: %v", err)
	}
	if err := KiemKhoa(db, bad); err == nil {
		t.Fatalf("sai secret phải báo lỗi khi extra_source_keys có bản mã")
	}
}
