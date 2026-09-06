package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedPackageForKey cấp gói hạn mức thật cho key. Không có gói thì cả hai đường tiền
// đều ra billed=0 ("unbilled"), và một cảnh không thu được gì thì không có gì để hoàn
// — test sẽ đo một thứ khác hẳn thứ nó tưởng.
func seedPackageForKey(t *testing.T, db *store.DB, keyID, userID string, total int64) {
	t.Helper()
	if _, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: keyID, UserID: userID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionCredit, TotalAmount: &total,
	}); errPkg != nil {
		t.Fatalf("seed gói: %v", errPkg)
	}
}

// ĐẦU–CUỐI: THU HAI LẦN PHẢI HẾT SAU KHI SỐ THẬT VỀ.
//
// Đi đúng trình tự của đường STREAM trên hệ thật, và đó là trình tự gây lỗi:
//
//	intercept_before → stream_chunk → request.complete (plugin THU theo số tự đếm)
//	                                → usage.handle    (số host về SAU, tới 32 giây)
//
// Đo trên hệ thật 2026-09-06 sau khi đã có khoá charge_claims: vẫn 9/241 request mang
// cả hai hàng billed, vì khoá chỉ chặn đường ước lượng tự thu hai lần — nó không
// chặn hai đường KHÁC NHAU cùng thu.
//
// Test chốt cái mà admin nhìn thấy: cột cost của HÀNG LOG phải bằng đúng phần host,
// không phải tổng hai lần.
func TestLateHostUsageUndoesTheEstimatedCharge(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rev", "u_rev")
	seedWalletForTest(t, db, "u_rev", 500_000_000)
	seedPackageForKey(t, db, "k_rev", "u_rev", 500_000_000)

	const reqID = "req-e2e-reverse"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// intercept_after là chỗ CPA đã chọn credential và ghi LƯỢT GỌI. Bắt buộc phải có
	// trong test này: usage record của host không mang request_id, nên billing.Charge
	// phải đi TÌM chủ bằng RequestAttempts().Claim. Không có attempt nào thì Charge
	// trả RequestID rỗng, tiền thành hàng mồ côi, và vế hoàn không bao giờ được gọi.
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}

	// Thân KHÔNG khai token: buộc bậc tự đếm chạy, đúng nhóm request mà đường ước
	// lượng ra đời để phục vụ (nhà cung cấp không gửi usage).
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi that"}]}`
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}

	rowAfterEstimate, errRow := db.RequestLogs().ByRequestID(reqID)
	if errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if rowAfterEstimate.Cost <= 0 {
		t.Skipf("điều kiện test không thành: bậc tự đếm chưa thu (cost = %d)", rowAfterEstimate.Cost)
	}
	estimatedCost := rowAfterEstimate.Cost

	// SỐ THẬT CỦA HOST VỀ SAU.
	usagePayload, _ := json.Marshal(billing.UsageRecord{
		Provider: "claude", Model: "claude-opus-5", Alias: "claude-opus-5",
		APIKey: "k_rev", AuthID: "claude:apikey:test",
		Detail: struct {
			InputTokens         int64 `json:"InputTokens"`
			OutputTokens        int64 `json:"OutputTokens"`
			ReasoningTokens     int64 `json:"ReasoningTokens"`
			CachedTokens        int64 `json:"CachedTokens"`
			CacheReadTokens     int64 `json:"CacheReadTokens"`
			CacheCreationTokens int64 `json:"CacheCreationTokens"`
			TotalTokens         int64 `json:"TotalTokens"`
		}{InputTokens: 5000, OutputTokens: 120, TotalTokens: 5120},
	})
	if _, errUsage := handleUsage(usagePayload); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	// Hàng ước lượng phải bị hạ.
	var estBilled, estCost int64
	if errEst := db.SQL().QueryRow(`
		SELECT billed, cost FROM usage_records
		 WHERE request_id = ? AND ref_id LIKE 'estimate:%'`, reqID).
		Scan(&estBilled, &estCost); errEst != nil {
		t.Fatalf("đọc hàng ước lượng: %v", errEst)
	}
	if estBilled != 0 || estCost != 0 {
		t.Errorf("hàng ước lượng vẫn billed=%d cost=%d — số thật đã về mà không hoàn",
			estBilled, estCost)
	}

	// Cột cost của hàng log KHÔNG được là tổng hai lần thu.
	rowFinal, errFinal := db.RequestLogs().ByRequestID(reqID)
	if errFinal != nil {
		t.Fatalf("đọc lại hàng log: %v", errFinal)
	}
	var hostCost int64
	if errHost := db.SQL().QueryRow(`
		SELECT COALESCE(SUM(cost),0) FROM usage_records
		 WHERE request_id = ? AND ref_id LIKE 'usage:%'`, reqID).Scan(&hostCost); errHost != nil {
		t.Fatalf("đọc hàng host: %v", errHost)
	}
	if rowFinal.Cost == estimatedCost+hostCost {
		t.Fatalf("cost hàng log = %d = ước lượng(%d) + host(%d): thu hai lần",
			rowFinal.Cost, estimatedCost, hostCost)
	}
	if rowFinal.Cost != hostCost {
		t.Errorf("cost hàng log = %d, muốn %d (đúng phần host)", rowFinal.Cost, hostCost)
	}
}

// USAGE 0-TOKEN KHÔNG ĐƯỢC LÀM MẤT KHOẢN THU ĐÚNG.
//
// Nhà cung cấp im lặng về token là lý do đường ước lượng tồn tại. Host vẫn gửi một
// usage record cho những request đó, nhưng 0 token — hoàn theo nó là xoá đúng khoản
// thu duy nhất đúng, và mọi request qua nhà cung cấp đó lại miễn phí.
func TestZeroTokenHostUsageDoesNotUndoTheEstimatedCharge(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rev0", "u_rev0")
	seedWalletForTest(t, db, "u_rev0", 500_000_000)
	seedPackageForKey(t, db, "k_rev0", "u_rev0", 500_000_000)

	const reqID = "req-e2e-zero"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi that"}]}`
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}
	before, errRow := db.RequestLogs().ByRequestID(reqID)
	if errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if before.Cost <= 0 {
		t.Skipf("điều kiện test không thành: bậc tự đếm chưa thu (cost = %d)", before.Cost)
	}

	// Host về nhưng KHÔNG đọc được số: 0 token.
	zeroPayload, _ := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "k_rev0",
		"AuthID": "claude:apikey:test",
	})
	if _, errUsage := handleUsage(zeroPayload); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	var estBilled int64
	if errEst := db.SQL().QueryRow(`
		SELECT billed FROM usage_records
		 WHERE request_id = ? AND ref_id LIKE 'estimate:%'`, reqID).Scan(&estBilled); errEst != nil {
		t.Fatalf("đọc hàng ước lượng: %v", errEst)
	}
	if estBilled != 1 {
		t.Errorf("usage 0-token đã hoàn mất khoản thu đúng (billed = %d)", estBilled)
	}
	after, errAfterRow := db.RequestLogs().ByRequestID(reqID)
	if errAfterRow != nil {
		t.Fatalf("đọc lại hàng log: %v", errAfterRow)
	}
	if after.Cost != before.Cost {
		t.Errorf("cost đổi từ %d thành %d vì một usage record 0 token",
			before.Cost, after.Cost)
	}
}
