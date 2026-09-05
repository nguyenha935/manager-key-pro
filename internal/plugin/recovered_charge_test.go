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
	// VẾ CHÍNH: có token vào trong hàng usage_records, không chỉ token ra.
	var uIn, uOut int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(input_tokens,0), COALESCE(output_tokens,0)
		  FROM usage_records WHERE ref_id = ?`, "estimate:"+reqID).
		Scan(&uIn, &uOut); errRow != nil {
		t.Fatalf("đọc hàng thu tiền (ref estimate:%s): %v", reqID, errRow)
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

	var uIn, uCacheRead, uCacheCreate int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(input_tokens,0), COALESCE(cache_read_tokens,0),
		       COALESCE(cache_creation_tokens,0)
		  FROM usage_records WHERE ref_id = ?`, "estimate:"+reqID).
		Scan(&uIn, &uCacheRead, &uCacheCreate); errRow != nil {
		t.Fatalf("đọc hàng thu tiền: %v", errRow)
	}
	if uCacheRead != 36000 {
		t.Errorf("hàng thu tiền ghi cache đọc = %d, muốn 36000 — thiếu vế này là thu"+
			" giá token tươi cho 36.000 token cache", uCacheRead)
	}
	if uCacheCreate != 800 {
		t.Errorf("hàng thu tiền ghi cache ghi = %d, muốn 800", uCacheCreate)
	}
	// input đã GỘP cache theo quy ước tách-rời của thân (xem SaveRecoveredInput).
	if want := int64(4000 + 36000 + 800); uIn != want {
		t.Errorf("hàng thu tiền ghi token vào = %d, muốn %d", uIn, want)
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
	body := `{"id":"msg_1","type":"message","content":[{"type":"text","text":"tra loi"}],` +
		`"usage":{"input_tokens":30000,"output_tokens":90}}`
	respPayload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(body)})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	// HOST ĐÃ THU: hàng usage_records có mặt, nhưng cột cost của hàng log CHƯA cập
	// nhật — đúng khoảng 46ms đo được trên hệ thật.
	if _, errSeed := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, provider, model, input_tokens,
			output_tokens, cost, source, billed, request_id, ref_id, attempt_no, status, created_at)
		VALUES ('k_dbl','u_dbl','claude','claude-opus-5',30000,90,225000,'key_quota',1,?,?,1,'ok',?)`,
		reqID, "usage:"+reqID+":1", 1); errSeed != nil {
		t.Fatalf("seed hàng thu của host: %v", errSeed)
	}

	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}

	var estRows int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM usage_records WHERE ref_id = ?`, "estimate:"+reqID).
		Scan(&estRows); errRow != nil {
		t.Fatalf("đếm hàng ước lượng: %v", errRow)
	}
	if estRows != 0 {
		t.Errorf("sinh %d hàng thu theo số tự đọc trong khi host ĐÃ thu — đây đúng là"+
			" 270 request bị thu hai lần trên hệ thật", estRows)
	}
}
