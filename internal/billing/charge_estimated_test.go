package billing

import "testing"

// THU TIỀN CHO SỐ TỰ ĐẾM PHẢI ĐI ĐÚNG REQUEST CỦA NÓ.
//
// Charge của đường host phải đi TÌM chủ, vì pluginapi.UsageRecord không mang
// request_id. Đường tự đếm ĐÃ biết chủ, và việc bắt nó đi tìm lại đã sinh ra hai
// hỏng đo được trên hệ thật 2026-09-02:
//
//   - 42 hàng có số tự đếm nằm trên attempt của REQUEST KHÁC (hàng 83565 mang
//     289.332 token trong khi attempt của chính nó ghi 72.929, hàng 83572 mang
//     đúng cặp ngược lại) — vì attempt của request này đã bị usage 0-token của host
//     claim, nên Claim rơi về hàng đợi theo key;
//   - 178 usage record thu 118.740.500 micro nằm ở ref 'usage:orphan:<ms>', không
//     thuộc request nào — nên cờ billed đọc từ usage_records của chính hàng đã thu
//     tiền vẫn ra 0, và badge "chưa thu được" hiện trên hàng đã thu đủ.

// ChargeEstimated phải ghi usage_records ĐÚNG request, kèm cờ billed thật — đó là
// bảng mà mọi trang đọc để trả lời "đã thu được chưa".
func TestChargeEstimatedWritesBilledUsageOnItsOwnRequest(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)

	// Đúng hình dạng thật: attempt của request này ĐÃ bị usage 0-token của host
	// claim, nên hàng đợi không còn attempt nào cho nó.
	registerAttempt(t, db, "req-est", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-est", key)
	zero := UsageRecord{Provider: "openai", Model: "gpt-4o", APIKey: key.ID,
		AuthID: "openai:api:a1"}
	if _, errZero := Charge(db, zero); errZero != nil {
		t.Fatalf("charge zero-token host record: %v", errZero)
	}

	result, errCharge := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 800), "req-est")
	if errCharge != nil {
		t.Fatalf("charge estimated: %v", errCharge)
	}
	if result.RequestID != "req-est" {
		t.Fatalf("thu tiền cho request %q, muốn 'req-est' — số tự đếm đi sang chủ khác",
			result.RequestID)
	}
	if !result.Billed {
		t.Errorf("đếm được mà không thu: Billed = false, tiền = %d", result.CostMicro)
	}

	var billed, cost, attemptNo int64
	var refID string
	if errRow := db.SQL().QueryRow(`
		SELECT billed, cost, attempt_no, ref_id FROM usage_records
		 WHERE request_id = 'req-est' AND input_tokens > 0`).
		Scan(&billed, &cost, &attemptNo, &refID); errRow != nil {
		t.Fatalf("đọc usage_records của chính request đó: %v — hàng thu tiền không nằm"+
			" ở đây thì cờ billed của nó đọc ra 0 vĩnh viễn", errRow)
	}
	if billed != 1 {
		t.Errorf("usage_records.billed = %d, muốn 1 — badge \"chưa thu được\" đọc đúng cột này", billed)
	}
	if cost != result.CostMicro {
		t.Errorf("tiền ghi %d, đã thu %d", cost, result.CostMicro)
	}
	if refID != EstimateRefID("req-est") {
		t.Errorf("ref_id = %q, muốn %q — dùng chung khuôn của host thì"+
			" ON CONFLICT DO NOTHING bỏ im lặng hàng thu tiền", refID, EstimateRefID("req-est"))
	}
	// attempt_no = 0: hàng này KHÔNG thuộc một lượt gọi upstream nào. Đội số 1 là để
	// RebuildAttemptTotalsFromUsage đổ con số suy ra vào attempt của lượt gọi thật.
	if attemptNo != 0 {
		t.Errorf("attempt_no = %d, muốn 0 — số tự đếm thuộc HÀNG request, không thuộc"+
			" một lượt gọi upstream", attemptNo)
	}
}

// KHÔNG ĐƯỢC CHẠM VÀO ATTEMPT. Con số của một lượt gọi upstream chỉ có host là
// nguồn; đường tự đếm ghi vào cột recovered_* của HÀNG request.
func TestChargeEstimatedLeavesAttemptNumbersAlone(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	registerAttempt(t, db, "req-keep", key.ID, "openai:api:a1")

	if _, errCharge := ChargeEstimated(db,
		tokenUsage(key.ID, "openai:api:a1", 900), "req-keep"); errCharge != nil {
		t.Fatalf("charge estimated: %v", errCharge)
	}

	var claimed, inTokens int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(claimed_at,0), COALESCE(input_tokens,0) FROM request_attempts
		 WHERE request_id = 'req-keep' AND attempt_no = 1`).Scan(&claimed, &inTokens); errRow != nil {
		t.Fatalf("read attempt: %v", errRow)
	}
	if claimed != 0 || inTokens != 0 {
		t.Errorf("attempt bị claim (claimed_at=%d, in=%d) — số suy ra đè lên chỗ chỉ"+
			" host được ghi, và 42 hàng trên hệ thật đã mang số của request khác vì thế",
			claimed, inTokens)
	}
}

// Thu HAI LẦN cho cùng một request phải là không-làm-gì lần thứ hai: khoá ref_id
// riêng của đường tự đếm vẫn phải chống trùng như khoá của host.
func TestChargeEstimatedIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	registerAttempt(t, db, "req-twice", key.ID, "openai:api:a1")

	rec := tokenUsage(key.ID, "openai:api:a1", 500)
	if _, errFirst := ChargeEstimated(db, rec, "req-twice"); errFirst != nil {
		t.Fatalf("charge lần 1: %v", errFirst)
	}
	if _, errSecond := ChargeEstimated(db, rec, "req-twice"); errSecond != nil {
		t.Fatalf("charge lần 2: %v", errSecond)
	}
	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM usage_records WHERE request_id = 'req-twice'`).
		Scan(&rows); errRow != nil {
		t.Fatalf("count usage rows: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("có %d hàng usage cho một lượt thu — thu hai lần", rows)
	}
}

// Không có request_id thì KHÔNG thu: thà không thu còn hơn thu vào một hàng orphan
// mà không trang nào đọc được cờ billed của nó.
func TestChargeEstimatedRefusesWithoutRequestID(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	if _, errCharge := ChargeEstimated(db, tokenUsage(key.ID, "openai:api:a1", 100), ""); errCharge == nil {
		t.Error("thu tiền mà không biết chủ — đúng 178 hàng orphan trên hệ thật")
	}
	var rows int
	if errRow := db.SQL().QueryRow(`SELECT COUNT(1) FROM usage_records`).Scan(&rows); errRow != nil {
		t.Fatalf("count: %v", errRow)
	}
	if rows != 0 {
		t.Errorf("đã ghi %d hàng usage dù từ chối thu", rows)
	}
}

// Đường của HOST không đổi: nó vẫn phải claim, vì record của nó không mang chủ.
func TestHostChargeStillClaimsItsAttempt(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	registerAttempt(t, db, "req-host", key.ID, "openai:api:a1")

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 700))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.RequestID != "req-host" || result.AttemptNo != 1 {
		t.Fatalf("host claim ra %q/%d, muốn req-host/1", result.RequestID, result.AttemptNo)
	}
	var claimed int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(claimed_at,0) FROM request_attempts
		 WHERE request_id = 'req-host' AND attempt_no = 1`).Scan(&claimed); errRow != nil {
		t.Fatalf("read attempt: %v", errRow)
	}
	if claimed == 0 {
		t.Error("đường host không còn claim attempt — mất đường duy nhất nối usage về request")
	}
	var refID string
	if errRow := db.SQL().QueryRow(`SELECT ref_id FROM usage_records
		 WHERE request_id = 'req-host'`).Scan(&refID); errRow != nil {
		t.Fatalf("read usage: %v", errRow)
	}
	if refID != UsageRefID("req-host", 1) {
		t.Errorf("ref_id của đường host = %q, muốn %q", refID, UsageRefID("req-host", 1))
	}
}
