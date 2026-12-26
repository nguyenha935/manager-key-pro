package portal

import (
	"context"
	"reflect"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/history"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestTongCuaKeyKhongDoiSauKhiDonLichSu: khách dán key vào trang kiểm tra vẫn đọc đúng
// tổng từ lượt đầu tiên, dù chi tiết của các lượt cũ đã bị xoá.
func TestTongCuaKeyKhongDoiSauKhiDonLichSu(t *testing.T) {
	h := newHarness(t)
	s := h.server
	for _, câu := range []string{
		`INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at, outcome) VALUES
			('a', 'k1', 'u1', 1000, 2000, 'ok'), ('b', 'k1', 'u1', 3000, 4000, 'failed'), ('c', 'k1', 'u1', 5000, 6000, 'canceled'),
			('khac', 'k2', 'u1', 5000, 6000, 'ok')`,
		`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, uncached_input, cache_read, cache_write, output,
			reasoning, unclassified, total_tokens, cost_micro, uncovered_micro, settled_at) VALUES
			('a', 'served', 'served', 'k1', 'u1', 1, 2, 3, 4, 5, 6, 21, 100, 0, 2000),
			('a', 'x@1', 'interrupted', 'k1', 'u1', 10, 0, 0, 0, 0, 0, 10, 50, 9, 2000),
			('b', 'served', 'released', 'k1', 'u1', 0, 0, 0, 0, 0, 0, 0, 0, 0, 4000)`,
	} {
		if _, err := s.db.SQL().Exec(câu); err != nil {
			t.Fatal(err)
		}
	}
	trước, err := s.keyStats("k1")
	if err != nil {
		t.Fatal(err)
	}
	if trước["requests"] != int64(3) || trước["settled_lines"] != int64(3) || trước["cost_micro"] != int64(150) {
		t.Fatalf("tổng trước khi dọn: %v", trước)
	}
	r, err := history.Sweep(context.Background(), s.db, store.Now(), func(context.Context) bool { return true })
	if err != nil || r.Requests != 4 {
		t.Fatalf("dọn: %+v, %v", r, err)
	}
	sau, err := s.keyStats("k1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sau, trước) {
		t.Errorf("tổng của key đổi\ntrước %v\nsau   %v", trước, sau)
	}
}
