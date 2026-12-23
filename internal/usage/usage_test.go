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

// TestTongDemCaNhomNgoaiBang: bảng chỉ hiện 200 nhóm đầu, còn tổng cạnh nó là của mọi nhóm,
// như biểu đồ. Tổng thiếu thì phần trăm của từng hàng cũng sai theo.
func TestTongDemCaNhomNgoaiBang(t *testing.T) {
	db := newUsageDB(t)
	from := int64(1_000_000_000)
	kếtCục := []string{"ok", "failed", "canceled"}
	for i := range 230 {
		id := fmt.Sprint("r", i)
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
				started_at, finalized_at, outcome, selected_auth_id)
			VALUES (?, 'k1', 'u1', 'm', 'm', ?, ?, ?, ?)`, id, from, from, kếtCục[i%3], fmt.Sprint("cre", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, key_id, user_id, kind, uncached_input, output,
				total_tokens, cost_micro, settled_at)
			VALUES (?, 'served', 'k1', 'u1', 'served', 3, 4, 7, 5, ?)`, id, from); err != nil {
			t.Fatal(err)
		}
	}
	cond := "started_at >= ? AND started_at <= ?"
	rows, tot, err := GroupRows(db, groups["provider_key"].Expr, "provider_key", cond, []any{from, from})
	if err != nil {
		t.Fatal(err)
	}
	muốn := Totals{Requests: 230, Tokens: 230 * 7, InTok: 230 * 3, OutTok: 230 * 4, Credit: 230 * 5,
		Failed: 77, Canceled: 76, Groups: 230}
	if tot != muốn || len(rows) != maxRows {
		t.Errorf("bảng %d hàng, tổng %+v; muốn %d hàng, %+v", len(rows), tot, maxRows, muốn)
	}
	if rows, tot, err = GroupRows(db, groups["provider_key"].Expr, "provider_key", cond, []any{1, 2}); err != nil ||
		len(rows) != 0 || tot != (Totals{}) {
		t.Errorf("khoảng trống ra %d hàng, tổng %+v, lỗi %v", len(rows), tot, err)
	}
}

// TestMotKeyChiDemCuaKeyAy: hỏi bằng cả mã người lẫn mã key (trang Key của
// cổng người dùng) thì mốc tự chọn và con số "toàn thời gian" là của KEY ẤY.
// Bản trước lấy user_id trước: key ít dùng nhận mốc 1 giờ trống trơn vì key
// khác của cùng người vừa chạy, và nhận tổng của cả tài khoản.
func TestMotKeyChiDemCuaKeyAy(t *testing.T) {
	db := newUsageDB(t)
	now := store.Now()
	chèn := func(id, key string, at int64) {
		t.Helper()
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
				started_at, finalized_at, outcome)
			VALUES (?, ?, 'u1', 'm', 'm', ?, ?, 'ok')`, id, key, at, at); err != nil {
			t.Fatal(err)
		}
	}
	// Key ít dùng: một lượt cách đây ba ngày. Key bận: ba lượt vừa xong.
	chèn("cu", "it-dung", now-3*24*3600_000)
	for i := 0; i < 3; i++ {
		chèn(fmt.Sprint("moi", i), "ban", now-int64(i)*1000)
	}
	out, err := Report(db, Input{UserID: "u1", KeyID: "it-dung"})
	if err != nil {
		t.Fatal(err)
	}
	if out["all_time"] != int64(1) {
		t.Errorf("toàn thời gian = %v, muốn 1 (chỉ key ít dùng)", out["all_time"])
	}
	if out["range"] != "7d" {
		t.Errorf("mốc tự chọn = %v, muốn 7d (mốc hẹp nhất phủ lượt ba ngày trước)", out["range"])
	}
	if tổng, _ := out["totals"].(Totals); tổng.Requests != 1 {
		t.Errorf("tổng lượt gọi = %d, muốn 1", tổng.Requests)
	}
}
