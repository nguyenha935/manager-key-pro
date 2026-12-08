package store

import (
	"path/filepath"
	"sort"
	"testing"
)

// TestOwnServedModels_LocNguonTat_Excluded_VaPrefix canh ba lỗi ở OwnServedModels:
// nguồn đã tắt (disabled=1) còn hàng trong extra_targets không được lọt ra,
// mẫu excluded khớp cả tên gốc lẫn tên hiển thị (kể cả ký tự '*' qua '/'),
// và model trong extra_targets bị tắt/lỗi không được rò ra dạng <prefix>/<model>.
func TestOwnServedModels_LocNguonTat_Excluded_VaPrefix(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := Now()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.SQL().Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	// Nguồn 1 đã TẮT nhưng vẫn còn hàng enabled=1, state='ok' trong extra_targets.
	exec(`INSERT INTO extra_sources (id, kind, provider, name, dialect, base_url, prefix, models, excluded, borrow_refs, disabled, created_at, updated_at)
		VALUES ('mkp-embed:s1','embed','mkp-embed-s1','OffSrc','openai','https://api.voyageai.com/v1','','[{"name":"voyage-off","alias":""}]','[]','[]',1,?,?)`, now, now)
	exec(`INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, seen_at)
		VALUES ('embed','mkp-embed:s1','voyage-off','voyage-off','mkp-embed-s1','openai','own','ok',1,?)`, now)

	// Nguồn 2 đang BẬT, có prefix='cf' và excluded=['@cf/baai/bge-small*','secret-*'].
	modelsJSON := `[
		{"name":"@cf/baai/bge-m3","alias":"bge-m3"},
		{"name":"@cf/baai/bge-off","alias":"bge-off"},
		{"name":"@cf/baai/bge-fail","alias":"bge-fail"},
		{"name":"@cf/baai/bge-small-en-v1.5","alias":"bge-small"},
		{"name":"secret-embed","alias":""},
		{"name":"pre-scan-ok","alias":""}
	]`
	exec(`INSERT INTO extra_sources (id, kind, provider, name, dialect, base_url, prefix, models, excluded, borrow_refs, disabled, created_at, updated_at)
		VALUES ('mkp-embed:s2','embed','mkp-embed-s2','CF','openai','https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1','cf',?,'["@cf/baai/bge-small*","secret-*"]','[]',0,?,?)`, modelsJSON, now, now)

	// bge-m3 đang bật + ok -> phải ra cả bge-m3 và cf/bge-m3.
	exec(`INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, seen_at)
		VALUES ('embed','mkp-embed:s2','bge-m3','@cf/baai/bge-m3','mkp-embed-s2','openai','own','ok',1,?)`, now)
	// bge-off bị tắt (enabled=0) -> không được ra bge-off lẫn cf/bge-off.
	exec(`INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, seen_at)
		VALUES ('embed','mkp-embed:s2','bge-off','@cf/baai/bge-off','mkp-embed-s2','openai','own','ok',0,?)`, now)
	// bge-fail bị lỗi (state='failed') -> không được ra bge-fail lẫn cf/bge-fail.
	exec(`INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, seen_at)
		VALUES ('embed','mkp-embed:s2','bge-fail','@cf/baai/bge-fail','mkp-embed-s2','openai','own','failed',1,?)`, now)
	// bge-small bị excluded theo tên upstream '@cf/baai/bge-small*' -> không được ra.
	exec(`INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, seen_at)
		VALUES ('embed','mkp-embed:s2','bge-small','@cf/baai/bge-small-en-v1.5','mkp-embed-s2','openai','own','ok',1,?)`, now)

	got, err := OwnServedModels(db)
	if err != nil {
		t.Fatalf("OwnServedModels: %v", err)
	}
	names := make([]string, 0, len(got))
	for _, m := range got {
		names = append(names, m.Model)
	}
	sort.Strings(names)
	want := []string{"bge-m3", "cf/bge-m3", "cf/pre-scan-ok", "pre-scan-ok"}
	if len(names) != len(want) {
		t.Fatalf("OwnServedModels = %v, muốn %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("OwnServedModels = %v, muốn %v", names, want)
		}
	}
}
