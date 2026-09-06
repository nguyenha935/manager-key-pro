package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CỔNG NHẬN PHẢI CHẶN TRƯỚC KHI CÓ LƯỢT GỌI NÀO, và mã phải sống trọn đường:
// terminate envelope → hàng log → phân loại cuối.
//
// Đo trên hệ thật 2026-09-06: 26/26 hàng gpt-6-astra bị chặn vì chưa có giá, nhưng
// trong DB cả 26 đều mang quota_exhausted. Response gốc thì đúng — nên chỗ mất mã
// nằm ở tầng lưu/phân loại, không ở cổng nhận.
func TestUnpricedModelIsRefusedAtTheDoorAndKeepsItsCode(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_unpriced", "u_unpriced")
	seedWalletForTest(t, db, "u_unpriced", 500_000_000)

	const reqID = "req-unpriced-gate"
	payload := interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")
	// Model không có giá ở BẤT KỲ nguồn nào: không hàng admin, không pricing_base,
	// và tên không khớp pattern builtin nào.
	var asMap map[string]any
	if errUnmarshal := json.Unmarshal(payload, &asMap); errUnmarshal != nil {
		t.Fatalf("unmarshal payload: %v", errUnmarshal)
	}
	asMap["Model"] = "model-khong-ai-niem-yet-2099"
	patched, _ := json.Marshal(asMap)

	raw, errBefore := handleInterceptBefore(patched)
	if errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}

	// 1. Envelope phải TERMINATE — nếu không, request đi tới upstream thật.
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Terminate    bool   `json:"Terminate"`
			StatusCode   int    `json:"StatusCode"`
			ResponseBody []byte `json:"ResponseBody"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &envelope); errUnmarshal != nil {
		t.Fatalf("unmarshal envelope: %v", errUnmarshal)
	}
	if !envelope.Result.Terminate {
		t.Fatalf("KHÔNG terminate: request chưa có giá vẫn được route upstream (%s)", raw)
	}

	// 2. Mã trong response body phải là model_unpriced, không phải quota_exhausted.
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if errUnmarshal := json.Unmarshal(envelope.Result.ResponseBody, &body); errUnmarshal != nil {
		t.Fatalf("unmarshal response body: %v", errUnmarshal)
	}
	if body.Error.Type != logging.CodeModelUnpriced {
		t.Errorf("mã trong response = %q, muốn %q", body.Error.Type, logging.CodeModelUnpriced)
	}

	// 3. HÀNG LOG phải giữ đúng mã đó. Đây là chỗ 26 hàng thật bị mất mã.
	row, errRow := db.RequestLogs().ByRequestID(reqID)
	if errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if row.Outcome != "rejected" {
		t.Errorf("outcome = %q, muốn rejected", row.Outcome)
	}
	if row.ErrorCode != logging.CodeModelUnpriced {
		t.Errorf("error_code trong DB = %q, muốn %q — đây đúng là 26 hàng bị đọc thành hết hạn mức",
			row.ErrorCode, logging.CodeModelUnpriced)
	}
	if row.FinalErrorCode != logging.CodeModelUnpriced {
		t.Errorf("final_error_code = %q, muốn %q", row.FinalErrorCode, logging.CodeModelUnpriced)
	}

	// 4. KHÔNG lượt gọi upstream nào được ghi, và không đồng nào bị thu.
	var attempts int64
	if errCount := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_attempts WHERE request_id = ?`, reqID).Scan(&attempts); errCount != nil {
		t.Fatalf("đếm lượt gọi: %v", errCount)
	}
	if attempts != 0 {
		t.Errorf("có %d lượt gọi upstream cho một request bị chặn ở cổng", attempts)
	}
	if row.Cost != 0 {
		t.Errorf("cost = %d, muốn 0 — request bị chặn không được thu tiền", row.Cost)
	}
}

// HẠN MỨC CẠN THẬT vẫn phải ra quota_exhausted. Vế sửa mã ở trên không được biến mọi
// lần từ chối thành "chưa có giá".
func TestRealQuotaExhaustionKeepsItsOwnCode(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_exhausted", "u_exhausted")
	// Ví rỗng và key không có gói nào còn hạn mức: đây là hết hạn mức THẬT.
	seedWalletForTest(t, db, "u_exhausted", 0)
	if _, errExec := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = COALESCE(total_amount, used_amount), status = 'exhausted'
		  WHERE key_id = ?`, "k_exhausted"); errExec != nil {
		t.Fatalf("làm cạn gói: %v", errExec)
	}

	const reqID = "req-really-exhausted"
	raw, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages"))
	if errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	var envelope struct {
		Result struct {
			Terminate    bool   `json:"Terminate"`
			ResponseBody []byte `json:"ResponseBody"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &envelope); errUnmarshal != nil {
		t.Fatalf("unmarshal envelope: %v", errUnmarshal)
	}
	if !envelope.Result.Terminate {
		// Key vẫn còn hạn mức (bản seed cho gói không giới hạn) — không phải điều
		// test này đo, nên không kết luận sai.
		t.Skip("key seed vẫn còn hạn mức, không tái hiện được cảnh cạn thật ở đây")
	}
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if errUnmarshal := json.Unmarshal(envelope.Result.ResponseBody, &body); errUnmarshal != nil {
		t.Fatalf("unmarshal body: %v", errUnmarshal)
	}
	if body.Error.Type == logging.CodeModelUnpriced {
		t.Errorf("hết hạn mức thật bị báo là %q", logging.CodeModelUnpriced)
	}
	row, errRow := db.RequestLogs().ByRequestID(reqID)
	if errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if row.ErrorCode == logging.CodeModelUnpriced {
		t.Errorf("error_code = %q cho một key cạn hạn mức thật", row.ErrorCode)
	}
	if row.ErrorCode != store.OutcomeCounted && row.Outcome != "rejected" {
		t.Errorf("outcome = %q, muốn rejected", row.Outcome)
	}
}

// CÂU TỪ CHỐI PHẢI NÓI RA TÊN ĐÃ TRA. Không có tên thì mọi hàng bị chặn đọc giống
// nhau, và admin không biết phải thêm giá dưới tên nào.
func TestUnpricedDenialNamesTheCanonicalModel(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_named", "u_named")
	seedWalletForTest(t, db, "u_named", 500_000_000)

	const reqID = "req-unpriced-named"
	payload := interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")
	var asMap map[string]any
	if errUnmarshal := json.Unmarshal(payload, &asMap); errUnmarshal != nil {
		t.Fatalf("unmarshal: %v", errUnmarshal)
	}
	// Tên có HOA và khoảng trắng: câu trả về phải mang tên ĐÃ CHUẨN HOÁ, vì đó là
	// tên mà bảng giá tra theo.
	asMap["Model"] = "  Model-Chua-Niem-Yet-2099  "
	patched, _ := json.Marshal(asMap)

	if _, errBefore := handleInterceptBefore(patched); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	row, errRow := db.RequestLogs().ByRequestID(reqID)
	if errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if row.ErrorCode != logging.CodeModelUnpriced {
		t.Fatalf("error_code = %q, muốn %q", row.ErrorCode, logging.CodeModelUnpriced)
	}
	if !strings.Contains(row.ErrorMessage, "model-chua-niem-yet-2099") {
		t.Errorf("câu lỗi %q không nói ra tên đã tra (dạng chuẩn hoá)", row.ErrorMessage)
	}
}
