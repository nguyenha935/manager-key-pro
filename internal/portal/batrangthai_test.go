package portal

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestTyLeThanhCongTinhCaStreamCanceled: tỷ lệ thành công của một key chia cho
// MỌI request đã chốt. Stream canceled là kết quả không thành công, nên nó vào
// mẫu số chứ không vào tử số; request đang chạy thì chưa có kết quả.
func TestTyLeThanhCongTinhCaStreamCanceled(t *testing.T) {
	s, db := dựngServer(t)
	now := store.Now()
	for i, o := range []string{"ok", "ok", "canceled", "failed"} {
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u1', ?, ?, ?)`, fmt.Sprint("r", i), now, now, o); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at)
		VALUES ('dang-chay', 'k1', 'u1', ?)`, now); err != nil {
		t.Fatal(err)
	}
	st, err := s.keyStats("k1")
	if err != nil {
		t.Fatal(err)
	}
	if st["ok"] != int64(2) || st["canceled"] != int64(1) || st["failed"] != int64(1) ||
		st["inflight"] != int64(1) || st["ok_percent"] != 50.0 {
		t.Fatalf("thống kê %v, muốn 2 ok, 1 canceled, 1 failed, 1 đang chạy, 50%%", st)
	}
}
