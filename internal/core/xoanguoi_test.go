package core

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// víNhận mở một request do ví trả và khẳng định ví đang bị giữ một khoản.
func (h *harness) víNhận(requestID string) {
	h.t.Helper()
	h.admit(requestID, true, `{"messages":[]}`)
	h.picked(requestID, "claude:oauth:B")
	if giữ := h.heldWallet(requestID); giữ <= 0 {
		h.t.Fatalf("tiền đề sai: ví giữ %d micro", giữ)
	}
}

// TestXoaNguoiDungGiuaLuotViTraVanChot: người vận hành xoá người dùng khi lượt do ví
// trả đang chạy. Không còn ví để hoàn thì không có gì để hoàn, và lượt ấy phải đóng
// như mọi lượt khác, với chi phí ghi là không thu được.
func TestXoaNguoiDungGiuaLuotViTraVanChot(t *testing.T) {
	for _, ca := range []struct {
		tên     string
		kết     func(h *harness, id string)
		loại    string
		tiền    int64
		giữChỗ  string
		đóngBởi string
	}{
		{"thành công", func(h *harness, id string) { h.phụcVụ(id, 0) },
			money.KindServed, 3000, "settled", request.ByFinalFrame},
		{"đứt trước khi có chữ", func(h *harness, id string) { h.complete(id, "failed", 500, "hỏng") },
			money.KindReleased, 0, "released", request.ByComplete},
		{"tiến trình dừng", func(h *harness, _ string) {
			if n, err := h.engine.CloseOrphans(); err != nil || n != 1 {
				h.t.Errorf("khởi động lại đóng %d lượt (%v), muốn 1", n, err)
			}
		}, money.KindReleased, 0, "released", request.ByBoot},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			h := newHarness(t)
			h.topUp(50_000_000)
			h.allowOverflow()
			h.víNhận("x1")
			if _, err := account.Delete(h.db, h.userID); err != nil {
				t.Fatal(err)
			}
			ca.kết(h, "x1")

			if r := h.requestRow("x1"); !r.HasFinal || r.FinalizedBy != ca.đóngBởi {
				t.Errorf("hàng request %+v, muốn đã đóng bởi %s", r, ca.đóngBởi)
			}
			s, ok := h.settlement("x1", money.AttemptKeyServed)
			if !ok || s.Kind != ca.loại || s.CostMicro != ca.tiền || s.Uncovered != ca.tiền || s.ChargedWallet != 0 {
				t.Errorf("dòng chốt %+v (%v), muốn %s, %d micro không thu được", s, ok, ca.loại, ca.tiền)
			}
			if st := h.holdStatus("x1"); st != ca.giữChỗ {
				t.Errorf("phần giữ chỗ %q, muốn %s", st, ca.giữChỗ)
			}
		})
	}
}

// víHỏng là ví không ghi được vì lý do khác với việc người dùng không còn.
type víHỏng struct{ walletAdapter }

func (víHỏng) Adjust(*sql.Tx, string, int64, string, string, string, string) (int64, error) {
	return 0, errors.New("đĩa đầy")
}

// TestHoanViHongThiCaLanChotLuiLai: chỉ việc người dùng không còn mới được bỏ qua. Lỗi
// ghi ví thì cả lần chốt lùi lại, và vòng dọn chốt lại khi ví ghi được.
func TestHoanViHongThiCaLanChotLuiLai(t *testing.T) {
	h := newHarness(t)
	h.topUp(50_000_000)
	h.allowOverflow()
	h.víNhận("x2")
	h.engine.Ledger.Wallet = víHỏng{}
	h.phụcVụ("x2", 0)
	if n := h.countSettlements("x2"); n != 0 || h.holdStatus("x2") != "open" {
		t.Fatalf("ví ghi hỏng mà vẫn có %d dòng chốt, phần giữ chỗ %q", n, h.holdStatus("x2"))
	}
	h.engine.Ledger.Wallet = walletAdapter{}
	if n := h.engine.SettleStale(store.Now(), request.StaleAfter); n != 1 {
		t.Fatalf("vòng dọn chốt %d lượt, muốn 1", n)
	}
	if s, _ := h.settlement("x2", money.AttemptKeyServed); s.ChargedWallet != 3000 || h.balance() != 50_000_000-3000 {
		t.Errorf("dòng chốt %+v, ví còn %d; muốn thu 3000 từ ví", s, h.balance())
	}
}
