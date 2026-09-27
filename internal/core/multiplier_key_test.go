package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// TestHeSoRiengCuaKeyMotMinhCungVaoTien tách riêng tầng key.
//
// TestBaTangHeSoDeuVaoTienThat đã canh cả ba cùng lúc, nhưng khi nó đỏ thì nó
// không nói được tầng nào hỏng. Tầng key là tầng người vận hành đặt tay trên
// trang chi tiết key, và trên bản chạy thật chưa từng có một hàng scope='key'
// nào, tức nó chưa bao giờ chạy thật.
func TestHeSoRiengCuaKeyMotMinhCungVaoTien(t *testing.T) {
	h := newHarness(t)
	h.setMult(pricing.ScopeKey, h.keyID, 6)

	h.chayTronMot("r66", "claude:oauth:abc")

	if got := h.settledMultiplier("r66"); got != 6 {
		t.Fatalf("hệ số đã chốt = %v, muốn 6: hệ số riêng của key không vào tiền", got)
	}
}

// TestHeSoRiengCuaKeyVaoCaPhanHold canh đúng lỗ hổng phát hiện khi audit.
//
// Hệ số của key đi vào ảnh chụp và cột key_multiplier của hàng giữ chỗ, nhưng
// KHÔNG nhân vào số tiền giữ chỗ. Một key đặt hệ số 10 vì thế giữ trước đúng
// bằng key hệ số 1, tức thu trước hụt 10 lần cho đúng nhóm đắt nhất — mà hold
// tồn tại chính để chặn người hết tiền gọi liên tục.
func TestHeSoRiengCuaKeyVaoCaPhanHold(t *testing.T) {
	nen := newHarness(t)
	nen.topUp(1_000_000_000)
	nen.allowOverflow()
	nen.admit("r67", true, `{}`)
	mocNen := nen.heldWallet("r67")
	if mocNen <= 0 {
		t.Fatalf("mốc nền hold = %d, phép kiểm cần một con số dương", mocNen)
	}

	gap := newHarness(t)
	gap.setMult(pricing.ScopeKey, gap.keyID, 8)
	gap.topUp(1_000_000_000)
	gap.allowOverflow()
	gap.admit("r68", true, `{}`)

	if got := gap.heldWallet("r68"); got != mocNen*8 {
		t.Fatalf("key hệ số 8 giữ trước %d micro, muốn %d: hệ số không vào phần hold",
			got, mocNen*8)
	}
}

// TestHeSoNhanVaoHoldDoBangToken là vế token của cùng một luật.
//
// Mỗi request chỉ tính một lần, và gói token trừ token đã nhân hệ số của chính
// lần tính ấy. Phần hold đi theo đúng luật đó: lúc nhận request mới biết hệ số
// của key, nên hold token nhân tầng ấy. Bản trước giữ nguyên số token, tức một
// key hệ số 8 giữ trước hụt 8 lần so với số nó sẽ bị trừ.
func TestHeSoNhanVaoHoldDoBangToken(t *testing.T) {
	tong := int64(1_000_000_000)
	nen := newHarness(t)
	nen.attach(plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tong})
	nen.admit("r69a", true, `{}`)
	mocNen := nen.usedAmountOf(plans.DimensionToken)
	if mocNen <= 0 {
		t.Fatalf("mốc nền hold token = %d, phép kiểm cần một con số dương", mocNen)
	}

	gap := newHarness(t)
	gap.setMult(pricing.ScopeKey, gap.keyID, 8)
	gap.attach(plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tong})
	gap.admit("r69b", true, `{}`)

	if got := gap.usedAmountOf(plans.DimensionToken); got != mocNen*8 {
		t.Fatalf("hold đo bằng token = %d, muốn %d: hệ số key không vào phần hold token",
			got, mocNen*8)
	}
}
