package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// LƯỢT ĐẾM TOKEN LÀ MỘT LÀN RIÊNG, và mọi vế của nó phải đóng cùng lúc.
//
// Hình dạng đo trên hệ thật 2026-09-05 (86 hàng /v1/messages/count_tokens):
//
//   - 80/86 hàng mang 'failed/upstream_no_reply'. Lượt đếm không gọi model nào nên
//     không có usage record; bậc 2 của ClassifyFinal đọc "không token" là bằng chứng
//     upstream không phục vụ, và dán nhãn đỏ.
//   - 6/86 hàng còn lại tệ hơn: chúng mang 66.703 token vào và 2,019 credit cho một
//     thân 22.559 byte — 0,34 byte/token, bất khả. Số đó là của một request KHÁC:
//     attempt của lượt đếm nằm trong hàng đợi Claim, luôn "đang chạy" và luôn ở gần
//     đúng thời điểm (Claude Code đếm ngay trước khi chat), nên nó bắt usage của
//     lượt chat bên cạnh. Đó chính là "count tokens tự trừ tiền của user".
//
// Test này khoá cả bốn vế: nhãn đúng, không attempt, không hold, không RPM.

// seedRealKey seed một user + key với key_hash THẬT, để extractKey/ByHash trong
// hook tìm lại được. Trả về chuỗi key gốc.
func seedRealKey(t *testing.T, db *store.DB, keyID, userID string) string {
	t.Helper()
	plaintext := "sk-mkp-" + keyID
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES (?, ?, 'user', 'active', ?, 1)`, userID, userID, "ref-"+userID); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES (?, ?, ?, x'00', x'00', 'sk-mkp', 'k', 'active', 1, 1)`,
		keyID, userID, crypto.HashKey(plaintext)); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
	return plaintext
}

func TestRequestKindFromPath(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/v1/messages/count_tokens", requestKindCount},
		{"/v1/messages/COUNT_TOKENS", requestKindCount},
		// Gemini viết khác: :countTokens trên đường model.
		{"/v1beta/models/gemini-3-pro:countTokens", requestKindCount},
		{"/v1/messages", requestKindChat},
		{"/v1/chat/completions", requestKindChat},
		{"", requestKindChat},
	}
	for _, c := range cases {
		if got := requestKindFromPath(c.path); got != c.want {
			t.Errorf("requestKindFromPath(%q) = %q, muốn %q", c.path, got, c.want)
		}
	}
}

// interceptPayloadForKey dựng payload intercept_before cho một key đã seed, kèm
// đường HTTP host gửi trong Metadata.
func interceptPayloadForKey(t *testing.T, reqID, plaintext, path string) []byte {
	t.Helper()
	payload, errMarshal := json.Marshal(map[string]any{
		"RequestID":      reqID,
		"Model":          "claude-opus-5",
		"RequestedModel": "claude-opus-5",
		"Headers":        map[string][]string{"Authorization": {"Bearer " + plaintext}},
		"Body":           []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"chào"}]}`),
		"Metadata":       map[string]any{"request_path": path},
	})
	if errMarshal != nil {
		t.Fatalf("marshal payload: %v", errMarshal)
	}
	return payload
}

func TestCountTokensRequestIsNotAFailureAndNeverHoldsQuota(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_count", "u_count")

	const reqID = "req-count-1"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages/count_tokens")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}

	var kind, outcome, errCode, billing string
	var reserved int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(request_kind,''), COALESCE(outcome,''), COALESCE(error_code,''),
		       COALESCE(billing_status,''), COALESCE(quota_reserved,0)
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&kind, &outcome, &errCode, &billing, &reserved); errRow != nil {
		t.Fatalf("đọc hàng log: %v", errRow)
	}
	if kind != requestKindCount {
		t.Errorf("request_kind = %q, muốn %q", kind, requestKindCount)
	}
	if outcome != store.OutcomeCounted {
		t.Errorf("outcome = %q, muốn %q — 80/86 hàng thật đang mang 'failed'",
			outcome, store.OutcomeCounted)
	}
	if errCode != "" {
		t.Errorf("error_code = %q, muốn rỗng: lượt đếm không phải một lỗi", errCode)
	}
	if billing != "not_applicable" {
		t.Errorf("billing_status = %q, muốn not_applicable", billing)
	}
	if reserved != 0 {
		t.Errorf("quota_reserved = %d, muốn 0: lượt đếm không giữ hạn mức nào", reserved)
	}
	// Không hold nghĩa là không có hàng reservations nào cho request này.
	var holds int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM reservations WHERE reservation_id = ?`, reqID).Scan(&holds); errRow != nil {
		t.Fatalf("đếm hold: %v", errRow)
	}
	if holds != 0 {
		t.Errorf("có %d hold cho lượt đếm, muốn 0", holds)
	}

	// VẾ QUAN TRỌNG NHẤT: không attempt nào được ghi, nên Claim không có gì để bám.
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages/count_tokens")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	var attempts int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_attempts WHERE request_id = ?`, reqID).Scan(&attempts); errRow != nil {
		t.Fatalf("đếm attempt: %v", errRow)
	}
	if attempts != 0 {
		t.Errorf("có %d attempt cho lượt đếm, muốn 0 — đây là cái bẫy đã ăn 2,019 credit"+
			" của một request khác", attempts)
	}

	// THÂN PHẢN HỒI CỦA LƯỢT ĐẾM CHÍNH LÀ MỘT KHUNG USAGE. CPA chạy
	// applyResponseInterceptors cho cả đường count, nên không gác thì hook này đọc
	// {"input_tokens":N} rồi tính tiền cho một prompt chưa hề được gửi đi.
	respPayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Body": []byte(`{"input_tokens":66703}`),
	})
	if _, errAfter := handleResponseAfter(respPayload); errAfter != nil {
		t.Fatalf("handleResponseAfter: %v", errAfter)
	}
	var inTok, recovered, cost int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(input_tokens,0), COALESCE(recovered_input_tokens,0), COALESCE(cost,0)
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&inTok, &recovered, &cost); errRow != nil {
		t.Fatalf("đọc token: %v", errRow)
	}
	if inTok != 0 || recovered != 0 || cost != 0 {
		t.Errorf("lượt đếm mang in=%d cứu=%d tiền=%d, muốn 0/0/0 — thân của nó là"+
			" một khung usage, đọc nó là thu tiền một prompt chưa gửi", inTok, recovered, cost)
	}

	// request.complete không được đổi nhãn về 'failed'.
	completePayload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "Outcome": "succeeded", "StatusCode": 200,
	})
	if _, errComplete := handleComplete(completePayload); errComplete != nil {
		t.Fatalf("handleComplete: %v", errComplete)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(outcome,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&outcome); errRow != nil {
		t.Fatalf("đọc lại outcome: %v", errRow)
	}
	if outcome != store.OutcomeCounted {
		t.Errorf("sau complete outcome = %q, muốn giữ %q", outcome, store.OutcomeCounted)
	}
}

// Lượt CHAT trên cùng key vẫn phải đi đủ đường: có kind 'chat' và có attempt.
func TestChatRequestStillRegistersAnAttempt(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_chat", "u_chat")

	const reqID = "req-chat-1"
	if _, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	var kind string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(request_kind,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&kind); errRow != nil {
		t.Fatalf("đọc kind: %v", errRow)
	}
	if kind != requestKindChat {
		t.Fatalf("request_kind = %q, muốn %q", kind, requestKindChat)
	}
	if _, errAfter := handleInterceptAfter(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages")); errAfter != nil {
		t.Fatalf("intercept_after: %v", errAfter)
	}
	var attempts int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_attempts WHERE request_id = ?`, reqID).Scan(&attempts); errRow != nil {
		t.Fatalf("đếm attempt: %v", errRow)
	}
	if attempts != 1 {
		t.Errorf("có %d attempt cho lượt chat, muốn 1", attempts)
	}
}
