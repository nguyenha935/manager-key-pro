package main

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestRotateSecretCaBangRerankProviders(t *testing.T) {
	oldHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	newHex := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	oldKey, err := crypto.ParseSecret(oldHex)
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := crypto.ParseSecret(newHex)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mkp.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cipher, nonce, err := crypto.EncryptKey("cohere-secret-key-999", oldKey)
	if err != nil {
		t.Fatal(err)
	}
	now := store.Now()
	// Một nguồn dùng khoá riêng + một nguồn mượn khoá (key_cipher = NULL).
	if _, err := db.SQL().Exec(`
		INSERT INTO rerank_providers (id, name, dialect, base_url, key_from, key_cipher, key_nonce, key_last4, created_at, updated_at)
		VALUES ('mkp-rerank:own', 'Cohere', 'cohere', 'https://api.cohere.com', '', ?, ?, '-999', ?, ?),
		       ('mkp-rerank:borrow', 'Voyage', 'voyage', 'https://api.voyageai.com/v1', 'mkp-embed:e1', NULL, NULL, '', ?, ?)`,
		cipher, nonce, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	t.Setenv("TEST_OLD_SECRET", oldHex)
	t.Setenv("TEST_NEW_SECRET", newHex)
	if err := rotateSecret([]string{"-db", path, "-old-secret-env", "TEST_OLD_SECRET", "-new-secret-env", "TEST_NEW_SECRET"}); err != nil {
		t.Fatalf("rotateSecret: %v", err)
	}

	db2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	var c2, n2 []byte
	if err := db2.SQL().QueryRow(`SELECT key_cipher, key_nonce FROM rerank_providers WHERE id = 'mkp-rerank:own'`).Scan(&c2, &n2); err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.DecryptKey(c2, n2, newKey)
	if err != nil || plain != "cohere-secret-key-999" {
		t.Fatalf("giải mã bằng khoá mới = (%q, %v)", plain, err)
	}
	var cBorrow []byte
	if err := db2.SQL().QueryRow(`SELECT key_cipher FROM rerank_providers WHERE id = 'mkp-rerank:borrow'`).Scan(&cBorrow); err != nil || len(cBorrow) != 0 {
		t.Fatalf("nguồn mượn khoá bị đổi cipher: %v, %v", cBorrow, err)
	}
}
