package core

import (
	"database/sql"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// CÒN HẠN MỨC THÌ CHO CHẠY (người vận hành chốt 26/11/2026).
//
// Cổng nhận chỉ hỏi dòng còn chỗ hay không, không giữ trước theo ước tính. Lượt
// đã nhận thì lúc chốt được tính trọn, kể cả khi vượt trần; lượt kế mới bị chặn.
// Bản trước giữ trước một con số ước lượng và đòi dòng có đủ chỗ cho nó, nên
// key còn hạn mức thật bị từ chối khi ước lượng lớn hơn phần còn lại.

const thânXong = `{"usage":{"input_tokens":100,"output_tokens":50},"content":[{"type":"text","text":"xong"}]}`

// Giá thử: vào 1$/Mtok, ra 10$/Mtok, nên lượt 100 vào + 50 ra tốn 600 micro.
const giáMộtLượt = 600

func (h *harness) lineID(dimension string) string {
	h.t.Helper()
	var id string
	if err := h.db.SQL().QueryRow(
		`SELECT id FROM key_packages WHERE key_id = ? AND dimension = ?`, h.keyID, dimension).Scan(&id); err != nil {
		h.t.Fatalf("đọc dòng %s: %v", dimension, err)
	}
	return id
}

// ledgerOf cộng sổ của một dòng trên trục used. Bất biến: bằng used_amount.
func (h *harness) ledgerOf(lineID string) int64 {
	h.t.Helper()
	var sum int64
	if err := h.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(delta),0) FROM quota_ledger
		 WHERE key_package_id = ? AND action IN ('hold','settle','refund','release','interrupted','usage','admin_reset')`,
		lineID).Scan(&sum); err != nil {
		h.t.Fatalf("cộng sổ dòng %s: %v", lineID, err)
	}
	return sum
}

func (h *harness) chạyMộtLượt(id string) {
	h.t.Helper()
	if raw := h.admit(id, false, `{"messages":[]}`); đãChặn(raw) {
		h.t.Fatalf("lượt %s bị chặn: %s", id, raw)
	}
	h.picked(id, "cred-thu")
	h.body(id, 200, thânXong)
}

func TestConHanMucThiChoChayVaLuotCuoiDuocTinhTron(t *testing.T) {
	h := newHarness(t)
	// Trần 300 micro, nhỏ hơn giá một lượt: bản giữ trước từ chối ngay lượt đầu.
	h.attachCredit(300)

	h.chạyMộtLượt("r1")
	dòng, có := h.settlement("r1", money.AttemptKeyServed)
	if !có {
		t.Fatal("lượt một không có dòng chốt")
	}
	if dòng.CostMicro != giáMộtLượt || dòng.ChargedQuota != giáMộtLượt || dòng.Uncovered != 0 {
		t.Fatalf("dòng chốt: giá %d, gói trả %d, nợ %d; muốn %d / %d / 0",
			dòng.CostMicro, dòng.ChargedQuota, dòng.Uncovered, giáMộtLượt, giáMộtLượt)
	}
	id := h.lineID(plans.DimensionCredit)
	if used := h.usedAmount(); used != giáMộtLượt {
		t.Fatalf("dòng đã dùng %d, muốn %d (vượt trần 300)", used, giáMộtLượt)
	}
	if sổ := h.ledgerOf(id); sổ != giáMộtLượt {
		t.Fatalf("tổng sổ dòng %d, muốn bằng phần đã dùng %d", sổ, giáMộtLượt)
	}
	if st := h.holdStatus("r1"); st != "settled" {
		t.Fatalf("phần giữ chỗ còn %q, muốn settled", st)
	}

	// Dòng đã hết chỗ: lượt kế bị chặn.
	if raw := h.admit("r2", false, `{"messages":[]}`); !đãChặn(raw) {
		t.Fatalf("dòng đã vượt trần mà lượt kế vẫn qua: %s", raw)
	}
}

// Dòng CÒN đúng một đơn vị vẫn cho chạy; dòng chạm trần thì chặn.
func TestCongNhanChiHoiDongConChoKhong(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000)
	id := h.lineID(plans.DimensionCredit)
	if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = 999 WHERE id = ?`, id); err != nil {
		t.Fatalf("đặt phần đã dùng: %v", err)
	}
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("dòng còn 1 micro mà bị chặn: %s", raw)
	}
	if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = 1000 WHERE id = ?`, id); err != nil {
		t.Fatalf("đặt phần đã dùng: %v", err)
	}
	if raw := h.admit("r2", false, `{"messages":[]}`); !đãChặn(raw) {
		t.Fatalf("dòng đã chạm trần mà vẫn qua: %s", raw)
	}
}

// Cổng nhận không trừ gì trước, và không ghi dòng giữ chỗ nào.
func TestCongNhanKhongTruTruoc(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("lượt bị chặn: %s", raw)
	}
	if used := h.usedAmount(); used != 0 {
		t.Fatalf("cổng nhận đã trừ trước %d", used)
	}
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM hold_lines WHERE request_id = 'r1'`).Scan(&n); err != nil {
		t.Fatalf("đếm dòng giữ chỗ: %v", err)
	}
	if n != 0 {
		t.Fatalf("cổng nhận ghi %d dòng giữ chỗ", n)
	}
}

// Mọi dòng của nhóm nhận phần của nó, mỗi dòng theo đơn vị của chính nó.
func TestMoiDongCuaNhomDuocTinhTheoDonViRieng(t *testing.T) {
	h := newHarness(t)
	tiền, token, lượt := int64(1_000_000), int64(1_000_000), int64(10)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tiền},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &token},
		plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &lượt},
	)
	h.chạyMộtLượt("r1")
	dòng, _ := h.settlement("r1", money.AttemptKeyServed)
	if got := h.usedByDimension(plans.DimensionCredit); got != dòng.CostMicro {
		t.Fatalf("dòng tiền nhận %d, muốn %d", got, dòng.CostMicro)
	}
	if got := h.usedByDimension(plans.DimensionToken); got != dòng.TotalTokens {
		t.Fatalf("dòng token nhận %d, muốn %d", got, dòng.TotalTokens)
	}
	if got := h.usedByDimension(plans.DimensionRequest); got != 1 {
		t.Fatalf("dòng lượt nhận %d, muốn 1", got)
	}
}

// LƯỢT ĐANG BAY LÚC NÂNG BẢN mang phần giữ chỗ kiểu cũ: lúc chốt trả lại đúng
// phần đã giữ rồi cộng mức dùng thật, nên dòng chỉ còn đúng phần đã dùng.
func TestPhanGiuChoKieuCuDuocHoanTruocKhiTinh(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("lượt bị chặn: %s", raw)
	}
	id := h.lineID(plans.DimensionCredit)
	// Dựng lại đúng thứ bản cũ để lại: dòng giữ chỗ, phần đã dùng và dòng sổ.
	const giữ = 40_000
	if err := h.db.Tx(func(tx *sql.Tx) error {
		if _, err := plans.ConsumeTxAs(tx, plans.MoveInput{KeyPackageID: id, KeyID: h.keyID,
			RequestID: "r1", Action: plans.ActionHold, Delta: giữ, Actor: "request"}); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold_lines (request_id, key_package_id, dimension, amount)
			VALUES ('r1', ?, 'credit', ?)`, id, giữ)
		return err
	}); err != nil {
		t.Fatalf("dựng phần giữ chỗ kiểu cũ: %v", err)
	}
	h.picked("r1", "cred-thu")
	h.body("r1", 200, thânXong)
	if used := h.usedAmount(); used != giáMộtLượt {
		t.Fatalf("dòng còn %d sau khi chốt, muốn đúng phần dùng thật %d", used, giáMộtLượt)
	}
	if sổ := h.ledgerOf(id); sổ != giáMộtLượt {
		t.Fatalf("tổng sổ %d, muốn %d", sổ, giáMộtLượt)
	}
}

// Phần giữ chỗ kiểu cũ của một lượt không phục vụ được gì thì hoàn trọn.
func TestPhanGiuChoKieuCuCuaLuotHongDuocHoanTron(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("lượt bị chặn: %s", raw)
	}
	id := h.lineID(plans.DimensionCredit)
	const giữ = 40_000
	if err := h.db.Tx(func(tx *sql.Tx) error {
		if _, err := plans.ConsumeTxAs(tx, plans.MoveInput{KeyPackageID: id, KeyID: h.keyID,
			RequestID: "r1", Action: plans.ActionHold, Delta: giữ, Actor: "request"}); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold_lines (request_id, key_package_id, dimension, amount)
			VALUES ('r1', ?, 'credit', ?)`, id, giữ)
		return err
	}); err != nil {
		t.Fatalf("dựng phần giữ chỗ kiểu cũ: %v", err)
	}
	h.complete("r1", "failed", 500, "upstream lỗi")
	if used := h.usedAmount(); used != 0 {
		t.Fatalf("lượt hỏng mà dòng còn %d", used)
	}
	if st := h.holdStatus("r1"); st != "released" {
		t.Fatalf("phần giữ chỗ %q, muốn released", st)
	}
}

// Admin gỡ gói giữa lúc lượt đang chạy: lượt đã phục vụ vẫn phải đáp xuống
// đâu đó, và không được ghi vào dòng đã gỡ.
func TestGoGoiGiuaLuotThiTinhSangGoiKe(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	đầu := h.lineID(plans.DimensionCredit)
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("lượt bị chặn: %s", raw)
	}
	var nhómĐầu string
	if err := h.db.SQL().QueryRow(`SELECT group_id FROM key_packages WHERE id = ?`, đầu).Scan(&nhómĐầu); err != nil {
		t.Fatalf("đọc nhóm: %v", err)
	}
	if err := plans.Remove(h.db, h.keyID, nhómĐầu); err != nil {
		t.Fatalf("gỡ gói: %v", err)
	}
	h.attachCredit(2_000_000)
	h.picked("r1", "cred-thu")
	h.body("r1", 200, thânXong)
	var dùngĐầu, dùngKế int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE id = ?`, đầu).Scan(&dùngĐầu); err != nil {
		t.Fatalf("đọc dòng đầu: %v", err)
	}
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND total_amount = 2000000`,
		h.keyID).Scan(&dùngKế); err != nil {
		t.Fatalf("đọc dòng kế: %v", err)
	}
	if dùngĐầu != 0 || dùngKế != giáMộtLượt {
		t.Fatalf("gói đã gỡ nhận %d, gói kế nhận %d; muốn 0 và %d", dùngĐầu, dùngKế, giáMộtLượt)
	}

}

// Lúc chốt, tiền vào ĐÚNG nhóm đã nhận lượt ở cổng nhận, không phải nhóm đầu
// tiên còn chỗ. Ở đây nhóm đầu bị gate model của nó chặn nên nhóm sau nhận
// lượt; chốt vào nhóm đầu là tiêu hạn mức của một gói không phục vụ lượt này.
func TestChotVaoDungNhomDaNhanLuot(t *testing.T) {
	h := newHarness(t)
	đầu, sau := int64(1_000_000), int64(2_000_000)
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines:     []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &đầu}},
		PkgModels: []string{"model-khac"}, CreatedBy: "thu",
	}); err != nil {
		t.Fatalf("gắn gói đầu: %v", err)
	}
	h.attachCredit(sau)
	h.chạyMộtLượt("r1")
	var dùngĐầu, dùngSau int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND total_amount = ?`,
		h.keyID, đầu).Scan(&dùngĐầu); err != nil {
		t.Fatalf("đọc gói đầu: %v", err)
	}
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND total_amount = ?`,
		h.keyID, sau).Scan(&dùngSau); err != nil {
		t.Fatalf("đọc gói sau: %v", err)
	}
	if dùngĐầu != 0 || dùngSau != giáMộtLượt {
		t.Fatalf("gói đầu (bị gate chặn) nhận %d, gói sau nhận %d; muốn 0 và %d", dùngĐầu, dùngSau, giáMộtLượt)
	}
}
