package core

import (
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/money"
)

// Request bị cắt vì máy chủ tắt giữa chừng là lỗi hệ thống: không thu gì. Máy
// chủ báo "canceled" cho cả khách tự ngắt lẫn lúc chính nó dừng, nên phân biệt
// bằng việc plugin đang tắt. Ca khách tự ngắt sau khi có chữ vẫn thu, xem
// TestKhachHuySauKhiCoChuVanThu.

func (h *harness) chạyTớiGiữaLuồng(requestID string) {
	h.t.Helper()
	h.attachCredit(10_000_000_000)
	h.admit(requestID, true, `{"messages":[]}`)
	h.picked(requestID, "claude:oauth:B")
	h.chunk(requestID, 0, frameStart(1000, 0))
	h.chunk(requestID, 1, frameText("một đoạn chữ khách đã nhận trước khi máy chủ tắt"))
}

func (h *harness) đòiKhôngThuVìTắt(requestID string) {
	h.t.Helper()
	s, ok := h.settlement(requestID, money.AttemptKeyServed)
	if !ok || s.Kind != money.KindReleased || s.CostMicro != 0 {
		h.t.Fatalf("dòng chốt %+v (%v), muốn hoàn nguyên 0 micro", s, ok)
	}
	if r := h.requestRow(requestID); r.ErrorCode != "plugin_restarted" {
		h.t.Fatalf("mã lỗi %q, muốn plugin_restarted", r.ErrorCode)
	}
	if d, ok := h.dòngTiêuThụ(requestID); ok {
		h.t.Fatalf("còn dòng thu chiều vào %+v", d)
	}
	if n := h.viewCost(requestID); n != 0 {
		h.t.Fatalf("chi phí %d micro, muốn 0", n)
	}
}

// TestTatGiuaLuongKhongThu: báo kết thúc "canceled" tới sau khi plugin bắt đầu
// tắt. Lượt gọi đã có bản ghi thành công mà vẫn không thu chiều vào.
func TestTatGiuaLuongKhongThu(t *testing.T) {
	h := newHarness(t)
	h.chạyTớiGiữaLuồng("t1")
	h.usage("claude:oauth:B", false, 3000, 20, "")
	h.engine.Flush()
	h.complete("t1", "canceled", 0, "context canceled")
	h.đòiKhôngThuVìTắt("t1")
}

// TestTatKhiDangChoBanGhi: báo kết thúc tới TRƯỚC, lượt chốt đang chờ bản ghi
// của máy chủ thì plugin tắt và Flush đánh thức nó. Đúng hình dạng của ba
// request bị thu ngày 2026-09-25 lúc 19:34:05 và 19:47:05.
func TestTatKhiDangChoBanGhi(t *testing.T) {
	h := newHarness(t)
	h.engine.HostWait = 2 * time.Second
	h.chạyTớiGiữaLuồng("t2")
	h.complete("t2", "canceled", 0, "context canceled")
	if _, ok := h.settlement("t2", money.AttemptKeyServed); ok {
		t.Fatal("đã chốt trước khi plugin tắt; phép kiểm không còn dựng đúng ca chờ bản ghi")
	}
	h.engine.Flush()
	h.đòiKhôngThuVìTắt("t2")
}

// TestTatGiuaLuongBaoLoi500KhongThu: máy chủ tắt làm lời gọi đang mở hỏng, và nó báo
// failed kèm mã 500 thay vì canceled. Khách đã có vài mẩu chữ, nhưng vẫn là lỗi của
// hệ thống.
func TestTatGiuaLuongBaoLoi500KhongThu(t *testing.T) {
	h := newHarness(t)
	h.engine.HostWait = 2 * time.Second
	h.chạyTớiGiữaLuồng("t3")
	h.chunk("t3", 2, frameText("một đoạn nữa"))
	h.complete("t3", "failed", 500, "context canceled")
	if _, ok := h.settlement("t3", money.AttemptKeyServed); ok {
		t.Fatal("đã chốt trước khi plugin tắt; phép kiểm không còn dựng đúng ca chờ bản ghi")
	}
	h.engine.Flush()
	h.đòiKhôngThuVìTắt("t3")
}
