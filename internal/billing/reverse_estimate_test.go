package billing

import (
	"testing"
)

// SỐ THẬT VỀ SAU KHI ƯỚC LƯỢNG ĐÃ THU → hoàn đúng phần đã lấy, đúng MỘT lần.
//
// Đây là chiều chính của lỗi thu hai lần trên hệ thật: đường stream gọi
// request.complete trước rồi mới publish usage (trễ tới 32 giây), nên cửa ước lượng
// gần như luôn thu trước. Đo sau bản khoá charge_claims ngày 2026-09-06: vẫn
// 9/241 request mang cả hai hàng billed.
func TestReverseRefundsEstimatedChargeWhenHostArrivesLate(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-rev", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-rev", key)

	// Plugin thu trước theo số tự đếm — đúng trình tự thật của request.complete.
	if _, errEst := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 800), "req-rev"); errEst != nil {
		t.Fatalf("charge estimated: %v", errEst)
	}
	usedAfterEstimate := packageUsed(t, db, pkg.ID)
	if usedAfterEstimate == 0 {
		t.Fatalf("điều kiện test: ước lượng phải đã trừ gói, mà used = 0")
	}

	// Số thật của host về sau.
	if _, errHost := Charge(db, tokenUsage(key.ID, "openai:api:a1", 800)); errHost != nil {
		t.Fatalf("charge host: %v", errHost)
	}
	if errReverse := ReverseEstimatedCharge(db, "req-rev"); errReverse != nil {
		t.Fatalf("reverse: %v", errReverse)
	}

	// Gói phải về đúng mức của MỘT lần thu: phần ước lượng đã trả lại.
	if got := packageUsed(t, db, pkg.ID); got >= usedAfterEstimate {
		t.Fatalf("gói không được hoàn: trước reverse used = %d, sau reverse used = %d",
			usedAfterEstimate, got)
	}

	// Hàng ước lượng bị hạ đúng một lần.
	var billed, cost int64
	if errRow := db.SQL().QueryRow(`
		SELECT billed, cost FROM usage_records
		 WHERE request_id = 'req-rev' AND ref_id LIKE 'estimate:%'`).
		Scan(&billed, &cost); errRow != nil {
		t.Fatalf("đọc hàng ước lượng: %v", errRow)
	}
	if billed != 0 || cost != 0 {
		t.Errorf("hàng ước lượng vẫn billed=%d cost=%d sau khi hoàn", billed, cost)
	}

	// Hàng của host phải NGUYÊN VẸN — vế hoàn không được đụng vào số đo.
	var hostCost int64
	if errRow := db.SQL().QueryRow(`
		SELECT cost FROM usage_records
		 WHERE request_id = 'req-rev' AND ref_id LIKE 'usage:%' AND input_tokens > 0`).
		Scan(&hostCost); errRow != nil {
		t.Fatalf("đọc hàng host: %v", errRow)
	}
	if hostCost <= 0 {
		t.Errorf("hàng host cost = %d — số đo không được mất", hostCost)
	}

	// Cột cost của HÀNG LOG không được kiểm ở đây: nó do tầng plugin ghi
	// (chargeRecoveredRow → SetRecoveredCost, và AttachUsage cho phần host), nên
	// trong test của gói billing nó vẫn là 0. Vế trừ lại chỉ được phép KHÔNG làm nó
	// âm — luật đầy đủ được đo ở test đầu-cuối bên gói plugin.
	var logCost int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(cost,0) FROM request_logs WHERE request_id = 'req-rev'`).
		Scan(&logCost); errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if logCost < 0 {
		t.Errorf("cost hàng log = %d, không được âm", logCost)
	}
}

// GỌI HAI LẦN CHỈ HOÀN MỘT LẦN — idempotent nhờ câu hạ hàng chỉ khớp khi billed = 1.
// Hai usage record của host có thể về song song cho một request retry.
func TestReverseIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-rev-2", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-rev-2", key)
	if _, errEst := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 800), "req-rev-2"); errEst != nil {
		t.Fatalf("charge estimated: %v", errEst)
	}
	if errReverse := ReverseEstimatedCharge(db, "req-rev-2"); errReverse != nil {
		t.Fatalf("reverse lần 1: %v", errReverse)
	}
	afterFirst := packageUsed(t, db, pkg.ID)
	if errReverse := ReverseEstimatedCharge(db, "req-rev-2"); errReverse != nil {
		t.Fatalf("reverse lần 2: %v", errReverse)
	}
	if got := packageUsed(t, db, pkg.ID); got != afterFirst {
		t.Fatalf("reverse lần 2 làm gói đổi tiếp: %d -> %d", afterFirst, got)
	}
}

// KHÔNG CÓ HÀNG ƯỚC LƯỢNG THÌ KHÔNG LÀM GÌ — usage của host cho request chưa từng
// được ước lượng phải đi qua nguyên vẹn.
func TestReverseNoopWithoutEstimatedRow(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-rev-3", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-rev-3", key)
	if _, errHost := Charge(db, tokenUsage(key.ID, "openai:api:a1", 800)); errHost != nil {
		t.Fatalf("charge host: %v", errHost)
	}
	before := packageUsed(t, db, pkg.ID)
	if errReverse := ReverseEstimatedCharge(db, "req-rev-3"); errReverse != nil {
		t.Fatalf("reverse: %v", errReverse)
	}
	if got := packageUsed(t, db, pkg.ID); got != before {
		t.Fatalf("reverse đụng vào request không có hàng ước lượng: %d -> %d", before, got)
	}
}

// ĐƯỜNG VÍ: hoàn thẳng micro-credit về ví user, có dòng sổ để đọc.
func TestReverseRefundsWalletPath(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if _, errWallet := db.SQL().Exec(
		`UPDATE users SET balance = 500_000_000 WHERE id = ?`, key.UserID); errWallet != nil {
		t.Fatalf("nạp ví: %v", errWallet)
	}
	if _, errFlag := db.SQL().Exec(
		`UPDATE keys SET overflow_to_wallet = 1 WHERE id = ?`, key.ID); errFlag != nil {
		t.Fatalf("bật tràn ví: %v", errFlag)
	}

	registerAttempt(t, db, "req-rev-w", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-rev-w", key)
	// Cạn mọi gói để đường thu rơi về ví.
	if _, errDrain := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = COALESCE(total_amount, used_amount),
		 status = CASE WHEN total_amount IS NULL THEN status ELSE 'exhausted' END
		 WHERE key_id = ?`, key.ID); errDrain != nil {
		t.Fatalf("cạn gói: %v", errDrain)
	}

	if _, errEst := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 800), "req-rev-w"); errEst != nil {
		t.Fatalf("charge estimated: %v", errEst)
	}
	var balAfterEstimate int64
	if errRow := db.SQL().QueryRow(
		`SELECT balance FROM users WHERE id = ?`, key.UserID).Scan(&balAfterEstimate); errRow != nil {
		t.Fatalf("đọc ví: %v", errRow)
	}

	if errReverse := ReverseEstimatedCharge(db, "req-rev-w"); errReverse != nil {
		t.Fatalf("reverse: %v", errReverse)
	}
	var balAfterReverse int64
	if errRow := db.SQL().QueryRow(
		`SELECT balance FROM users WHERE id = ?`, key.UserID).Scan(&balAfterReverse); errRow != nil {
		t.Fatalf("đọc ví: %v", errRow)
	}
	if balAfterReverse <= balAfterEstimate {
		t.Fatalf("ví không được hoàn: %d -> %d", balAfterEstimate, balAfterReverse)
	}
	var ledger int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM credit_ledger
		 WHERE ref_id = 'reverse-estimate:req-rev-w'`).Scan(&ledger); errRow != nil {
		t.Fatalf("đọc sổ: %v", errRow)
	}
	if ledger != 1 {
		t.Errorf("dòng sổ hoàn = %d, muốn 1", ledger)
	}
}

// HOÀN THEO ĐƠN VỊ, KHÔNG THEO TIỀN.
//
// Với gói đo bằng REQUEST, một request trừ đúng 1 đơn vị trong khi cost là hàng trăm
// nghìn micro. Hoàn theo cost ở đó là trả lại gấp hàng trăm nghìn lần số đã lấy —
// biến lỗi thu hai lần thành đường cho hạn mức tự sinh ra.
//
// Test dùng gói 'request' chính vì thế: ở gói 'credit' hai con số tình cờ bằng nhau
// nên mọi phép hoàn sai đều lọt.
func TestReverseRefundsUnitsNotCost(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyWithRequestPackage(t, db, 100)

	// NỀN PHẢI ĐỦ CAO ĐỂ SÀN KHÔNG CHE LỖI. refundSQL dùng MAX(used_amount - ?, 0):
	// nếu gói chỉ mới dùng 1 đơn vị thì hoàn 1 hay hoàn 5.000 đều ra 0, và một phép
	// hoàn sai gấp nghìn lần vẫn đọc như đúng. Chạy trước 20 request thật để nền lên
	// 20, rồi mới đo — sai số khi đó lộ ra thành số âm bị kẹp về 0.
	for i := range 20 {
		rid := "req-rev-unit-bg" + string(rune('a'+i))
		registerAttempt(t, db, rid, key.ID, "openai:api:a1")
		mustPlaceHold(t, db, rid, key)
		if _, errBg := Charge(db, tokenUsage(key.ID, "openai:api:a1", 800)); errBg != nil {
			t.Fatalf("nền %d: %v", i, errBg)
		}
	}

	registerAttempt(t, db, "req-rev-unit", key.ID, "openai:api:a1")
	// Mốc đo TRƯỚC PlaceHold: hold trừ trước 1 đơn vị của gói, nên đo sau hold thì
	// phần settle của ChargeEstimated không làm used_amount đổi và test tưởng là
	// "ước lượng không thu gì".
	usedBefore := usedByKey(t, db, key.ID)
	mustPlaceHold(t, db, "req-rev-unit", key)

	if _, errEst := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 800), "req-rev-unit"); errEst != nil {
		t.Fatalf("charge estimated: %v", errEst)
	}
	usedAfterEstimate := usedByKey(t, db, key.ID)
	if usedAfterEstimate <= usedBefore {
		t.Fatalf("điều kiện test: ước lượng phải trừ gói, %d -> %d", usedBefore, usedAfterEstimate)
	}

	var cost, units int64
	if errRow := db.SQL().QueryRow(`
		SELECT cost, charged_units FROM usage_records
		 WHERE request_id = 'req-rev-unit' AND ref_id LIKE 'estimate:%'`).
		Scan(&cost, &units); errRow != nil {
		t.Fatalf("đọc hàng ước lượng: %v", errRow)
	}
	if cost == units {
		t.Fatalf("điều kiện test không thành: cost(%d) == units(%d), không phân biệt được"+
			" hoàn theo tiền với hoàn theo đơn vị", cost, units)
	}

	if errReverse := ReverseEstimatedCharge(db, "req-rev-unit"); errReverse != nil {
		t.Fatalf("reverse: %v", errReverse)
	}
	usedAfterReverse := usedByKey(t, db, key.ID)
	if usedAfterReverse != usedBefore {
		t.Fatalf("hoàn sai số: used %d -> %d -> %d, muốn về đúng %d"+
			" (hoàn theo cost=%d thay vì units=%d sẽ vượt xuống 0)",
			usedBefore, usedAfterEstimate, usedAfterReverse, usedBefore, cost, units)
	}
}
