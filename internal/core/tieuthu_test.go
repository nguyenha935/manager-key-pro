package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Lượt gọi nhà cung cấp đã xử lý mà không chữ nào tới người dùng: chỉ chiều vào
// được thu, theo đúng lời khai của host. Upstream từ chối thì vẫn hoàn nguyên.

type dòngTiêuThụ struct {
	uncached, output, cost int64
	source, note, by       string
}

func (h *harness) dòngTiêuThụ(requestID string) (dòngTiêuThụ, bool) {
	h.t.Helper()
	var d dòngTiêuThụ
	err := h.db.SQL().QueryRow(`
		SELECT uncached_input + cache_read + cache_write, output + reasoning, cost_micro,
		       token_source, token_note, settled_by
		  FROM settlements WHERE request_id = ? AND kind = ?`,
		requestID, money.KindConsumedNoOutput).
		Scan(&d.uncached, &d.output, &d.cost, &d.source, &d.note, &d.by)
	return d, err == nil
}

// TestLuotDaXuLyMaKhongCoChuThuChieuVao: bản ghi tới TRƯỚC lúc chốt, request
// chốt hoàn nguyên vì không có chữ nào.
func TestLuotDaXuLyMaKhongCoChuThuChieuVao(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r40", true, `{"messages":[]}`)
	h.picked("r40", "claude:oauth:B")
	h.usage("claude:oauth:B", false, 5000, 100, "")
	h.complete("r40", "failed", 500, "đứt trước khi có chữ")

	h.settlementByKind("r40", money.KindReleased)
	d, ok := h.dòngTiêuThụ("r40")
	if !ok {
		t.Fatal("thiếu dòng thu chiều vào cho lượt nhà cung cấp đã xử lý")
	}
	if d.uncached != 5000 || d.output != 0 {
		t.Fatalf("dòng thu %d token vào, %d token ra; muốn 5000 và 0", d.uncached, d.output)
	}
	if d.cost != 5000 {
		t.Fatalf("thu %d micro, muốn 5000 là 5.000 token vào nhân 1", d.cost)
	}
	if d.source != "upstream" || !strings.Contains(d.note, "không chữ nào tới người dùng") {
		t.Fatalf("nguồn %q, ghi chú %q", d.source, d.note)
	}
}

// TestBanGhiToiSauLucHoanNguyenVanThuChieuVao: bản ghi tới SAU lúc request đã
// chốt hoàn nguyên. Lượt thành công thứ hai không được thu lần nữa.
func TestBanGhiToiSauLucHoanNguyenVanThuChieuVao(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r41", true, `{"messages":[]}`)
	h.picked("r41", "claude:oauth:B")
	h.complete("r41", "failed", 500, "đứt trước khi có chữ")
	h.usage("claude:oauth:B", false, 7000, 50, "")

	d, ok := h.dòngTiêuThụ("r41")
	if !ok || d.uncached != 7000 || d.output != 0 {
		t.Fatalf("dòng thu %+v (%v), muốn 7000 token vào và 0 ra", d, ok)
	}
	h.usage("claude:oauth:B", false, 9000, 50, "")
	if n := h.countSettlements("r41"); n != 2 {
		t.Fatalf("có %d dòng chốt, muốn 2: một hoàn nguyên, một thu chiều vào", n)
	}
}

// TestUpstreamTuChoiVanHoanNguyen: lượt gọi hỏng và host khai 0 token là nhà
// cung cấp không xử lý gì. Không được thu.
func TestUpstreamTuChoiVanHoanNguyen(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r42", true, `{"messages":[]}`)
	h.picked("r42", "claude:oauth:B")
	h.usage("claude:oauth:B", true, 0, 0, "")
	h.complete("r42", "failed", 429, "quá hạn mức của nhà cung cấp")

	if _, ok := h.dòngTiêuThụ("r42"); ok {
		t.Fatal("thu chiều vào cho một lượt upstream từ chối")
	}
	if n := h.countSettlements("r42"); n != 1 {
		t.Fatalf("có %d dòng chốt, muốn đúng dòng hoàn nguyên", n)
	}
}

// TestKhoiDongLaiKhongThuChieuVao: tiến trình chết khi request đang chạy, dù
// lượt gọi máy chủ đã báo nằm trong cơ sở dữ liệu. Request bị cắt vì tiến trình
// dừng là lỗi hệ thống nên không thu gì (người vận hành chốt ngày 2026-09-25). Phép kiểm
// này trước đây đòi điều ngược lại: thu 3.000 token vào của lượt ấy.
func TestKhoiDongLaiKhongThuChieuVao(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r43", true, `{"messages":[]}`)
	h.picked("r43", "claude:oauth:B")
	h.usage("claude:oauth:B", false, 3000, 20, "")
	h.engine = &request.Engine{
		DB:       h.db,
		Ledger:   money.Ledger{Quota: quotaAdapter{db: h.db}, Wallet: walletAdapter{}},
		Gate:     gateAdapter{db: h.db, served: func(string) (bool, bool) { return true, true }},
		Served:   alwaysServed{},
		Settings: settingsAdapter{db: h.db},
	}
	if _, err := h.engine.CloseOrphans(); err != nil {
		t.Fatalf("đóng request còn treo: %v", err)
	}

	if d, ok := h.dòngTiêuThụ("r43"); ok {
		t.Fatalf("còn dòng thu chiều vào %+v cho request bị cắt vì tiến trình dừng", d)
	}
	if r := h.requestRow("r43"); r.ErrorCode != "plugin_restarted" || r.FinalizedBy != request.ByBoot {
		t.Fatalf("hàng request %+v, muốn plugin_restarted chốt bởi %s", r, request.ByBoot)
	}
	if n := h.viewCost("r43"); n != 0 {
		t.Fatalf("chi phí %d micro, muốn 0", n)
	}
}

// TestLuotHongCoKhaiTokenVanHoanNguyen: chính sách chỉ thu khi có lượt gọi
// THÀNH CÔNG. Lượt gọi hỏng mà host vẫn khai token vào (sổ lúc thêm: 0 lượt
// như vậy) nằm ngoài ranh giới ấy và vẫn hoàn nguyên.
func TestLuotHongCoKhaiTokenVanHoanNguyen(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r44", true, `{"messages":[]}`)
	h.picked("r44", "claude:oauth:B")
	h.usage("claude:oauth:B", true, 4000, 0, "")
	h.complete("r44", "failed", 500, "nhà cung cấp lỗi giữa chừng")

	if _, ok := h.dòngTiêuThụ("r44"); ok {
		t.Fatal("thu chiều vào cho một lượt gọi hỏng")
	}
}
