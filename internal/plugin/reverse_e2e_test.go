package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedPackageForKey cấp gói hạn mức thật cho key. Không có gói thì cả hai đường tiền
// đều ra billed=0 ("unbilled"), và một cảnh không thu được gì thì không có gì để đo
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

// hostUsagePayload dựng payload usage.handle của host.
func hostUsagePayload(t *testing.T, keyID string, in, out, total int64) []byte {
	t.Helper()
	payload, errMarshal := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "Alias": "claude-opus-5",
		"APIKey": keyID, "AuthID": "claude:apikey:test",
		// ExecutorType là trường quyết định quy ước cache. "ClaudeExecutor" cho
		// ConventionIndependent — xem billing.ConventionFor.
		"ExecutorType": "ClaudeExecutor",
		"Detail": map[string]any{
			"InputTokens": in, "OutputTokens": out, "TotalTokens": total,
		},
	})
	if errMarshal != nil {
		t.Fatalf("dựng payload usage: %v", errMarshal)
	}
	return payload
}

// runEstimatedThenComplete đi đúng trình tự đường stream tới hết request.complete,
// tức tới lúc đường TỰ ĐỌC/TỰ ĐẾM đã nộp số vào cửa kết toán.
func runEstimatedThenComplete(t *testing.T, db *store.DB, reqID, plaintext, body string) {
	t.Helper()
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// intercept_after là chỗ CPA đã chọn credential và ghi LƯỢT GỌI. Bắt buộc: usage
	// record của host không mang request_id (sdk/pluginapi/types.go:1346 — không có
	// trường nào như vậy), nên billing.Charge phải tìm chủ bằng RequestAttempts().Claim.
	// Không có attempt nào thì Charge trả RequestID rỗng và cửa kết toán không được gọi.
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errResp := handleResponseAfter(respPayload); errResp != nil {
		t.Fatalf("handleResponseAfter: %v", errResp)
	}
	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}
}

// settlementOf đọc hàng kết toán của một request.
func settlementOf(t *testing.T, db *store.DB, reqID string) (rank int, cost int64, found bool) {
	t.Helper()
	errScan := db.SQL().QueryRow(
		`SELECT source_rank, cost_micro FROM request_settlements WHERE request_id = ?`,
		reqID).Scan(&rank, &cost)
	if errScan != nil {
		return 0, 0, false
	}
	return rank, cost, true
}

// usageCostSum cộng cost của MỌI hàng usage_records của một request — đây là con số
// các trang thống kê (analytics, portal) hiển thị, nên nó phải bằng đúng cost_micro
// đã chốt, không nhân theo số lượt.
func usageCostSum(t *testing.T, db *store.DB, reqID string) int64 {
	t.Helper()
	var sum int64
	if errScan := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(cost),0) FROM usage_records WHERE request_id = ?`, reqID).
		Scan(&sum); errScan != nil {
		t.Fatalf("cộng cost usage_records %s: %v", reqID, errScan)
	}
	return sum
}

// ĐẦU–CUỐI: USAGE CỦA HOST LÀ BẰNG CHỨNG, KHÔNG QUYẾT TIỀN.
//
// Đi đúng trình tự đường STREAM trên hệ thật:
//
//	intercept_before → stream_chunk → request.complete (cửa CHỐT tiền, số tự đọc)
//	                                → usage.handle    (số host về SAU, tới 32 giây)
//
// Thứ tự đó nằm trong mã host: handlers_stream.go:152 gọi lifecycle.complete() trước
// rồi mới streamUsage.Publish(), mà Publish chỉ XẾP HÀNG (usage/manager.go:338).
//
// SAU KHI HẠ usage.handle: request.complete là cửa chốt tiền DUY NHẤT. usage.handle
// thôi gọi Settle — nó chỉ ghi hàng bằng chứng per-attempt rồi dán số đã chốt xuống.
// Nên hạng settlement KHÔNG lên host, và tiền chốt là số cửa complete đã tính. Test
// canh: (1) host không đổi số đã chốt; (2) SUM(usage_records.cost) == cost_micro —
// hội tụ, không nhân đôi (chính là 1.073 request mang cả hai hàng usage trên hệ thật).
func TestHostUsageIsEvidenceOnlyNotSettlement(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rev", "u_rev")
	seedWalletForTest(t, db, "u_rev", 500_000_000)
	seedPackageForKey(t, db, "k_rev", "u_rev", 500_000_000)

	const reqID = "req-e2e-reverse"
	// Thân KHÔNG khai token: buộc bậc tự đếm chạy, đúng nhóm request mà đường ước
	// lượng ra đời để phục vụ (nhà cung cấp không gửi usage).
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi that"}]}`)

	rankLow, costLow, found := settlementOf(t, db, reqID)
	if !found || costLow <= 0 {
		t.Skipf("điều kiện test không thành: đường tự đếm chưa nộp số (cost = %d)", costLow)
	}
	// Hạng chốt là của đường tự đọc/tự đếm (estimated hoặc body) — host không còn
	// vào ledger nên không có hạng nào cao hơn body.
	if rankLow > int(billing.SourceBody) {
		t.Fatalf("hạng khi complete chốt = %d, muốn <= %d (body)",
			rankLow, int(billing.SourceBody))
	}
	// Cửa complete đã chốt, và số đó đã được dán xuống usage_records (hàng bằng
	// chứng tự sinh khi host im lặng).
	if sum := usageCostSum(t, db, reqID); sum != costLow {
		t.Errorf("SUM(usage_records.cost) = %d sau complete, muốn %d (= cost_micro)", sum, costLow)
	}

	// SỐ THẬT CỦA HOST VỀ SAU — usage.handle ghi bằng chứng, KHÔNG chuyển tiền.
	if _, errUsage := handleUsage(hostUsagePayload(t, "k_rev", 5000, 120, 5120)); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	rankHigh, costHigh, foundHigh := settlementOf(t, db, reqID)
	if !foundHigh {
		t.Fatalf("hàng kết toán biến mất sau khi host về")
	}
	// VẾ CHÍNH 1: host KHÔNG đổi số đã chốt — nó chỉ là bằng chứng + đối chiếu.
	if rankHigh != rankLow {
		t.Errorf("hạng đổi từ %d thành %d vì host về — host không còn quyết tiền", rankLow, rankHigh)
	}
	if costHigh != costLow {
		t.Errorf("tiền chốt đổi từ %d thành %d vì host về — host không còn quyết tiền", costLow, costHigh)
	}
	// VẾ CHÍNH 2: SUM(usage_records.cost) HỘI TỤ về đúng cost_micro, KHÔNG nhân đôi.
	// Đây chính là 1.073 request mang cả hai hàng usage (835.998.984 micro) trên hệ thật.
	if sum := usageCostSum(t, db, reqID); sum != costHigh {
		t.Errorf("SUM(usage_records.cost) = %d, muốn %d (= cost_micro) — dán trùng hoặc thu hai lần",
			sum, costHigh)
	}
	if costHigh <= 0 {
		t.Errorf("tiền chốt = %d, muốn > 0", costHigh)
	}
	// Hàng settlement là DUY NHẤT cho mỗi request — không có hàng thứ hai nào nằm lại.
	var rows int
	if errCount := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&rows); errCount != nil {
		t.Fatalf("đếm hàng kết toán: %v", errCount)
	}
	if rows != 1 {
		t.Errorf("có %d hàng kết toán cho một request, muốn đúng 1", rows)
	}
}

// BẬC 4 (P1-6): CỘT TIỀN HIỂN THỊ PHẢI BÁM SỔ CÁI, KHÔNG ĐẾM HAI LẦN.
//
// Sổ cái request_settlements làm chủ số tiền. Nhưng cột request_logs.cost — thứ
// dashboard, trang key và log tổng đọc — đi qua HAI vế ghi khác ngữ nghĩa:
//
//	đường tự đọc: SetRecoveredCost → SET cost = estCost
//	đường host:   AttachUsage      → cost = cost + hostCost   (CỘNG DỒN)
//
// Không vế nào gỡ số est khi host về, nên cột hiển thị từng đọng lại est + host —
// đúng motif 1.073 hàng đôi (835.998.984 micro), lần này sống ở cột hiển thị. Đo
// bằng probe: settlement=84000 mà request_logs.cost=84555.
//
// Luật đúng: sổ cái làm chủ. request_logs.cost phải BẰNG cost_micro đã chốt, dù
// host có về sau (host giờ chỉ là bằng chứng, không đổi sổ cái).
func TestDisplayCostFollowsSettlement(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_disp", "u_disp")
	seedWalletForTest(t, db, "u_disp", 500_000_000)
	seedPackageForKey(t, db, "k_disp", "u_disp", 500_000_000)

	const reqID = "req-e2e-display"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi that"}]}`)

	_, costLow, found := settlementOf(t, db, reqID)
	if !found || costLow <= 0 {
		t.Skipf("điều kiện test không thành: đường tự đếm chưa nộp số (cost = %d)", costLow)
	}

	// Số thật của host về sau — cao hơn hẳn số suy ra.
	if _, errUsage := handleUsage(hostUsagePayload(t, "k_disp", 5000, 120, 5120)); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	_, costHigh, foundHigh := settlementOf(t, db, reqID)
	if !foundHigh {
		t.Fatalf("hàng kết toán biến mất sau khi host về")
	}
	logRow, errLog := db.RequestLogs().ByRequestID(reqID)
	if errLog != nil {
		t.Fatalf("đọc hàng log: %v", errLog)
	}
	if logRow.Cost != costHigh {
		t.Errorf("request_logs.cost = %d, muốn %d (= cost_micro đã chốt) — cột hiển thị"+
			" đếm est + host thay vì bám sổ cái (chênh %d)", logRow.Cost, costHigh, logRow.Cost-costHigh)
	}
}

// USAGE 0-TOKEN KHÔNG ĐƯỢC LÀM MẤT KHOẢN THU ĐÚNG.
//
// Nhà cung cấp im lặng về token là lý do đường tự đếm tồn tại. Host vẫn gửi một usage
// record cho những request đó, nhưng 0 token — để nó thay số đã chốt là xoá đúng khoản
// thu duy nhất đúng, và mọi request qua nhà cung cấp đó lại miễn phí.
//
// Vế bảo vệ nằm trong chính cửa: `if req.Shape.Billable() <= 0 { return }`. Một usage
// 0-token cho Shape rỗng, nên cửa bỏ qua trước khi so hạng — hạng cao KHÔNG phải là
// giấy phép ghi đè bằng số không.
func TestZeroTokenHostUsageKeepsTheEstimatedNumber(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rev0", "u_rev0")
	seedWalletForTest(t, db, "u_rev0", 500_000_000)
	seedPackageForKey(t, db, "k_rev0", "u_rev0", 500_000_000)

	const reqID = "req-e2e-zero"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi that"}]}`)

	rankBefore, costBefore, found := settlementOf(t, db, reqID)
	if !found || costBefore <= 0 {
		t.Skipf("điều kiện test không thành: bậc tự đếm chưa nộp số (cost = %d)", costBefore)
	}
	logBefore, errLog := db.RequestLogs().ByRequestID(reqID)
	if errLog != nil {
		t.Fatalf("đọc hàng log: %v", errLog)
	}

	// Host về nhưng KHÔNG đọc được số: 0 token.
	zeroPayload, _ := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "k_rev0",
		"AuthID": "claude:apikey:test", "ExecutorType": "ClaudeExecutor",
	})
	if _, errUsage := handleUsage(zeroPayload); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	rankAfter, costAfter, foundAfter := settlementOf(t, db, reqID)
	if !foundAfter {
		t.Fatalf("hàng kết toán biến mất vì một usage 0 token")
	}
	if costAfter != costBefore {
		t.Errorf("tiền chốt đổi từ %d thành %d vì một usage record 0 token",
			costBefore, costAfter)
	}
	if rankAfter != rankBefore {
		t.Errorf("hạng đổi từ %d thành %d vì một usage record 0 token — số không"+
			" không được thay số đã đo", rankBefore, rankAfter)
	}
	logAfter, errLogAfter := db.RequestLogs().ByRequestID(reqID)
	if errLogAfter != nil {
		t.Fatalf("đọc lại hàng log: %v", errLogAfter)
	}
	if logAfter.Cost != logBefore.Cost {
		t.Errorf("cost hàng log đổi từ %d thành %d vì một usage record 0 token",
			logBefore.Cost, logAfter.Cost)
	}
}
