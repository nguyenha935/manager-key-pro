package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedWalletForTest nạp ví cho user, đơn vị micro-credit.
func seedWalletForTest(t *testing.T, db *store.DB, userID string, micro int64) {
	t.Helper()
	if _, errExec := db.SQL().Exec(
		`UPDATE users SET balance = ?, overflow_to_wallet = overflow_to_wallet WHERE id = ?`,
		micro, userID); errExec != nil {
		if _, errPlain := db.SQL().Exec(`UPDATE users SET balance = ? WHERE id = ?`,
			micro, userID); errPlain != nil {
			t.Fatalf("nap vi: %v", errPlain)
		}
	}
}

// TIỀN KHÔNG ĐƯỢC PHỤ THUỘC HOOK NÀO VỀ TRƯỚC.
//
// Bản trước tính tiền ngay trong recoverInputTokens, tức ngay lúc đọc được số — và
// lúc đó hàng CHƯA có kết quả (handleComplete gọi recoverInputTokens TRƯỚC Finalize,
// cố ý, vì bậc phân loại coi token là bằng chứng đã phục vụ). Cửa tiền lại gác bằng
// outcome == 'succeeded'. Hai vế mâu thuẫn, nên token VÀO có được thu hay không tuỳ
// thứ tự hook — đo trên hệ thật 2026-09-05: 32 hàng chỉ thu token RA, 633 hàng cùng
// loại thu cả hai chiều.
//
// Test đi đúng đường của một phản hồi KHÔNG stream: response_after (giữa dòng, hàng
// còn in_flight) rồi complete. Token vào phải được thu.
func TestNonStreamingBodyTokensChargeInputDeterministically(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rc", "u_rc")
	seedWalletForTest(t, db, "u_rc", 500_000_000)

	const reqID = "req-recovered-charge"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// Thân KHÔNG stream của Anthropic: usage ở cấp cao nhất, nội dung ở content[].
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"cau tra loi day du"}],` +
		`"usage":{"input_tokens":40000,"output_tokens":120}}`
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	// Giữa dòng: số đã có để hiện, nhưng CHƯA thu — hàng còn chưa chốt kết quả.
	var costMid int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(cost,0) FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&costMid); errRow != nil {
		t.Fatalf("đọc tiền giữa dòng: %v", errRow)
	}
	if costMid != 0 {
		t.Errorf("thu tiền %d khi hàng chưa chốt kết quả", costMid)
	}

	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}

	var recovered, cost int64
	var src, outcome string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(recovered_input_tokens,0), COALESCE(cost,0),
		       COALESCE(usage_source,''), COALESCE(outcome,'')
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&recovered, &cost, &src, &outcome); errRow != nil {
		t.Fatalf("đọc hàng: %v", errRow)
	}
	if recovered != 40000 {
		t.Fatalf("token vào đọc từ thân = %d, muốn 40000 (nguồn %q, kết quả %q)",
			recovered, src, outcome)
	}
	// VẾ CHÍNH: có token vào trong hàng KẾT TOÁN, không chỉ token ra.
	//
	// Đọc từ request_settlements: cửa kết toán duy nhất ghi vào đó. Bảng cũ
	// (usage_records ref 'estimate:<rid>') là của đường tiền thứ hai đã bị xoá.
	// uncached_input là token vào SAU khi cổng phân loại trừ cache — thân này không
	// khai cache nên nó bằng đúng input.
	var uIn, uOut int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(uncached_input,0)+COALESCE(cache_read,0)+COALESCE(cache_write,0),
		       COALESCE(output_tokens,0)+COALESCE(reasoning_tokens,0)
		  FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&uIn, &uOut); errRow != nil {
		t.Fatalf("đọc hàng kết toán %s: %v", reqID, errRow)
	}
	if uIn != 40000 {
		t.Errorf("hàng thu tiền ghi token vào = %d, muốn 40000 — đây đúng là 32 hàng"+
			" chỉ thu được token RA trên hệ thật", uIn)
	}
	if uOut != 120 {
		t.Errorf("hàng thu tiền ghi token ra = %d, muốn 120", uOut)
	}
	if cost <= 0 {
		t.Errorf("cột tiền của hàng log = %d, muốn > 0", cost)
	}
}

// PHẦN CACHE PHẢI ĐI XUỐNG CỬA TÍNH TIỀN, vì cache có GIÁ RIÊNG.
//
// Không mang cache xuống là thu giá token TƯƠI cho toàn bộ phần đọc cache — thu VƯỢT,
// và vượt nhiều: với một lượt Claude Code, phần cache chiếm phần lớn prompt (2.307
// hàng claude:apikey có cache trên hệ thật).
func TestRecoveredChargeCarriesCache(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_rcc", "u_rcc")
	seedWalletForTest(t, db, "u_rcc", 500_000_000)

	const reqID = "req-recovered-cache"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// Thân không stream, hình dạng Anthropic: cache TÁCH RỜI input.
	body := `{"id":"msg_1","type":"message",` +
		`"content":[{"type":"text","text":"cau tra loi day du va dai"}],` +
		`"usage":{"input_tokens":4000,"cache_read_input_tokens":36000,` +
		`"cache_creation_input_tokens":800,"output_tokens":150}}`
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

	// Đọc từ hàng KẾT TOÁN. Ở đây cache đã được cổng phân loại TÁCH khỏi input,
	// nên uncached_input là phần TƯƠI và ba khoản không chồng nhau — đó chính là
	// điều làm tầng giá áp đúng giá cache mà không thu hai lần.
	var uUncached, uCacheRead, uCacheCreate int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(uncached_input,0), COALESCE(cache_read,0),
		       COALESCE(cache_write,0)
		  FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&uUncached, &uCacheRead, &uCacheCreate); errRow != nil {
		t.Fatalf("đọc hàng kết toán: %v", errRow)
	}
	if uCacheRead != 36000 {
		t.Errorf("hàng thu tiền ghi cache đọc = %d, muốn 36000 — thiếu vế này là thu"+
			" giá token tươi cho 36.000 token cache", uCacheRead)
	}
	if uCacheCreate != 800 {
		t.Errorf("hàng thu tiền ghi cache ghi = %d, muốn 800", uCacheCreate)
	}
	// PHẦN TƯƠI phải TÁCH khỏi cache. recovered_input_tokens gộp cả ba (4000+36000+800
	// = 40800) theo quy ước của thân Anthropic; cổng phân loại trừ cache ra để tầng giá
	// áp giá riêng cho từng khoản. Cộng ba khoản lại vẫn đúng tổng, không chồng nhau.
	if want := int64(4000); uUncached != want {
		t.Errorf("hàng kết toán ghi token vào TƯƠI = %d, muốn %d (đã trừ cache)", uUncached, want)
	}
	if total := uUncached + uCacheRead + uCacheCreate; total != 40800 {
		t.Errorf("ba khoản cộng lại = %d, muốn 40800 — các khoản phải không chồng nhau", total)
	}
}

// KHÔNG THU HAI LẦN CHO CÙNG MỘT LƯỢT GỌI.
//
// Hai đường tiền cập nhật hai bảng ở hai thời điểm: billing.Charge ghi hàng
// usage_records TRƯỚC, rồi handleUsage mới gọi AttachUsage để cập nhật cột cost của
// hàng log. Cửa tiền chạy trong khoảng giữa sẽ đọc hàng log và thấy "chưa ai thu" —
// trong khi tiền đã trừ xong.
//
// Đo trên hệ thật 2026-09-05, hàng 4e10d384 sinh SAU khi bản mới đã lên: hàng của host
// ghi lúc ...289443, hàng ước lượng ghi lúc ...289489 — cách nhau 46 mili giây, và
// hàng log cuối mang tổng của cả hai. Trên 30 ngày: 270 request, 156.398.509 micro.
func TestRecoveredChargeSkipsRowsHostAlreadyCharged(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_dbl", "u_dbl")
	seedWalletForTest(t, db, "u_dbl", 500_000_000)

	const reqID = "req-double-charge"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// intercept_after BẮT BUỘC cho đường host, và thiếu nó là lý do bản trước của
	// test này đọc ra hạng 2.
	//
	// pluginapi.UsageRecord KHÔNG mang request_id (đã xác nhận trong CPA source:
	// sdk/pluginapi/types.go:1346 — không có trường nào như vậy), nên billing.Charge
	// phải đi TÌM chủ bằng RequestAttempts().Claim, và chỗ duy nhất ghi một lượt gọi
	// để claim là hook intercept_after. Không có nó thì Charge trả RequestID rỗng,
	// nên vế `if result.RequestID != ""` bỏ qua cửa kết toán và hàng settlement
	// không bao giờ mang hạng host.
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"tra loi"}],` +
		`"usage":{"input_tokens":30000,"output_tokens":90}}`
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	// HOST ĐÃ NỘP SỐ, qua đúng đường của nó: hook usage.handle.
	//
	// Bản trước của test này seed thẳng một hàng vào usage_records, vì cửa tiền CŨ
	// phân xử bằng cách ĐẾM hàng ở bảng đó ("host đã thu chưa?"). Cửa mới không hỏi
	// usage_records nữa — nó phân xử bằng HẠNG NGUỒN trên hàng settlement — nên seed
	// vào bảng đó không còn mô phỏng được đường host, và hàng settlement đúng ra vẫn
	// mang hạng body vì host chưa hề nộp gì.
	//
	// Đi qua handleUsage là cách duy nhất đúng: nó là chỗ host nộp số thật.
	usagePayload, _ := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "k_dbl",
		"AuthID": "claude:apikey:test", "ExecutorType": "ClaudeExecutor",
		"Detail": map[string]any{
			"InputTokens": 30000, "OutputTokens": 90, "TotalTokens": 30090,
		},
	})
	if _, errUsage := handleUsage(usagePayload); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}

	// GIỜ VẾ CHỐNG THU HAI LẦN ĐƯỢC CANH BẰNG SUM(usage_records.cost) == cost_micro.
	//
	// Bản cũ đếm hàng usage_records ref 'estimate:%' và mong nó bằng 0, hoặc canh
	// hạng nguồn lên host — cả hai đều là hình dạng của kiến trúc "hai đường tiền".
	//
	// Sau khi hạ usage.handle: chỉ còn MỘT cửa chốt tiền (request.complete). Host ghi
	// hàng bằng chứng qua handleUsage rồi dán số đã chốt xuống — nên tổng cost của mọi
	// hàng usage_records phải HỘI TỤ về đúng cost_micro, dù handleUsage và complete
	// chạy thứ tự nào. Tổng gấp đôi chính là 1.073 request mang cả hai hàng usage
	// (835.998.984 micro) trên hệ thật.
	var costMicro int64
	if errRow := db.SQL().QueryRow(
		`SELECT cost_micro FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&costMicro); errRow != nil {
		t.Fatalf("đọc tiền đã chốt: %v", errRow)
	}
	if costMicro <= 0 {
		t.Fatalf("tiền đã chốt = %d, muốn > 0", costMicro)
	}
	if sum := usageCostSum(t, db, reqID); sum != costMicro {
		t.Errorf("SUM(usage_records.cost) = %d, muốn %d (= cost_micro) — số tự đọc và số"+
			" host cùng chồng lên một request: thu hai lần", sum, costMicro)
	}
}

// TOKEN VÀO CỦA HOST KHÔNG ĐƯỢC RƠI Ở CỬA KẾT TOÁN.
//
// Đường của host ghi token vào cột input_tokens và để recovered_input_tokens = 0
// (SaveRecoveredInput chỉ ghi cột recovered khi host IM LẶNG về input). Bản trước
// của recoveredShape chỉ đọc recovered_input_tokens, nên với MỌI hàng host phục vụ
// nó đọc token vào = 0 và cửa thu ĐÚNG MỖI token ra.
//
// Đo trên hệ thật: 531 hàng host succeeded có input_tokens > 0 mà settlement
// uncached_input = 0 — 56,1 triệu token vào bị bỏ. req b89fcdf9 là một hàng: host
// khai 57.719 in + 85 out, cửa cũ thu 2.125 micro (chỉ 85×25) thay vì 290.720.
//
// Đi đúng đường b89fcdf9 (KHÔNG stream): usage.handle của host về TRƯỚC complete,
// mang số vào; thân không có usage node nên recovered_input_tokens ở nguyên 0.
func TestHostServedInputIsChargedNotDropped(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_hin", "u_hin")
	seedWalletForTest(t, db, "u_hin", 500_000_000)

	const reqID = "req-host-input"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	// intercept_after ghi lượt gọi để handleUsage claim được chủ (usage record của
	// host không mang request_id).
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	// HOST NỘP SỐ VÀO qua đúng hook của nó. Thân KHÔNG được đọc (không gọi
	// handleResponseAfter), nên recovered_input_tokens ở nguyên 0 — đúng hàng host
	// thuần như b89fcdf9.
	usagePayload, _ := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "k_hin",
		"AuthID": "claude:apikey:test", "ExecutorType": "ClaudeExecutor",
		"Detail": map[string]any{
			"InputTokens": 57719, "OutputTokens": 85, "TotalTokens": 57804,
		},
	})
	if _, errUsage := handleUsage(usagePayload); errUsage != nil {
		t.Fatalf("handleUsage: %v", errUsage)
	}

	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}

	// Điều kiện test phải đúng như b89fcdf9: host ghi input_tokens, recovered = 0.
	var hostIn, recovered int64
	var outcome string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(input_tokens,0), COALESCE(recovered_input_tokens,0),
		       COALESCE(outcome,'')
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&hostIn, &recovered, &outcome); errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if hostIn != 57719 || recovered != 0 || outcome != "succeeded" {
		t.Fatalf("điều kiện test không dựng đúng hàng host thuần: input=%d recovered=%d outcome=%q"+
			" — muốn 57719/0/succeeded", hostIn, recovered, outcome)
	}

	// VẾ CHÍNH: token vào của host PHẢI vào hàng kết toán, không bị bỏ.
	var uIn, uOut int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(uncached_input,0)+COALESCE(cache_read,0)+COALESCE(cache_write,0),
		       COALESCE(output_tokens,0)+COALESCE(reasoning_tokens,0)
		  FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&uIn, &uOut); errRow != nil {
		t.Fatalf("đọc hàng kết toán %s: %v", reqID, errRow)
	}
	if uIn != 57719 {
		t.Errorf("hàng kết toán ghi token vào = %d, muốn 57719 — đây đúng là 531 hàng host"+
			" bị bỏ token vào trên hệ thật (req b89fcdf9)", uIn)
	}
	if uOut != 85 {
		t.Errorf("hàng kết toán ghi token ra = %d, muốn 85", uOut)
	}
}

// KHÔNG TIN 100% SỐ VÀO CỦA HOST — CỬA KẾT TOÁN TÍNH THEO SỐ CAO HƠN KHI NGHI NGỜ.
//
// Yêu cầu gốc: token gửi về trong body phải được kiểm lại với số thực tế, tránh
// upstream gửi nhầm/gửi láo. Thước độc lập là request_bytes (đo ở intercept_before):
// một con số vào lệch quá 40 byte/token là khai láo — đo được 929 hàng claude khai
// tổng 268.851 token cho prompt mà thước ước ~63,8 TRIỆU.
//
// Anh Hà đã chốt: khi nghi ngờ thì THU THEO SỐ CAO HƠN (ước lượng từ độ dài thân),
// không giữ số láo. Chỉ đổi khi TRƯỢT thước; hàng hợp lý giữ nguyên số đã khai.
//
// Seed thẳng một hàng host trượt thước rồi chạy complete — đường settleRecoveredRow
// là cửa kết toán duy nhất, nên đây là chỗ phòng thủ cuối cho số lọt các thước ghi.
func TestSuspectHostInputChargesByHigherByteEstimate(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedRealKey(t, db, "k_susp", "u_susp")
	seedWalletForTest(t, db, "u_susp", 500_000_000)

	const reqID = "req-suspect-input"
	// Hàng host trượt thước: khai 20 token vào cho prompt 500.000 byte (25.000
	// byte/token, gấp 625 lần ngưỡng 40). recovered = 0, host ghi thẳng input_tokens.
	if _, errSeed := db.SQL().Exec(`
		INSERT INTO request_logs (
			request_id, key_id, user_id, mode, provider, source_format, outcome,
			usage_source, input_tokens, output_tokens, total_tokens,
			recovered_input_tokens, request_bytes, request_chars, created_at
		) VALUES (?, 'k_susp', 'u_susp', 'standard', 'claude', 'claude', 'succeeded',
			'host', 20, 85, 105, 0, 500000, 500000, 1)`, reqID); errSeed != nil {
		t.Fatalf("seed hàng host trượt thước: %v", errSeed)
	}

	settleRecoveredRow(reqID)

	// Số vào phải là ƯỚC LƯỢNG TỪ BYTE (500000/4 = 125000), không phải 20 của host.
	var uIn, uOut int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(uncached_input,0)+COALESCE(cache_read,0)+COALESCE(cache_write,0),
		       COALESCE(output_tokens,0)+COALESCE(reasoning_tokens,0)
		  FROM request_settlements WHERE request_id = ?`, reqID).
		Scan(&uIn, &uOut); errRow != nil {
		t.Fatalf("đọc hàng kết toán %s: %v", reqID, errRow)
	}
	if uIn != 125000 {
		t.Errorf("hàng kết toán ghi token vào = %d, muốn 125000 (500000 byte / 4) — cửa"+
			" đang tin số láo 20 của host thay vì tính theo số cao hơn", uIn)
	}
	if uOut != 85 {
		t.Errorf("hàng kết toán ghi token ra = %d, muốn 85", uOut)
	}
}
