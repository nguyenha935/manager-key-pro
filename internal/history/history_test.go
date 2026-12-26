package history

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func mởThử(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func chạy(t *testing.T, db *store.DB, câu string, tham ...any) {
	t.Helper()
	if _, err := db.SQL().Exec(câu, tham...); err != nil {
		t.Fatal(err)
	}
}

func TestParseDays(t *testing.T) {
	for raw, muốn := range map[string]int{"": 90, " ": 90, "0": 0, "30": 30, " 365 ": 365, "3650": 3650} {
		if n, err := ParseDays(raw); err != nil || n != muốn {
			t.Errorf("ParseDays(%q) = %d, %v; muốn %d", raw, n, err, muốn)
		}
	}
	for _, raw := range []string{"9", "29", "3651", "-1", "90 ngày", "abc"} {
		if n, err := ParseDays(raw); err == nil {
			t.Errorf("ParseDays(%q) = %d, muốn lỗi", raw, n)
		}
	}
}

// TestCutoffGiuDuCuaSoCuaTran: trần đếm lại từ sổ chốt, nên cửa sổ dài hơn hạn giữ phải
// kéo hạn giữ dài theo. Trần quota_percent không đọc sổ chốt nên không kéo.
func TestCutoffGiuDuCuaSoCuaTran(t *testing.T) {
	const now = 4000 * dayMs
	db := mởThử(t)
	muốn := func(lúc string, ngày int64) {
		t.Helper()
		got, err := Cutoff(db, now)
		if err != nil || got != now-ngày*dayMs {
			t.Errorf("%s: giữ %d ngày (%v), muốn %d", lúc, (now-got)/dayMs, err, ngày)
		}
	}
	muốn("chưa đặt gì", 90)
	chạy(t, db, `INSERT INTO users (id, username, password_hash, referral_code, created_at) VALUES ('u', 'u', 'x', 'r', 1)`)
	chạy(t, db, `INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name, created_at, updated_at)
		VALUES ('k', 'u', 'h', X'00', X'00', 'sk-', 'abcd', 'k', 1, 1)`)
	chạy(t, db, `INSERT INTO key_account_bindings (key_id, account_ref, cap_kind, cap_window_hours, created_at)
		VALUES ('k', 'claude:a', 'quota_percent', 24*400, 1)`)
	chạy(t, db, `INSERT INTO source_caps (ref, dimension, amount, window_hours, created_at, updated_at) VALUES ('claude', 'token', 1, 720, 1, 1)`)
	muốn("trần 30 ngày", 90)
	chạy(t, db, `UPDATE source_caps SET window_hours = 24*200`)
	muốn("trần 200 ngày", 201)
	chạy(t, db, `INSERT INTO settings (key, value) VALUES (?, '365')`, Setting)
	muốn("hạn 365 ngày", 365)
	chạy(t, db, `UPDATE settings SET value = '0'`)
	muốn("giữ mãi", now/dayMs)
}

// TestGiaTriHongThiKhongXoa: cài đặt mang chữ rác thì dừng và báo, không rơi về 90 ngày.
func TestGiaTriHongThiKhongXoa(t *testing.T) {
	db := mởThử(t)
	chạy(t, db, `INSERT INTO settings (key, value) VALUES (?, 'rac')`, Setting)
	chạy(t, db, `INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at) VALUES ('r', 'k', 'u', 1, 2)`)
	r, err := Sweep(context.Background(), db, store.Now(), func(context.Context) bool { return true })
	if err == nil || r != (Report{}) {
		t.Fatalf("Sweep = %+v, %v; muốn lỗi và không xoá gì", r, err)
	}
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("còn %d request (%v)", n, err)
	}
}

// TestBoQuaRequestChuaDong: request chưa chốt, và request đã chốt mà phần giữ chỗ còn mở,
// là việc của hàm chốt chứ không phải lịch sử, dù chúng cũ tới đâu.
func TestBoQuaRequestChuaDong(t *testing.T) {
	db := mởThử(t)
	chạy(t, db, `INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at) VALUES
		('chua-chot', 'k', 'u', 1, NULL), ('con-giu-cho', 'k', 'u', 1, 2), ('xong', 'k', 'u', 1, 2)`)
	chạy(t, db, `INSERT INTO holds (request_id, key_id, user_id, source, status, created_at) VALUES
		('con-giu-cho', 'k', 'u', 'wallet', 'open', 1), ('xong', 'k', 'u', 'wallet', 'settled', 1)`)
	r, err := Sweep(context.Background(), db, store.Now(), func(context.Context) bool { return true })
	if err != nil || r.Requests != 1 {
		t.Fatalf("Sweep = %+v, %v; muốn đúng một request", r, err)
	}
	var còn string
	if err := db.SQL().QueryRow(`SELECT group_concat(request_id) FROM (SELECT request_id FROM requests ORDER BY request_id)`).Scan(&còn); err != nil {
		t.Fatal(err)
	}
	if còn != "chua-chot,con-giu-cho" {
		t.Errorf("còn lại %q", còn)
	}
}

// TestDungGiuaChung: rest trả false thì dừng ngay sau mẻ đang chạy, phần còn lại để lượt sau.
func TestDungGiuaChung(t *testing.T) {
	db := mởThử(t)
	chạy(t, db, `WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM s WHERE i < 250)
		INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at, outcome) SELECT 'r' || i, 'k', 'u', i, i, 'ok' FROM s`)
	r, err := Sweep(context.Background(), db, store.Now(), func(context.Context) bool { return false })
	if err != nil || r.Requests != requestBatch {
		t.Fatalf("mẻ đầu %+v, %v", r, err)
	}
	r, err = Sweep(context.Background(), db, store.Now(), func(context.Context) bool { return true })
	if err != nil || r.Requests != 250-requestBatch {
		t.Fatalf("phần còn lại %+v, %v", r, err)
	}
	var tổng, đầu, cuối int64
	if err := db.SQL().QueryRow(`SELECT requests, first_at, last_at FROM purged_request_totals`).Scan(&tổng, &đầu, &cuối); err != nil {
		t.Fatal(err)
	}
	if tổng != 250 || đầu != 1 || cuối != 250 {
		t.Errorf("cộng dồn %d request từ %d tới %d, muốn 250 từ 1 tới 250", tổng, đầu, cuối)
	}
}
