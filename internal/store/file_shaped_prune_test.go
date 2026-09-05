package store

import (
	"path/filepath"
	"testing"
)

// Vế dọn chạy SAU khi đọc thư mục, nên trong lúc nó chạy thì host sync và
// scheduler.pick vẫn đang ghi catalog song song (app.go gọi cả ba trong goroutine
// riêng). Một hàng vừa được ghi bởi luồng khác KHÔNG được xoá chỉ vì lượt quét
// thư mục này không thấy nó — điều kiện `last_seen < since` là thứ chặn đúng cửa
// đó: since lấy TRƯỚC khi quét, nên mọi hàng mới hơn nó là hàng có người xác nhận.
func TestFileShapedPruneSparesRowWrittenAfterScanStarted(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "fileshape.db"))

	const scanned = "codex-scanned@b.com.json"
	const concurrent = "codex-concurrent@b.com.json"
	const old = "codex-old@b.com.json"

	// `old` có last_seen cũ hơn mốc; hai hàng kia mới hơn.
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, source, status, first_seen, last_seen)
		VALUES (?, 'codex', 'config', 'active', 1, 1000)`, old); errExec != nil {
		t.Fatal(errExec)
	}
	since := int64(2000)
	for _, id := range []string{scanned, concurrent} {
		if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
			(id, provider, source, status, first_seen, last_seen)
			VALUES (?, 'codex', 'scheduler', 'active', 1, 3000)`, id); errExec != nil {
			t.Fatal(errExec)
		}
	}

	// Lượt quét chỉ thấy `scanned`.
	removed, stale, errPrune := db.UpstreamAccounts().DeleteFileShapedNotIn(
		map[string]bool{scanned: true}, since)
	if errPrune != nil {
		t.Fatalf("prune: %v", errPrune)
	}
	if removed != 1 || len(stale) != 1 || stale[0] != old {
		t.Fatalf("chi duoc xoa %s, thuc te removed=%d stale=%v", old, removed, stale)
	}

	rows, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatal(errList)
	}
	left := map[string]bool{}
	for _, acc := range rows {
		left[acc.ID] = true
	}
	if !left[concurrent] {
		t.Error("hang do luong khac ghi trong luc quet da bi xoa")
	}
	if !left[scanned] {
		t.Error("hang vua quet thay bi xoa")
	}
	if left[old] {
		t.Error("hang cu khong con file phai bi xoa")
	}
}

// keep RỖNG = quét thất bại hoặc thư mục trống. Không phải bằng chứng để dọn.
func TestFileShapedPruneEmptyKeepDeletesNothing(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "fileshape2.db"))
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, source, status, first_seen, last_seen)
		VALUES ('codex-keep@b.com.json', 'codex', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatal(errExec)
	}
	removed, _, errPrune := db.UpstreamAccounts().DeleteFileShapedNotIn(nil, 9999)
	if errPrune != nil {
		t.Fatalf("prune: %v", errPrune)
	}
	if removed != 0 {
		t.Errorf("keep rong ma van xoa %d hang", removed)
	}
}
