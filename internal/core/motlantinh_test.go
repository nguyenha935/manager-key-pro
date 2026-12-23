package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
)

// MỖI REQUEST CHỈ TÍNH MỘT LẦN, VÀ MỌI GÓI TRỪ THEO ĐÚNG LẦN TÍNH ĐÓ.
//
// Gói credit trừ tiền, gói token trừ token đã nhân hệ số, gói lượt trừ một lượt
// cho cả request. Hai cột billed_tokens và billed_requests của dòng chốt là kết
// quả của lần tính ấy, và trần credential lẫn trần gán trên key đọc lại chúng.
// Bản trước chỉ tiền mới nhân hệ số, và hai trần tự cộng lại token thô.

// billedOf cộng hai cột của lần tính trên mọi dòng chốt của một request.
func (h *harness) billedOf(requestID string) (tokens, requests int64) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(billed_tokens),0), COALESCE(SUM(billed_requests),0)
		  FROM settlements WHERE request_id = ?`, requestID).Scan(&tokens, &requests); err != nil {
		h.t.Fatalf("đọc phần đã tính của %s: %v", requestID, err)
	}
	return tokens, requests
}

// ledgerNetOf cộng mọi dòng sổ hạn mức của một request trên các gói đo bằng
// một đại lượng, tức đúng phần gói ấy đã trừ cho request này.
func (h *harness) ledgerNetOf(requestID, dimension string) int64 {
	h.t.Helper()
	var n int64
	if err := h.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(ql.delta),0) FROM quota_ledger ql
		  JOIN key_packages kp ON kp.id = ql.key_package_id
		 WHERE ql.request_id = ? AND kp.dimension = ?`, requestID, dimension).Scan(&n); err != nil {
		h.t.Fatalf("cộng sổ hạn mức của %s: %v", requestID, err)
	}
	return n
}

// TestMotLanTinhChoMoiGoi là phép kiểm trung tâm: đủ ba tầng hệ số, và gói
// credit, gói token cùng trừ theo một lần tính.
func TestMotLanTinhChoMoiGoi(t *testing.T) {
	h := newHarness(t)
	const authID = "claude:oauth:abc"
	h.setMult(pricing.ScopeProvider, "claude", 7)
	h.setMult(pricing.ScopeUpstream, authID, 2)
	h.setMult(pricing.ScopeKey, h.keyID, 0.5)

	h.chayTronMot("r80", authID)

	s, ok := h.settlement("r80", money.AttemptKeyServed)
	if !ok {
		t.Fatal("request không có dòng chốt")
	}
	// Tiền: 3000 micro ở hệ số 1 (xem TestNhanRequestChiBangTieuDe...), nhân 7.
	if s.CostMicro != 21_000 {
		t.Fatalf("tiền = %d, muốn 21000 (3000 × 7 × 2 × 0,5)", s.CostMicro)
	}
	tokens, requests := h.billedOf("r80")
	if tokens != s.TotalTokens*7 {
		t.Fatalf("token của gói = %d, muốn %d (tổng token %d × 7)", tokens, s.TotalTokens*7, s.TotalTokens)
	}
	if requests != 1 {
		t.Fatalf("lượt của gói = %d, muốn 1", requests)
	}
	if got := h.ledgerNetOf("r80", plans.DimensionToken); got != tokens {
		t.Fatalf("gói token đã trừ %d, dòng chốt ghi %d: hai con số của cùng một lần tính lệch nhau", got, tokens)
	}
	if got := h.ledgerNetOf("r80", plans.DimensionCredit); got != s.CostMicro {
		t.Fatalf("gói credit đã trừ %d, dòng chốt ghi %d", got, s.CostMicro)
	}
}

// TestGoiTokenTruTokenNhanHeSoNhaCungCap là đúng cảnh người vận hành thấy: đặt hệ số nhà
// cung cấp rồi mà gói token trừ y như cũ.
func TestGoiTokenTruTokenNhanHeSoNhaCungCap(t *testing.T) {
	nen := newHarness(t)
	nen.chayTronMot("r81a", "claude:oauth:abc")
	mocNen := nen.ledgerNetOf("r81a", plans.DimensionToken)
	if mocNen <= 0 {
		t.Fatalf("mốc nền = %d, phép kiểm cần một con số dương", mocNen)
	}

	gap := newHarness(t)
	gap.setMult(pricing.ScopeProvider, "claude", 14)
	gap.chayTronMot("r81b", "claude:oauth:abc")

	if got := gap.ledgerNetOf("r81b", plans.DimensionToken); got != mocNen*14 {
		t.Fatalf("gói token trừ %d, muốn %d (%d × 14)", got, mocNen*14, mocNen)
	}
}

// TestMotRequestChiMotLuotDuCoDongBiNgat canh gói lượt: một request là một
// lượt, dù nó chốt thành hai dòng vì có một lượt gọi khác đã trả chữ rồi đứt.
// Bản trước trừ thêm một lượt cho dòng bị ngắt.
//
// Tiền của dòng bị ngắt vẫn phải có chỗ đáp: gói lượt đã tính request này, nên
// nó gánh luôn dòng ấy thay vì đẩy tiền sang ví hay ghi nợ.
func TestMotRequestChiMotLuotDuCoDongBiNgat(t *testing.T) {
	h := newHarness(t)
	luot := int64(100)
	h.attach(plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &luot})

	h.admit("r82", true, `{"messages":[]}`)
	h.picked("r82", "claude:oauth:B")
	h.chunk("r82", 0, frameStart(100, 0))
	h.chunk("r82", 1, frameDelta(20))
	h.chunk("r82", 2, frameStop)
	h.usage("claude:oauth:A", true, 500, 60, "")

	if n := h.countSettlements("r82"); n != 2 {
		t.Fatalf("request có %d dòng chốt, muốn 2 (phục vụ + bị ngắt)", n)
	}
	if got := h.usedAmountOf(plans.DimensionRequest); got != 1 {
		t.Fatalf("gói lượt đã trừ %d, muốn 1 cho một request", got)
	}
	if _, requests := h.billedOf("r82"); requests != 1 {
		t.Fatalf("dòng chốt ghi %d lượt, muốn 1", requests)
	}
	s := h.settlementByKind("r82", money.KindInterrupted)
	if s.CostMicro <= 0 || s.ChargedQuota != s.CostMicro || s.Uncovered != 0 {
		t.Fatalf("dòng bị ngắt: tiền %d, gói gánh %d, nợ %d; muốn gói gánh trọn", s.CostMicro, s.ChargedQuota, s.Uncovered)
	}
}

// TestModelChuaCoGiaVanTruTokenKhiKhongCoHold canh đường không có phần giữ
// chỗ: dòng của một lượt gọi khác trên model chưa có giá.
//
// Bản trước tra giá bằng Resolve nên không chốt dòng ấy, và kể cả chốt thì nó
// bỏ qua mọi phép trừ khi tiền bằng 0. Đường có hold thì vẫn trừ token của
// model miễn phí, tức hai đường một lượt ra hai kết quả.
func TestModelChuaCoGiaVanTruTokenKhiKhongCoHold(t *testing.T) {
	h := newHarness(t)
	token := int64(1_000_000)
	h.attach(plans.Line{Dimension: plans.DimensionToken, TotalAmount: &token})

	h.admit("r83", true, `{"messages":[]}`)
	h.picked("r83", "claude:oauth:B")
	h.chunk("r83", 0, frameStart(100, 0))
	h.chunk("r83", 1, frameDelta(20))
	h.chunk("r83", 2, frameStop)
	truoc := h.usedAmountOf(plans.DimensionToken)

	rec := map[string]any{
		"Provider": "claude", "Model": "mo-hinh-chua-co-gia", "APIKey": h.keyID,
		"AuthID": "claude:oauth:A", "ExecutorType": "ClaudeExecutor", "Failed": true,
		"Failure": map[string]any{"StatusCode": 500, "Body": "đứt giữa chừng"},
		"Detail":  map[string]any{"InputTokens": 500, "OutputTokens": 60, "TotalTokens": 560},
	}
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		t.Fatalf("bản ghi mức dùng: %v", err)
	}

	s := h.settlementByKind("r83", money.KindInterrupted)
	if s.CostMicro != 0 {
		t.Fatalf("model chưa có giá chốt %d micro, muốn 0", s.CostMicro)
	}
	if got := h.usedAmountOf(plans.DimensionToken) - truoc; got != 560 {
		t.Fatalf("gói token trừ thêm %d, muốn 560", got)
	}
}

// TestHaiTranDocDungPhanDaTru canh trần gán trên key: nó đọc phần gói đã trừ
// ở lần tính, nên thấy hệ số. Bản trước tự cộng total_tokens.
func TestHaiTranDocDungPhanDaTru(t *testing.T) {
	h := newHarness(t)
	h.setMult(pricing.ScopeProvider, "claude", 14)
	h.chayTronMot("r84", "claude:oauth:abc")
	tokens, _ := h.billedOf("r84")

	used, err := scheduler.BindingUsage(h.db, h.keyID, scheduler.Binding{
		AccountRef: "claude:oauth:abc", CapDimension: "token",
	})
	if err != nil {
		t.Fatalf("đọc trần gán: %v", err)
	}
	if used != tokens {
		t.Fatalf("trần gán đọc %d, gói đã trừ %d", used, tokens)
	}
	req, err := scheduler.BindingUsage(h.db, h.keyID, scheduler.Binding{
		AccountRef: "claude:oauth:abc", CapDimension: "request",
	})
	if err != nil || req != 1 {
		t.Fatalf("trần gán theo lượt = %d (%v), muốn 1", req, err)
	}
}
