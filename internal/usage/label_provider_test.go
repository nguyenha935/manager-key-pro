package usage

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestLabelProviderOwnVaGone(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_sources (id, kind, provider, name, base_url, created_at, updated_at)
		VALUES ('mkp-systemone:b2b2b2b2b2b2', 'systemone', 'mkp-systemone-b2b2b2b2b2b2', 'Jev', 'https://jev.example', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES ('mkp-systemone:b3b3b3b3b3b3', '', 'mkp-systemone-b3b3b3b3b3b3', 'mkp-systemone', 'OpenCode', '', 'gone', 0, '', 0, 0, 0, ?, ?, 0, 0)`, now, now); err != nil {
		t.Fatal(err)
	}
	l1, s1 := Label(db, "provider", "mkp-systemone-b2b2b2b2b2b2")
	if l1 != "Jev" || !strings.Contains(s1, "mkp-systemone") {
		t.Fatalf("Label(Jev) = (%q, %q)", l1, s1)
	}
	l2, s2 := Label(db, "provider", "mkp-systemone-b3b3b3b3b3b3")
	if l2 != "OpenCode" || !strings.Contains(s2, "đã gỡ") {
		t.Fatalf("Label(OpenCode gone) = (%q, %q)", l2, s2)
	}
	l3, s3 := Label(db, "provider", "gemini")
	if l3 != "gemini" || s3 != "" {
		t.Fatalf("Label(gemini) = (%q, %q)", l3, s3)
	}
}

func TestQA741LabelVirtualBorrowKey(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "usage-borrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_sources (id, kind, provider, name, base_url, created_at, updated_at)
		VALUES ('mkp-systemone:b2b2b2b2b2b2', 'systemone', 'mkp-systemone-b2b2b2b2b2b2', 'Jev', 'https://jev.example', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES ('mkp-systemone:b3b3b3b3b3b3', '', 'mkp-systemone-b3b3b3b3b3b3', 'mkp-systemone', 'OpenCode', '', 'gone', 0, '', 0, 0, 0, ?, ?, 0, 0)`, now, now); err != nil {
		t.Fatal(err)
	}

	l1, s1 := Label(db, "provider_key", "mkp-systemone:b2b2b2b2b2b2:bm-010203")
	if l1 != "Jev · khoá mượn" || !strings.Contains(s1, "mkp-systemone-b2b2b2b2b2b2") || !strings.Contains(s1, "https://jev.example") {
		t.Fatalf("QA-74-1: Label(provider_key live borrow) = (%q, %q)", l1, s1)
	}
	l2, s2 := Label(db, "provider_key", "mkp-systemone:b3b3b3b3b3b3:bm-aabbcc")
	if l2 != "OpenCode · khoá mượn" || !strings.Contains(s2, "đã gỡ") {
		t.Fatalf("QA-74-1: Label(provider_key gone borrow) = (%q, %q)", l2, s2)
	}
}
