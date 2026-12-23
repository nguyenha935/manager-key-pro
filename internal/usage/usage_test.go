package usage

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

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
	from, bucketMs := int64(1_000_000_000), 60*MinuteMs
	to := from + 24*bucketMs
	seedOutcome(t, db, "dau", "ok", from)
	seedOutcome(t, db, "cuoi", "ok", to)

	out, err := Buckets(db, "started_at >= ? AND started_at <= ?", []any{from, to}, from, bucketMs, 24)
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
	from := int64(1_000_000_000)
	for i, o := range []string{"ok", "ok", "canceled", "failed", "canceled"} {
		seedOutcome(t, db, fmt.Sprint("r", i), o, from+int64(i)*1000)
	}
	cond, args := "started_at >= ? AND started_at <= ?", []any{from, from + 3600_000}
	out, err := Buckets(db, cond, args, from, 5*MinuteMs, 12)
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

// TestCotMotNgayLaNgayLichCuaNguoiXem: nhãn của cột một ngày chỉ ghi ngày, nên
// cột phải bắt đầu lúc 0 giờ của người xem. Bản trước bắt đầu ở giờ hiện tại, và
// một lượt lúc 02:00 ngày 20 có thể nằm dưới nhãn 19.
func TestCotMotNgayLaNgayLichCuaNguoiXem(t *testing.T) {
	db := newUsageDB(t)
	vn := time.FixedZone("VN", 7*3600)
	nay := time.Now().In(vn)
	ngày := time.Date(nay.Year(), nay.Month(), nay.Day()-3, 0, 0, 0, 0, vn)
	seedOutcome(t, db, "sang", "ok", ngày.Add(2*time.Hour).UnixMilli())
	seedOutcome(t, db, "vua", "ok", store.Now())

	for khoảng, số := range map[string]int{"30d": 31, "60d": 61, "90d": 91} {
		out, err := Report(db, Input{Range: khoảng, TZ: "-420"})
		if err != nil {
			t.Fatal(err)
		}
		cột := out["buckets"].([]Bucket)
		if len(cột) != số {
			t.Fatalf("%s có %d cột, muốn %d", khoảng, len(cột), số)
		}
		var tổng int64
		for _, b := range cột {
			if giờ := time.UnixMilli(b.Start).In(vn).Format("15:04:05.000"); giờ != "00:00:00.000" {
				t.Fatalf("%s: cột bắt đầu lúc %s giờ người xem, muốn 0 giờ", khoảng, giờ)
			}
			if b.Start == ngày.UnixMilli() && b.Requests != 1 {
				t.Errorf("%s: cột ngày %s có %d lượt, muốn 1", khoảng, ngày.Format("02/01"), b.Requests)
			}
			tổng += b.Requests
		}
		if cuối := cột[số-1]; cuối.Requests != 1 || tổng != out["totals"].(Totals).Requests {
			t.Errorf("%s: cột cuối %d lượt, tổng các cột %d, tổng bảng %d; muốn 1, 2 và 2",
				khoảng, cuối.Requests, tổng, out["totals"].(Totals).Requests)
		}
	}
}

// Cột ngắn hơn một ngày ghi cả giờ phút, nên vẫn chạy từ đúng mốc đầu khoảng,
// múi giờ nào cũng vậy.
func TestCotNganHonMotNgayGiuMocDauKhoang(t *testing.T) {
	db := newUsageDB(t)
	for khoảng, số := range map[string]int{"1h": 12, "5h": 20, "10h": 20, "1d": 24, "7d": 28} {
		out, err := Report(db, Input{Range: khoảng, TZ: "-420"})
		if err != nil {
			t.Fatal(err)
		}
		cột := out["buckets"].([]Bucket)
		if len(cột) != số || cột[0].Start != out["from"].(int64) {
			t.Errorf("%s: %d cột từ %d, muốn %d cột từ %v", khoảng, len(cột), cột[0].Start, số, out["from"])
		}
	}
}

func TestTZOffset(t *testing.T) {
	for raw, phút := range map[string]int64{
		"-420": 420, "300": -300, "0": 0, "": 0, "abc": 0, "99999999999999999999": 0,
		"-99999": 840, "99999": -840,
	} {
		if got := TZOffset(raw); got != phút*MinuteMs {
			t.Errorf("TZOffset(%q) = %d phút, muốn %d", raw, got/MinuteMs, phút)
		}
	}
}
