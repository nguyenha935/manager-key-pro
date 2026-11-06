package usage

import (
	"testing"
	"time"
)

// TestXepHangNhomKhongXinKetNoiThuHai chạy bảng xếp hạng trên hồ MỘT kết nối.
//
// Nhóm theo user, key và credential gắn nhãn bằng một câu đọc thứ hai. Gọi câu
// đó khi câu đọc chính còn giữ kết nối thì với một kết nối là treo ngay; với
// bốn kết nối của bản thật thì chỉ treo khi bốn lượt chạy cùng lúc, đúng như
// ngày 2026-11-06 khi MKP đứng hẳn 14 phút.
func TestXepHangNhomKhongXinKetNoiThuHai(t *testing.T) {
	db := newUsageDB(t)
	db.SQL().SetMaxOpenConns(1)
	from := int64(1_000_000_000)
	seedOutcome(t, db, "r0", "ok", from)
	cond, args := "started_at >= ? AND started_at <= ?", []any{from, from + 3600_000}

	for _, group := range []string{"user", "user_key", "provider_key"} {
		done := make(chan error, 1)
		go func() {
			_, _, err := GroupRows(db, groups[group].Expr, group, cond, args)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("nhóm %s: %v", group, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("nhóm %s treo: bảng xếp hạng xin kết nối thứ hai khi còn giữ kết nối đầu", group)
		}
	}
}
