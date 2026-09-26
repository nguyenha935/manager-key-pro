package usage

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func newUsageDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedOutcome(t *testing.T, db *store.DB, id, outcome string, startedAt int64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
			started_at, finalized_at, outcome)
		VALUES (?, 'k1', 'u1', 'm', 'm', ?, ?, ?)`, id, startedAt, startedAt, outcome); err != nil {
		t.Fatal(err)
	}
}

// TestHangMoDungMocCuoiVaoCotCuoi: bộ lọc nhận cả hai đầu khoảng còn các cột là
// nửa mở, nên hàng có started_at bằng đúng mốc cuối từng rơi vào một cột không
// tồn tại. Nó có trong tổng của bảng mà mất khỏi biểu đồ; phép kiểm tổng cột
// bằng tổng bảng đỏ 13 trên 40 lần trên máy nhanh.
func TestHangMoDungMocCuoiVaoCotCuoi(t *testing.T) {
	db := newUsageDB(t)
	rng := Range{Hours: 24, BucketM: 60}
	from, bucketMs := int64(1_000_000_000), rng.BucketM*MinuteMs
	to := from + rng.Hours*3600_000
	seedOutcome(t, db, "dau", "ok", from)
	seedOutcome(t, db, "cuoi", "ok", to)

	out, err := Buckets(db, "started_at >= ? AND started_at <= ?", []any{from, to}, from, bucketMs, rng)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 24 || out[0].Requests != 1 || out[23].Requests != 1 {
		t.Fatalf("cột đầu %d, cột cuối %d (có %d cột), muốn mỗi cột 1", out[0].Requests, out[23].Requests, len(out))
	}
}

// TestDemBaTrangThai: biểu đồ và bảng đếm stream canceled riêng, không lẫn vào
// thất bại hay thành công.
func TestDemBaTrangThai(t *testing.T) {
	db := newUsageDB(t)
	rng := Range{Hours: 1, BucketM: 5}
	from := int64(1_000_000_000)
	for i, o := range []string{"ok", "ok", "canceled", "failed", "canceled"} {
		seedOutcome(t, db, fmt.Sprint("r", i), o, from+int64(i)*1000)
	}
	cond, args := "started_at >= ? AND started_at <= ?", []any{from, from + 3600_000}
	out, err := Buckets(db, cond, args, from, rng.BucketM*MinuteMs, rng)
	if err != nil {
		t.Fatal(err)
	}
	if b := out[0]; b.Requests != 5 || b.Canceled != 2 || b.Failed != 1 {
		t.Fatalf("cột đầu %+v, muốn 5 request, 2 stream canceled, 1 lỗi", b)
	}
	_, tot, err := GroupRows(db, groups["model"].Expr, "model", cond, args)
	if err != nil {
		t.Fatal(err)
	}
	if tot.Requests != 5 || tot.Canceled != 2 || tot.Failed != 1 {
		t.Fatalf("tổng %+v, muốn 5 request, 2 stream canceled, 1 lỗi", tot)
	}
}
