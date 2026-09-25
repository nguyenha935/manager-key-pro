package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
)

// Khách nhận mã lỗi thì không nhận chữ nào, dù hook khung đã thấy chữ: máy chủ
// chưa ghi luồng cho khách khi nó quyết định trả mã lỗi.

// TestMaLoiSauKhiCoKhungThiHoanNguyen dựng đúng ca đo được: nhà cung cấp gửi
// chữ rồi đứt ở một khung hỏng, máy chủ trả 502 cho khách.
func TestMaLoiSauKhiCoKhungThiHoanNguyen(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("e1", true, `{"messages":[]}`)
	h.picked("e1", "claude:oauth:B")
	h.chunk("e1", 0, frameStart(1000, 0))
	h.chunk("e1", 1, frameText("một đoạn chữ khách không bao giờ nhận"))
	h.complete("e1", "failed", 502, "upstream stream ended with incomplete SSE data frame")

	s, ok := h.settlement("e1", money.AttemptKeyServed)
	if !ok {
		t.Fatal("không có dòng chốt")
	}
	if s.Kind != money.KindReleased || s.CostMicro != 0 {
		t.Fatalf("dòng chốt %s thu %d micro, muốn hoàn nguyên 0 micro", s.Kind, s.CostMicro)
	}
	if r := h.requestRow("e1"); r.ErrorCode == "interrupted_after_output" {
		t.Fatalf("mã lỗi %q: khách nhận 502, không phải bị ngắt sau khi có chữ", r.ErrorCode)
	}
}

// TestKhachHuySauKhiCoChuVanThu: khách tự ngắt sau khi đã nhận chữ, máy chủ
// không có mã lỗi nào để trả. Lượt ấy vẫn là bị ngắt sau khi có chữ, và vẫn thu.
func TestKhachHuySauKhiCoChuVanThu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("e2", true, `{"messages":[]}`)
	h.picked("e2", "claude:oauth:B")
	h.chunk("e2", 0, frameStart(1000, 0))
	h.chunk("e2", 1, frameText("khách đã đọc đoạn này rồi mới ngắt"))
	h.complete("e2", "canceled", 0, "context canceled")

	s, ok := h.settlement("e2", money.AttemptKeyServed)
	if !ok || s.Kind != money.KindInterrupted || s.CostMicro <= 0 {
		t.Fatalf("dòng chốt %+v (%v), muốn bị ngắt và có thu", s, ok)
	}
}
