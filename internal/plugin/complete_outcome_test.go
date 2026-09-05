package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// completeRequest gọi hook request.complete như host làm.
func completeRequest(t *testing.T, requestID, outcome, errMsg string, status int) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"RequestID": requestID, "Outcome": outcome,
		"Error": errMsg, "StatusCode": status,
	})
	if _, errHandle := handleComplete(payload); errHandle != nil {
		t.Fatalf("handleComplete: %v", errHandle)
	}
}

func logErrorCode(t *testing.T, db *store.DB, requestID string) (code, errType string) {
	t.Helper()
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(error_code,''), COALESCE(error_type,'')
		  FROM request_logs WHERE request_id = ?`, requestID).Scan(&code, &errType); errRow != nil {
		t.Fatalf("doc log %s: %v", requestID, errRow)
	}
	return code, errType
}

// CPA retry sang credential khác khi một lượt gọi lỗi — việc đúng của router.
// Plugin phải bám theo: hàng request KHÔNG mang mã lỗi của lượt đã bị retry qua.
//
// Lỗi thật đã gặp: lượt 1 lỗi 502, lượt 3 thành công với 300K token và 1,5 triệu
// micro đã trừ, nhưng bảng log báo "Thất bại · upstream đang lỗi".
func TestRetriedRequestLogShowsFinalOutcomeOnly(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedUserAndKey(t, db, "k_rt", "u_rt")

	const reqID = "req-retry-log"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_rt', 'standard', 'in_flight', ?)`, reqID, store.Now()); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	// Ba lượt gọi: hai lỗi, một thành công — mỗi lượt một attempt, đúng như CPA.
	for range 3 {
		if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
			RequestID: reqID, KeyID: "k_rt", UpstreamAccount: "claude:apikey:a",
		}); errReg != nil {
			t.Fatalf("register: %v", errReg)
		}
	}
	for i, u := range []store.AttemptUsage{
		{Outcome: "failed", HTTPStatus: 502, ErrorCode: "upstream_failing", ErrorType: "upstream"},
		{Outcome: "failed", HTTPStatus: 500, ErrorCode: "upstream_other", ErrorType: "upstream"},
		{Outcome: "succeeded", InputTokens: 300000, OutputTokens: 568, TotalTokens: 300568, Cost: 1529560},
	} {
		if _, _, ok, errClaim := db.RequestAttempts().Claim("k_rt", "claude:apikey:a", u, 0); errClaim != nil || !ok {
			t.Fatalf("claim %d: %v ok=%v", i+1, errClaim, ok)
		}
	}

	// Host báo request thành công.
	completeRequest(t, reqID, "succeeded", "", 200)

	// Chuẩn hiện tại: chuỗi THẬT SỰ có lượt lỗi trước lượt thành công thì mang
	// nhãn retry_succeeded (bằng chứng chuỗi, xem HadFailedAttemptBeforeServe).
	// Điều test này bảo vệ không đổi: hàng request KHÔNG mang mã LỖI của lượt đã
	// bị retry qua (upstream_failing/upstream_other) — mã lỗi chỉ thuộc về attempt.
	code, errType := logErrorCode(t, db, reqID)
	if code != "retry_succeeded" || errType != "retry" {
		t.Errorf("thu lai that phai mang nhan retry_succeeded/retry, duoc %q/%q", code, errType)
	}

	// Nhưng từng lượt gọi vẫn giữ lỗi của chính nó — đó là nơi đúng.
	attempts, errList := db.RequestAttempts().ListByRequest(reqID)
	if errList != nil {
		t.Fatalf("list attempts: %v", errList)
	}
	if len(attempts) != 3 {
		t.Fatalf("phai co 3 attempt, co %d", len(attempts))
	}
	if attempts[0].ErrorCode != "upstream_failing" {
		t.Errorf("attempt 1 mat ma loi: %q", attempts[0].ErrorCode)
	}
	if attempts[2].ErrorCode != "" {
		t.Errorf("attempt cuoi thanh cong ma mang ma loi: %q", attempts[2].ErrorCode)
	}
}

// CPA cũng báo 'succeeded' cho request mà MỌI lượt gọi đều trả rỗng (retry hết
// credential). Không phải lỗi của ai, nhưng cũng không phải thành công — hàng log
// phải nói rõ là không có kết quả nào.
func TestSucceededWithNoTokensIsMarked(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedUserAndKey(t, db, "k_nt2", "u_nt2")

	const reqID = "req-empty"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_nt2', 'standard', 'in_flight', ?)`, reqID, store.Now()); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: reqID, KeyID: "k_nt2", UpstreamAccount: "claude:apikey:a",
	}); errReg != nil {
		t.Fatalf("register: %v", errReg)
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k_nt2", "claude:apikey:a",
		store.AttemptUsage{Outcome: "succeeded", TotalTokens: 0}, 0); errClaim != nil || !ok {
		t.Fatalf("claim: %v ok=%v", errClaim, ok)
	}

	completeRequest(t, reqID, "succeeded", "", 200)

	code, errType := logErrorCode(t, db, reqID)
	if code != "no_tokens" {
		t.Errorf("error_code = %q, muon no_tokens", code)
	}
	if errType != "empty" {
		t.Errorf("error_type = %q, muon empty", errType)
	}
}

// Request thất bại thật vẫn phải giữ mã lỗi của mình.
func TestFailedRequestKeepsItsCode(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedUserAndKey(t, db, "k_f2", "u_f2")

	const reqID = "req-really-failed"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_f2', 'standard', 'in_flight', ?)`, reqID, store.Now()); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	completeRequest(t, reqID, "failed",
		`{"error":{"code":"model_cooldown","message":"All credentials are cooling down"}}`, 500)

	code, errType := logErrorCode(t, db, reqID)
	if code != "model_cooldown" {
		t.Errorf("error_code = %q, muon model_cooldown", code)
	}
	if errType != "upstream" {
		t.Errorf("error_type = %q, muon upstream", errType)
	}
}

// seedUserAndKey dựng user + key để request_logs có FK hợp lệ.
func seedUserAndKey(t *testing.T, db *store.DB, keyID, userID string) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES (?, ?, 'user', 'active', ?, 1)`, userID, userID, "ref-"+userID); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES (?, ?, ?, x'00', x'00', 'sk-t', 'k', 'active', 1, 1)`,
		keyID, userID, "hash-"+keyID); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
}
