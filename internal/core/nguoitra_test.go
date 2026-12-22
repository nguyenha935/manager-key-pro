package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// Gói hoặc ví đã nhận request thì trả MỌI dòng chốt của request ấy.

func dòngTiền(tổng int64) plans.Line {
	return plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng}
}

// đãDùng đọc phần đã dùng của một nhóm gói.
func (h *harness) đãDùng(groupID string) int64 {
	h.t.Helper()
	var n int64
	if err := h.db.SQL().QueryRow(
		`SELECT COALESCE(SUM(used_amount), 0) FROM key_packages WHERE group_id = ?`, groupID).Scan(&n); err != nil {
		h.t.Fatalf("đọc phần đã dùng của nhóm %s: %v", groupID, err)
	}
	return n
}

// TestChieuVaoDaXuLyTruVaoGoiDaNhanRequest: gói ưu tiên hơn không cho phép model
// này, nên gói thứ hai nhận request. Request hoàn nguyên, rồi dòng thu chiều vào
// phải về gói thứ hai, không quay lại gói thứ nhất.
func TestChieuVaoDaXuLyTruVaoGoiDaNhanRequest(t *testing.T) {
	h := newHarness(t)
	a := h.gắnGóiGhim("a", 10, []string{"model-khac"}, nil, dòngTiền(10_000_000))
	b := h.gắnGóiGhim("b", 20, []string{testModel}, nil, dòngTiền(10_000_000))
	h.admit("q1", true, `{"messages":[]}`)
	h.picked("q1", "claude:oauth:B")
	h.complete("q1", "failed", 500, "đứt trước khi có chữ")
	h.usage("claude:oauth:B", false, 100_000, 0, "")

	s, ok := h.settlement("q1", money.AttemptKeyConsumed)
	if !ok || s.GroupID != b.GroupID || s.ChargedQuota != 100_000 {
		t.Fatalf("dòng thu chiều vào %+v (%v), muốn 100000 micro vào nhóm %s", s, ok, b.GroupID)
	}
	if da, db := h.đãDùng(a.GroupID), h.đãDùng(b.GroupID); da != 0 || db != 100_000 {
		t.Errorf("nhóm a đã dùng %d, nhóm b %d; muốn 0 và 100000", da, db)
	}
}

// TestLuotKhacBiNgatKhongDongPhanGiuCho: bản ghi hỏng của credential trước tới khi
// credential sau còn đang trả lời. Dòng của nó không được đóng phần giữ chỗ, kể cả
// khi nó làm gói đầy: lượt đã phục vụ vẫn về đúng gói đã nhận.
func TestLuotKhacBiNgatKhongDongPhanGiuCho(t *testing.T) {
	h := newHarness(t)
	g := h.gắnGóiGhim("mot", 10, nil, nil, dòngTiền(1000))
	h.admit("q2", true, `{"messages":[]}`)
	h.picked("q2", "claude:oauth:A")
	h.picked("q2", "claude:oauth:B")
	h.usage("claude:oauth:A", true, 1000, 200, "")
	if st := h.holdStatus("q2"); st != "open" {
		t.Fatalf("phần giữ chỗ %q khi request còn đang chạy, muốn open", st)
	}
	h.phụcVụ("q2", 0)

	ngắt := h.settlementByKind("q2", money.KindInterrupted)
	s, ok := h.settlement("q2", money.AttemptKeyServed)
	if !ok || s.GroupID != g.GroupID || s.CostMicro != 3000 || s.ChargedQuota != 3000 || s.Uncovered != 0 {
		t.Fatalf("lượt đã phục vụ %+v (%v), muốn 3000 micro vào nhóm %s", s, ok, g.GroupID)
	}
	if ngắt.ChargedQuota != 3000 || h.đãDùng(g.GroupID) != 6000 {
		t.Errorf("lượt bị ngắt thu %d, gói đã dùng %d; muốn 3000 và 6000", ngắt.ChargedQuota, h.đãDùng(g.GroupID))
	}
	if st := h.holdStatus("q2"); st != "settled" {
		t.Errorf("phần giữ chỗ %q sau khi chốt, muốn settled", st)
	}
}

// TestViNhanRequestThiViTraMoiDong: ví nhận request lúc gói đầy. Gói có chỗ trở lại
// trước khi các dòng sau tới, và chúng vẫn thuộc về ví.
func TestViNhanRequestThiViTraMoiDong(t *testing.T) {
	h := newHarness(t)
	g := h.gắnGóiGhim("day", 10, nil, nil, dòngTiền(1000))
	đặtDùng := func(n int64) {
		if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = ?, status = 'active'`, n); err != nil {
			t.Fatal(err)
		}
	}
	đặtDùng(1000)
	h.topUp(50_000_000)
	h.allowOverflow()
	h.admit("q3", true, `{"messages":[]}`)
	h.picked("q3", "claude:oauth:B")
	if giữ := h.heldWallet("q3"); giữ <= 0 {
		t.Fatalf("tiền đề sai: ví giữ %d micro", giữ)
	}
	đặtDùng(0)
	h.complete("q3", "failed", 500, "đứt trước khi có chữ")
	h.usage("claude:oauth:B", false, 5000, 0, "")

	s, ok := h.settlement("q3", money.AttemptKeyConsumed)
	if !ok || s.ChargedWallet != 5000 || s.ChargedQuota != 0 || s.GroupID != "" {
		t.Fatalf("dòng thu chiều vào %+v (%v), muốn 5000 micro từ ví", s, ok)
	}
	if h.đãDùng(g.GroupID) != 0 || h.balance() != 50_000_000-5000 {
		t.Errorf("gói đã dùng %d, ví còn %d; muốn 0 và %d", h.đãDùng(g.GroupID), h.balance(), 50_000_000-5000)
	}
}

// TestGoiDaNhanBiGoThiTienVanDapXuongDauDo: gói đã nhận không còn dòng nào khi dòng
// sau tới. Lùi về chuỗi gói như lượt không có phần giữ chỗ.
func TestGoiDaNhanBiGoThiTienVanDapXuongDauDo(t *testing.T) {
	h := newHarness(t)
	a := h.gắnGóiGhim("a", 10, nil, nil, dòngTiền(10_000_000))
	b := h.gắnGóiGhim("b", 20, nil, nil, dòngTiền(10_000_000))
	h.admit("q4", true, `{"messages":[]}`)
	h.picked("q4", "claude:oauth:B")
	h.complete("q4", "failed", 500, "đứt trước khi có chữ")
	if _, err := h.db.SQL().Exec(`DELETE FROM key_packages WHERE group_id = ?`, a.GroupID); err != nil {
		t.Fatal(err)
	}
	h.usage("claude:oauth:B", false, 5000, 0, "")
	if s, ok := h.settlement("q4", money.AttemptKeyConsumed); !ok || s.GroupID != b.GroupID || s.ChargedQuota != 5000 {
		t.Fatalf("dòng thu chiều vào %+v (%v), muốn lùi về nhóm %s", s, ok, b.GroupID)
	}
}
