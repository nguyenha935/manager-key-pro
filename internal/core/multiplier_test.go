package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// setMult đặt một hệ số giá ở một phạm vi.
func (h *harness) setMult(scope, scopeID string, value float64) {
	h.t.Helper()
	if err := pricing.SetMultiplier(h.db, scope, scopeID, value, "kiểm thử"); err != nil {
		h.t.Fatalf("đặt hệ số %s/%s: %v", scope, scopeID, err)
	}
}

// settledMultiplier đọc hệ số đã ghi vào dòng chốt tiền.
func (h *harness) settledMultiplier(requestID string) float64 {
	h.t.Helper()
	var m float64
	if err := h.db.SQL().QueryRow(
		`SELECT multiplier FROM settlements WHERE request_id = ? AND attempt_key = 'served'`,
		requestID).Scan(&m); err != nil {
		h.t.Fatalf("đọc hệ số của dòng chốt %s: %v", requestID, err)
	}
	return m
}

func (h *harness) settledCost(requestID string) int64 {
	h.t.Helper()
	var c int64
	if err := h.db.SQL().QueryRow(
		`SELECT cost_micro FROM settlements WHERE request_id = ? AND attempt_key = 'served'`,
		requestID).Scan(&c); err != nil {
		h.t.Fatalf("đọc tiền của dòng chốt %s: %v", requestID, err)
	}
	return c
}

// chayTronMot chạy một request trọn vẹn và trả lại mã của nó.
func (h *harness) chayTronMot(requestID, authID string) {
	h.t.Helper()
	credit, tokenTotal := int64(10_000_000_000), int64(1_000_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)
	h.admit(requestID, true, `{}`)
	h.picked(requestID, authID)
	h.chunk(requestID, 0, frameStart(1000, 0))
	h.chunk(requestID, 1, frameText("chào Cậu"))
	h.chunk(requestID, 2, frameDelta(200))
	h.chunk(requestID, 3, frameStop)
}

// TestBaTangHeSoDeuVaoTienThat là phép kiểm trung tâm của phần hệ số giá.
//
// Ba phạm vi hệ số NHÂN CHỒNG lên nhau theo đúng thiết kế đã ghi trong gói
// pricing: nhà cung cấp và credential là giá vốn, key là hợp đồng với khách.
//
// Bản trước tính hệ số MỘT LẦN ở cổng vào, lúc chưa ai biết request sẽ đi qua
// credential nào, nên nó chỉ truyền được mã key. Con số thiếu hai tầng ấy đi
// thẳng vào dòng chốt tiền. Đo trên production ngày 15/09: một hệ số nhà cung
// cấp đặt bằng 100 mà cả 1.571 dòng chốt vẫn ghi hệ số 1.
func TestBaTangHeSoDeuVaoTienThat(t *testing.T) {
	h := newHarness(t)
	const authID = "claude:oauth:abc"
	h.setMult(pricing.ScopeProvider, "claude", 3)
	h.setMult(pricing.ScopeUpstream, authID, 2)
	h.setMult(pricing.ScopeKey, h.keyID, 0.5)

	h.chayTronMot("r60", authID)

	if got := h.settledMultiplier("r60"); got != 3 {
		t.Fatalf("hệ số đã chốt = %v, muốn 3 (nhà cung cấp 3 × credential 2 × key 0,5)", got)
	}
}

// TestHeSoNhaCungCapMotMinhCungVaoTien tách riêng tầng mà production đã chứng
// minh là bị bỏ qua, để lần sau nó hỏng thì phép kiểm nói đúng tầng nào.
func TestHeSoNhaCungCapMotMinhCungVaoTien(t *testing.T) {
	h := newHarness(t)
	h.setMult(pricing.ScopeProvider, "claude", 100)

	h.chayTronMot("r61", "claude:oauth:abc")

	if got := h.settledMultiplier("r61"); got != 100 {
		t.Fatalf("hệ số đã chốt = %v, muốn 100: hệ số nhà cung cấp không vào tiền", got)
	}
}

// TestHeSoCredentialMotMinhCungVaoTien: tầng thứ hai bị bỏ qua.
func TestHeSoCredentialMotMinhCungVaoTien(t *testing.T) {
	h := newHarness(t)
	const authID = "claude:apikey:zzzz"
	h.setMult(pricing.ScopeUpstream, authID, 7)

	h.chayTronMot("r62", authID)

	if got := h.settledMultiplier("r62"); got != 7 {
		t.Fatalf("hệ số đã chốt = %v, muốn 7: hệ số credential không vào tiền", got)
	}
}

// TestHeSoNhanDungVaoSoTien canh rằng hệ số thật sự đổi SỐ TIỀN, không chỉ đổi
// con số ghi trong ảnh chụp.
func TestHeSoNhanDungVaoSoTien(t *testing.T) {
	base := newHarness(t)
	base.chayTronMot("r63", "claude:oauth:abc")
	thuong := base.settledCost("r63")
	if thuong <= 0 {
		t.Fatalf("lượt không hệ số chốt %d micro, phép kiểm cần một con số dương", thuong)
	}

	gap := newHarness(t)
	gap.setMult(pricing.ScopeProvider, "claude", 4)
	gap.chayTronMot("r64", "claude:oauth:abc")

	if got := gap.settledCost("r64"); got != thuong*4 {
		t.Fatalf("tiền có hệ số 4 = %d, muốn %d (gấp bốn lần %d)", got, thuong*4, thuong)
	}
}

// TestKhongCoHeSoThiKhongDoiGi canh phần tử trung hoà.
func TestKhongCoHeSoThiKhongDoiGi(t *testing.T) {
	h := newHarness(t)
	h.chayTronMot("r65", "claude:oauth:abc")
	if got := h.settledMultiplier("r65"); got != 1 {
		t.Fatalf("không đặt hệ số nào mà dòng chốt ghi %v, muốn 1", got)
	}
}
