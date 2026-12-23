package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Đơn giá thử: 1 token vào giá 1 micro, 1 token ra giá 10 micro, đọc đệm 0,1
// micro. Mọi con số dưới đây tính được bằng tay từ ba số đó.

func TestLuongChotNgayTaiKhungKetThuc(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r1", true, `{"messages":[{"role":"user","content":"xin chào"}]}`)
	h.picked("r1", "claude:oauth:abc")
	h.chunk("r1", 0, frameStart(1000, 0))
	h.chunk("r1", 1, frameText("chào bạn"))
	h.chunk("r1", 2, frameDelta(200))
	h.chunk("r1", 3, frameStop)

	row := h.requestRow("r1")
	if !row.HasFinal {
		t.Fatal("khung kết thúc đã đi qua mà request vẫn chưa chốt")
	}
	if row.Outcome != "ok" {
		t.Fatalf("kết quả = %q, muốn ok", row.Outcome)
	}
	if row.ErrorCode != "" {
		t.Fatalf("request thành công vẫn mang mã lỗi %q", row.ErrorCode)
	}
	if row.FinalizedBy != request.ByFinalFrame {
		t.Fatalf("chốt tại %q, muốn %q", row.FinalizedBy, request.ByFinalFrame)
	}

	s, ok := h.settlement("r1", money.AttemptKeyServed)
	if !ok {
		t.Fatal("không có dòng chốt cho lượt đã phục vụ")
	}
	if s.Kind != money.KindServed {
		t.Fatalf("loại dòng chốt = %q, muốn %q", s.Kind, money.KindServed)
	}
	// 1.000 token vào × 1 + 200 token ra × 10 = 3.000 micro.
	if s.CostMicro != 3000 {
		t.Fatalf("tiền = %d micro, muốn 3000", s.CostMicro)
	}
	// Hai con số này lệch nhau là dấu hiệu tiền chốt sau khi log đã hiện.
	if row.FinalizedAt != s.SettledAt {
		t.Fatalf("mốc chốt log %d khác mốc chốt tiền %d", row.FinalizedAt, s.SettledAt)
	}
	if got := h.holdStatus("r1"); got != "settled" {
		t.Fatalf("phần giữ chỗ ở trạng thái %q, muốn settled", got)
	}
	if got := h.viewCost("r1"); got != 3000 {
		t.Fatalf("khung nhìn trả %d micro, muốn 3000", got)
	}
}

func TestLuotKetThucVeSauKhongDoiDuocGiNua(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r2", true, `{"messages":[]}`)
	h.chunk("r2", 0, frameStart(500, 0))
	h.chunk("r2", 1, frameDelta(100))
	h.chunk("r2", 2, frameStop)

	before := h.requestRow("r2")
	beforeSettle, _ := h.settlement("r2", money.AttemptKeyServed)
	beforeUsed := h.usedAmount()

	// Máy chủ báo thất bại SAU khi khung kết thúc đã chốt. Không được đổi gì.
	h.complete("r2", "failed", 500, "nhà cung cấp lỗi")

	after := h.requestRow("r2")
	afterSettle, _ := h.settlement("r2", money.AttemptKeyServed)
	if after != before {
		t.Fatalf("hàng request đổi sau khi đã chốt: %+v rồi %+v", before, after)
	}
	if afterSettle != beforeSettle {
		t.Fatalf("dòng chốt đổi sau khi đã chốt: %+v rồi %+v", beforeSettle, afterSettle)
	}
	if got := h.usedAmount(); got != beforeUsed {
		t.Fatalf("hạn mức đã dùng đổi từ %d thành %d sau khi đã chốt", beforeUsed, got)
	}
	if n := h.countSettlements("r2"); n != 1 {
		t.Fatalf("có %d dòng chốt, muốn đúng 1", n)
	}
}

func TestDaTraChuRoiMoiDutThiVanTinhTien(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r3", true, `{"messages":[]}`)
	h.chunk("r3", 0, frameStart(400, 0))
	h.chunk("r3", 1, frameText("một phần câu trả lời"))
	h.chunk("r3", 2, frameDelta(50))
	// Không có khung kết thúc: người gọi đóng kết nối giữa chừng.
	h.complete("r3", "canceled", 0, "client đóng kết nối")

	row := h.requestRow("r3")
	if row.Outcome != "canceled" {
		t.Fatalf("kết quả = %q, muốn canceled", row.Outcome)
	}
	if row.ErrorCode != "interrupted_after_output" {
		t.Fatalf("mã lỗi = %q, muốn interrupted_after_output", row.ErrorCode)
	}
	s, ok := h.settlement("r3", money.AttemptKeyServed)
	if !ok {
		t.Fatal("thiếu dòng chốt")
	}
	if s.Kind != money.KindInterrupted {
		t.Fatalf("loại dòng chốt = %q, muốn %q", s.Kind, money.KindInterrupted)
	}
	// 400 × 1 + 50 × 10 = 900 micro. Đã phục vụ thì phải thu.
	if s.CostMicro != 900 {
		t.Fatalf("tiền = %d micro, muốn 900", s.CostMicro)
	}
	if s.ChargedQuota != 900 {
		t.Fatalf("thu từ hạn mức = %d, muốn 900", s.ChargedQuota)
	}
}

func TestChuaTraChuNaoThiHoanNguyen(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r4", true, `{"messages":[]}`)
	// Cổng nhận không trừ trước gì (còn hạn mức thì cho chạy), nhưng vẫn ghi
	// hàng giữ chỗ để biết gói nào nhận lượt; lượt không phục vụ phải đóng nó.
	if got := h.usedAmount(); got != 0 {
		t.Fatalf("cổng nhận đã trừ trước %d", got)
	}
	if got := h.holdStatus("r4"); got != "open" {
		t.Fatalf("phần giữ chỗ ở trạng thái %q lúc nhận, muốn open", got)
	}
	h.complete("r4", "canceled", 0, "client đóng kết nối")

	row := h.requestRow("r4")
	if row.ErrorCode != "client_canceled" {
		t.Fatalf("mã lỗi = %q, muốn client_canceled", row.ErrorCode)
	}
	s, ok := h.settlement("r4", money.AttemptKeyServed)
	if !ok {
		t.Fatal("thiếu dòng chốt")
	}
	if s.Kind != money.KindReleased || s.CostMicro != 0 {
		t.Fatalf("dòng chốt = %q tiền %d, muốn released và 0", s.Kind, s.CostMicro)
	}
	if got := h.usedAmount(); got != 0 {
		t.Fatalf("hạn mức đã dùng = %d sau khi hoàn nguyên, muốn 0", got)
	}
	if got := h.holdStatus("r4"); got != "released" {
		t.Fatalf("phần giữ chỗ ở trạng thái %q, muốn released", got)
	}
}

func TestDuongKhongPhaiLuongChotTaiThanDayDu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r5", false, `{"messages":[]}`)
	h.body("r5", 200, `{"usage":{"input_tokens":800,"output_tokens":300},"content":[{"type":"text","text":"xong"}]}`)

	row := h.requestRow("r5")
	if row.FinalizedBy != request.ByBody {
		t.Fatalf("chốt tại %q, muốn %q", row.FinalizedBy, request.ByBody)
	}
	if row.Outcome != "ok" {
		t.Fatalf("kết quả = %q, muốn ok", row.Outcome)
	}
	s, _ := h.settlement("r5", money.AttemptKeyServed)
	// 800 × 1 + 300 × 10 = 3.800 micro.
	if s.CostMicro != 3800 {
		t.Fatalf("tiền = %d micro, muốn 3800", s.CostMicro)
	}
}

func TestLuotDemTokenKhongGiuChoKhongTinhTien(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admitCount("r6")

	// Hàng còn mở: kết quả của phép đếm chưa về.
	if row := h.requestRow("r6"); row.HasFinal {
		t.Fatalf("lượt đếm đã đóng ngay ở cửa vào: %+v", row)
	}
	h.khôngTínhTiền("r6")

	// Máy chủ trả lời đúng hình dạng thật của một request thật.
	h.body("r6", 200, `{"input_tokens":8538}`)
	h.complete("r6", "succeeded", 200, "")

	row := h.requestRow("r6")
	if row.Outcome != "ok" || row.ErrorCode != "" || row.FinalizedBy != "body" {
		t.Fatalf("lượt đếm = %+v, muốn ok, không mã lỗi, đóng tại body", row)
	}
	c := h.countRow("r6")
	if c.HTTPStatus != 200 || c.Tokens == nil || *c.Tokens != 8538 {
		t.Fatalf("mã HTTP %d, số %v; muốn 200 và 8538", c.HTTPStatus, c.Tokens)
	}
	h.khôngTínhTiền("r6")
	if n := h.engine.InFlight(); n != 0 {
		t.Errorf("còn %d request trong bộ nhớ, muốn 0", n)
	}
}

func TestLuotKhacBiNgatDuocChotRieng(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r7", true, `{"messages":[]}`)
	h.picked("r7", "claude:oauth:B")
	h.chunk("r7", 0, frameStart(100, 0))
	h.chunk("r7", 1, frameDelta(20))
	h.chunk("r7", 2, frameStop)

	costServed, _ := h.settlement("r7", money.AttemptKeyServed)

	// Máy chủ báo về một lượt KHÁC, trên credential khác, đã trả chữ rồi hỏng.
	h.usage("claude:oauth:A", true, 500, 60, "")

	if n := h.countSettlements("r7"); n != 2 {
		t.Fatalf("có %d dòng chốt, muốn 2 (một đã phục vụ, một bị ngắt)", n)
	}
	after, _ := h.settlement("r7", money.AttemptKeyServed)
	if after != costServed {
		t.Fatal("dòng chốt của lượt đã phục vụ bị sửa khi bản ghi mức dùng về")
	}
	// Khung nhìn phải cộng cả hai dòng: 100×1+20×10 = 300, cộng 500×1+60×10 = 1.100.
	if got := h.viewCost("r7"); got != 300+1100 {
		t.Fatalf("khung nhìn trả %d micro, muốn %d", got, 300+1100)
	}
}

func TestCungCredentialThiChiDoiChieuChuKhongThuThem(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r8", true, `{"messages":[]}`)
	h.picked("r8", "claude:oauth:A")
	h.chunk("r8", 0, frameStart(100, 0))
	h.chunk("r8", 1, frameDelta(20))
	h.chunk("r8", 2, frameStop)

	h.usage("claude:oauth:A", true, 100, 20, "")

	if n := h.countSettlements("r8"); n != 1 {
		t.Fatalf("có %d dòng chốt, muốn đúng 1", n)
	}
}

func TestHetHanMucThiTuChoiNgayTaiCua(t *testing.T) {
	h := newHarness(t)
	// Dòng đã dùng chạm trần. Dòng còn dù chỉ một micro thì vẫn cho chạy
	// (còn hạn mức thì cho chạy), nên ca "hết hạn mức" phải là dòng đã chạm trần.
	h.attachCredit(1)
	if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = 1 WHERE key_id = ?`, h.keyID); err != nil {
		t.Fatalf("đẩy dòng chạm trần: %v", err)
	}

	raw := h.admit("r9", true, `{"messages":[]}`)
	if !đãChặn(raw) {
		t.Fatal("hết hạn mức mà request vẫn đi tiếp")
	}
	row := h.requestRow("r9")
	if row.Outcome != "failed" || row.ErrorCode != "quota_exhausted" {
		t.Fatalf("kết quả %q mã %q, muốn failed và quota_exhausted", row.Outcome, row.ErrorCode)
	}
	if n := h.countSettlements("r9"); n != 0 {
		t.Fatalf("lần từ chối sinh %d dòng chốt, muốn 0", n)
	}
}

// TestModelChuaCoGiaThiPhucVuMienPhi canh quyết định đã chốt: một model chưa
// ai niêm yết giá thì ĐI TIẾP chứ không bị chặn, nhưng không lượt nào được đi
// qua mà không để lại dấu.
//
// Ba dấu vết phải cùng có mặt: hàng trong bảng chưa có giá để người vận hành
// còn việc mà làm, số tiền bằng không trên dòng chốt, và xuất xứ ghi thẳng
// trong ảnh chụp đơn giá. Thiếu dấu thứ ba thì một dòng 0 đồng không phân biệt
// được với một lỗi tính tiền.
//
// Và hạn mức đo bằng TOKEN vẫn phải bị trừ: miễn phí nghĩa là không thu tiền,
// không phải không tính token. Model miễn phí vẫn đốt token thật ở nhà cung cấp.
func TestModelChuaCoGiaThiPhucVuMienPhi(t *testing.T) {
	h := newHarness(t)
	credit, tokenTotal := int64(10_000_000), int64(1_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)

	const model = "model-la-chua-ai-niem-yet"
	payload := mustJSON(t, map[string]any{
		"RequestID": "r10", "SourceFormat": "claude",
		"Model": model, "RequestedModel": model,
		"Stream": true, "Body": []byte(`{}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID, "request_path": "/v1/messages",
		},
	})
	raw, err := h.engine.Admit(payload)
	if err != nil {
		t.Fatalf("cổng vào: %v", err)
	}
	if đãChặn(raw) {
		t.Fatalf("model chưa có giá vẫn bị chặn ở cửa: %s", raw)
	}

	h.picked("r10", "claude:oauth:abc")
	h.chunk("r10", 0, frameStart(1000, 0))
	h.chunk("r10", 1, frameText("chào bạn"))
	h.chunk("r10", 2, frameDelta(200))
	h.chunk("r10", 3, frameStop)

	row := h.requestRow("r10")
	if row.Outcome != "ok" || row.ErrorCode != "" {
		t.Fatalf("kết quả %q mã %q, muốn ok và không mã lỗi", row.Outcome, row.ErrorCode)
	}

	s, ok := h.settlement("r10", money.AttemptKeyServed)
	if !ok {
		t.Fatal("lượt miễn phí không có dòng chốt; nó vẫn phải để lại một dòng")
	}
	if s.CostMicro != 0 || s.ChargedWallet != 0 || s.ChargedQuota != 0 || s.Uncovered != 0 {
		t.Fatalf("lượt miễn phí thu tiền: %+v", s)
	}

	var rateJSON string
	if err := h.db.SQL().QueryRow(
		`SELECT rate_json FROM settlements WHERE request_id = ? AND attempt_key = ?`,
		"r10", money.AttemptKeyServed).Scan(&rateJSON); err != nil {
		t.Fatalf("đọc ảnh chụp đơn giá: %v", err)
	}
	if !strings.Contains(rateJSON, pricing.OriginUnpricedFree) {
		t.Fatalf("ảnh chụp đơn giá không nói vì sao bằng không: %s", rateJSON)
	}

	var hits int64
	if err := h.db.SQL().QueryRow(
		`SELECT hits FROM unpriced_models WHERE model = ?`, model).Scan(&hits); err != nil {
		t.Fatalf("model miễn phí không được ghi vào bảng chưa có giá: %v", err)
	}
	if hits != 1 {
		t.Fatalf("số lần gặp = %d, muốn 1", hits)
	}

	if got := h.usedByDimension(plans.DimensionCredit); got != 0 {
		t.Fatalf("hạn mức tiền bị trừ %d, muốn 0", got)
	}
	if got := h.usedByDimension(plans.DimensionToken); got != 1200 {
		t.Fatalf("hạn mức token trừ %d, muốn 1200", got)
	}
	if got := h.holdStatus("r10"); got != "settled" {
		t.Fatalf("phần giữ chỗ ở trạng thái %q, muốn settled", got)
	}
}

func TestGoiDoBangTokenTruDungDonViCuaNo(t *testing.T) {
	h := newHarness(t)
	total := int64(100_000)
	h.attach(plans.Line{Dimension: plans.DimensionToken, TotalAmount: &total})

	h.admit("r11", true, `{"messages":[]}`)
	h.chunk("r11", 0, frameStart(1000, 0))
	h.chunk("r11", 1, frameDelta(200))
	h.chunk("r11", 2, frameStop)

	// Gói đo bằng token phải bị trừ 1.200 token, KHÔNG phải 3.000 micro tiền.
	if got := h.usedAmount(); got != 1200 {
		t.Fatalf("hạn mức token đã dùng = %d, muốn 1200", got)
	}
	s, _ := h.settlement("r11", money.AttemptKeyServed)
	if s.TotalTokens != 1200 {
		t.Fatalf("tổng token đã chốt = %d, muốn 1200", s.TotalTokens)
	}
}

func TestSoDuLuonBangTongSoCai(t *testing.T) {
	h := newHarness(t)
	// Không gắn gói nào: mọi thứ đi qua ví.
	if _, err := h.db.SQL().Exec(
		`UPDATE keys SET overflow_to_wallet = 1 WHERE id = ?`, h.keyID); err != nil {
		t.Fatalf("bật tính tiếp vào ví: %v", err)
	}
	if _, err := h.db.SQL().Exec(
		`UPDATE users SET balance = 5000000 WHERE id = ?`, h.userID); err != nil {
		t.Fatalf("nạp ví: %v", err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO credit_ledger (user_id, key_id, delta, reason, balance_after, created_at)
		VALUES (?,'',5000000,'recharge',5000000,0)`, h.userID); err != nil {
		t.Fatalf("ghi sổ nạp ví: %v", err)
	}

	for _, id := range []string{"w1", "w2", "w3"} {
		h.admit(id, true, `{"messages":[]}`)
		h.chunk(id, 0, frameStart(1000, 0))
		h.chunk(id, 1, frameDelta(100))
		h.chunk(id, 2, frameStop)
	}

	if h.balance() != h.ledgerSum() {
		t.Fatalf("số dư %d khác tổng sổ cái %d", h.balance(), h.ledgerSum())
	}
	// Mỗi lượt 1.000 × 1 + 100 × 10 = 2.000 micro, ba lượt là 6.000.
	if got := 5_000_000 - h.balance(); got != 6000 {
		t.Fatalf("đã thu %d micro, muốn 6000", got)
	}
}

func TestKhoiDongLaiThiDongRequestConTreo(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r12", true, `{"messages":[]}`)
	h.chunk("r12", 0, frameStart(100, 0))
	// Tiến trình chết ở đây: bộ gom số liệu trong bộ nhớ mất theo.
	h.engine = &request.Engine{
		DB:       h.db,
		Ledger:   money.Ledger{Quota: quotaAdapter{db: h.db}, Wallet: walletAdapter{}},
		Gate:     gateAdapter{db: h.db, served: func(string) (bool, bool) { return true, true }},
		Served:   alwaysServed{},
		Settings: settingsAdapter{db: h.db},
	}

	n, err := h.engine.CloseOrphans()
	if err != nil {
		t.Fatalf("đóng request còn treo: %v", err)
	}
	if n != 1 {
		t.Fatalf("đóng được %d request còn treo, muốn 1", n)
	}
	row := h.requestRow("r12")
	if row.ErrorCode != "plugin_restarted" {
		t.Fatalf("mã lỗi = %q, muốn plugin_restarted", row.ErrorCode)
	}
	if got := h.usedAmount(); got != 0 {
		t.Fatalf("hạn mức chưa được hoàn: còn %d", got)
	}
}

// TestNhomHaiDongPhaiTruDuCaHaiKhiLuotKhacBiNgat canh phép VÀ trên đường chốt
// một lượt bị ngắt, tức đường không có phần giữ chỗ nào để dựa vào.
//
// Một bản trước của hàm đó dừng trừ ngay khi tiền đã đủ, nên trong một nhóm có
// cả dòng đo bằng tiền lẫn dòng đo bằng token, dòng thứ hai không bao giờ bị
// trừ. Nhóm khi đó canh key theo một hạn mức không bao giờ giảm.
func TestNhomHaiDongPhaiTruDuCaHaiKhiLuotKhacBiNgat(t *testing.T) {
	h := newHarness(t)
	credit := int64(10_000_000)
	token := int64(1_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &token},
	)

	h.admit("r13", true, `{"messages":[]}`)
	h.picked("r13", "claude:oauth:B")
	h.chunk("r13", 0, frameStart(100, 0))
	h.chunk("r13", 1, frameDelta(20))
	h.chunk("r13", 2, frameStop)

	usedAfterServed := h.usedAmountOf(plans.DimensionToken)

	// Một lượt KHÁC, trên credential khác, đã trả chữ rồi hỏng: 500 vào, 60 ra.
	h.usage("claude:oauth:A", true, 500, 60, "")

	got := h.usedAmountOf(plans.DimensionToken) - usedAfterServed
	if got != 560 {
		t.Fatalf("dòng đo bằng token bị trừ thêm %d, muốn 560", got)
	}
	s, ok := h.settlement("r13", "claude:oauth:A@0")
	if !ok {
		// Khoá lượt mang mốc thời gian thật, nên tra bằng loại dòng thay vì khoá.
		s = h.settlementByKind("r13", money.KindInterrupted)
	}
	if s.ChargedQuota == 0 {
		t.Fatal("lượt bị ngắt không thu được đồng nào từ hạn mức")
	}
}

// TestNhanRequestChiBangTieuDeKhongCanSieuDuLieu canh đúng lỗi đã lọt ra máy
// thật ở lần triển khai đầu.
//
// Máy chủ KHÔNG chuyển siêu dữ liệu của bước xác thực sang hook nhận request;
// nó chỉ giữ một băm của định danh trong trường nội bộ của nó. Bản đầu của hàm
// nhận request đọc siêu dữ liệu, nên nó không mở được hàng nào cho BẤT KỲ
// request nào. Lỗi lộ ra ở request thật đầu tiên: bảng request trống trong khi
// bảng lượt gọi đã có mười ba hàng.
//
// Các phép kiểm khác đều dựng sẵn siêu dữ liệu, nên không phép nào bắt được.
// Phép kiểm này cố ý KHÔNG gửi siêu dữ liệu nào.
func TestNhanRequestChiBangTieuDeKhongCanSieuDuLieu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admitByHeader("r14")
	h.chunk("r14", 0, frameStart(1000, 0))
	h.chunk("r14", 1, frameDelta(200))
	h.chunk("r14", 2, frameStop)

	row := h.requestRow("r14")
	if !row.HasFinal {
		t.Fatal("request nhận qua tiêu đề không được mở hàng nào")
	}
	if row.Outcome != "ok" {
		t.Fatalf("kết quả = %q, muốn ok", row.Outcome)
	}
	s, ok := h.settlement("r14", money.AttemptKeyServed)
	if !ok || s.CostMicro != 3000 {
		t.Fatalf("dòng chốt = %+v, muốn 3000 micro", s)
	}
}

// TestKhoaMaHoaPhaiDungDangSauKhiKhoiDong canh đúng lỗi đã lọt ra bản chạy
// thật: khoá 64 ký tự hex bị ép kiểu thẳng thành 64 byte, và mọi phép mã hoá
// key đều hỏng trong khi phần còn lại của hệ vẫn chạy bình thường.
//
// Phép kiểm đi qua ĐƯỜNG THẬT: giải khoá đúng như lúc khởi động, rồi sinh một
// key và lộ lại nó.
func TestKhoaMaHoaPhaiDungDangSauKhiKhoiDong(t *testing.T) {
	hexKey := "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	secret, err := crypto.ParseSecret(hexKey)
	if err != nil {
		t.Fatalf("giải khoá cấu hình: %v", err)
	}
	if len(secret) != crypto.SecretBytes {
		t.Fatalf("khoá dài %d byte, muốn %d", len(secret), crypto.SecretBytes)
	}

	h := newHarness(t)
	h.app.Secret = secret
	key, plaintext, err := keys.Create(h.db, secret, keys.CreateInput{
		ID: "k_khoa", UserID: h.userID, ExpiresAt: keys.NeverExpires,
	})
	if err != nil {
		t.Fatalf("sinh key bằng khoá đã giải: %v", err)
	}
	back, err := keys.Reveal(h.db, secret, key.ID)
	if err != nil {
		t.Fatalf("lộ lại key: %v", err)
	}
	if back != plaintext {
		t.Fatal("chuỗi lộ lại khác chuỗi lúc sinh")
	}

	// Ép kiểu thẳng như bản hỏng: phải trả lỗi chứ không lặng lẽ chạy.
	if _, _, err := keys.Create(h.db, []byte(hexKey), keys.CreateInput{
		ID: "k_hong", UserID: h.userID, ExpiresAt: keys.NeverExpires,
	}); err == nil {
		t.Fatal("khoá ép kiểu thẳng lại được nhận; phép canh độ dài đã mất")
	}
}

// TestLuotGoiGhepDuocVeRequestDuTenModelLech canh hai lỗi ghép đã đo trên máy
// thật: 147 trên 152 lượt gọi của một key không ghép được về request nào, nên
// màn hình chuỗi lượt gọi của những request đó trống trơn.
//
// Hai nguyên nhân, và phép kiểm này canh cả hai:
//
//   - credential đã chọn chỉ được ghi xuống lúc CHỐT, mà bản ghi mức dùng
//     thường tới trước lúc đó, nên phép ghép mạnh nhất luôn thấy cột rỗng;
//   - tên model lệch vì khách gọi một tên còn máy chủ giải ra tên khác, và
//     đường dự phòng từ chối ghép khi tên không khớp.
func TestLuotGoiGhepDuocVeRequestDuTenModelLech(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r20", true, `{"messages":[]}`)
	h.picked("r20", "claude:apikey:abc")

	// Credential phải có mặt trong hàng request NGAY, trước khi chốt.
	var stored string
	if err := h.db.SQL().QueryRow(
		`SELECT selected_auth_id FROM requests WHERE request_id = ?`, "r20").Scan(&stored); err != nil {
		t.Fatalf("đọc credential đã chọn: %v", err)
	}
	if stored != "claude:apikey:abc" {
		t.Fatalf("credential trong hàng request = %q, muốn ghi ngay lúc chọn", stored)
	}

	// Bản ghi mức dùng mang TÊN MODEL KHÁC và một credential khác: đường ghép
	// mạnh không dùng được, đường theo tên cũng không, nhưng chỉ có một request
	// trong cửa sổ nên vẫn phải ghép được.
	h.usageModel("claude:apikey:xyz", "mot-ten-model-hoan-toan-khac", 100, 20)

	var method string
	var requestID *string
	if err := h.db.SQL().QueryRow(
		`SELECT request_id, match_method FROM attempts WHERE auth_id = ?`,
		"claude:apikey:xyz").Scan(&requestID, &method); err != nil {
		t.Fatalf("đọc lượt gọi: %v", err)
	}
	if requestID == nil {
		t.Fatal("lượt gọi thành mồ côi dù chỉ có một request trong cửa sổ")
	}
	if *requestID != "r20" {
		t.Fatalf("ghép về %q, muốn r20", *requestID)
	}
	if method != "time_only" {
		t.Fatalf("cách ghép = %q, muốn time_only để soi được", method)
	}
}

// TestGhepBangCredentialThangDuongYeuHon canh thứ tự ưu tiên.
func TestGhepBangCredentialThangDuongYeuHon(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("r21", true, `{"messages":[]}`)
	h.picked("r21", "claude:apikey:dung")
	h.usage("claude:apikey:dung", false, 100, 20, "")

	var method string
	if err := h.db.SQL().QueryRow(
		`SELECT match_method FROM attempts WHERE auth_id = ?`, "claude:apikey:dung").
		Scan(&method); err != nil {
		t.Fatalf("đọc lượt gọi: %v", err)
	}
	if method != "auth_id" {
		t.Fatalf("cách ghép = %q, muốn auth_id", method)
	}
}
