package plugin

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestCanceledEmptyDeltaNeverBecomesServedOrCharged(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedUserAndKey(t, db, "k_cancel_empty", "u_cancel_empty")

	const requestID = "52880135-18e5-4d45-8f01-c8f978cd95e4"
	const emptyDelta = `{"choices":[{"delta":{"content":"","role":"assistant"},"finish_reason":null}],"usage":null}`
	if _, err := db.SQL().Exec(`
		INSERT INTO request_logs (
			request_id, key_id, mode, outcome, request_bytes, response_body,
			created_at, upstream_attempted
		) VALUES (?, 'k_cancel_empty', 'full', 'in_flight', 936182, ?, ?, 1)`,
		requestID, emptyDelta, store.Now()); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	registerAndFail := func(status int, code, message string) {
		t.Helper()
		if _, err := db.RequestAttempts().Register(store.RegisterAttemptInput{
			RequestID: requestID, KeyID: "k_cancel_empty",
			Provider: "openai", UpstreamAccount: "openai:oauth:test",
		}); err != nil {
			t.Fatalf("register attempt: %v", err)
		}
		if _, _, ok, err := db.RequestAttempts().Claim(
			"k_cancel_empty", "openai:oauth:test",
			store.AttemptUsage{
				Outcome: "failed", HTTPStatus: status, ErrorCode: code,
				ErrorType: "upstream", ErrorMessage: message,
			}, 0); err != nil || !ok {
			t.Fatalf("claim attempt: ok=%v err=%v", ok, err)
		}
	}
	registerAndFail(401, "missing_api_key", "Missing API key")
	registerAndFail(499, logging.CodeClientCanceled, "context canceled")

	completeRequest(t, requestID, "canceled", "context canceled", 499)
	assertCanceledInputOnlyState(t, db, requestID)

	// KHÔNG CÒN VÒNG JANITOR NÀO ĐỂ GỌI LẠI Ở ĐÂY, và đó chính là điều test này giờ
	// khoá: trạng thái đúng phải do LUỒNG CHÍNH chốt, một lần, xong luôn.
	//
	// Bản trước gọi logging.RecoverBatch và logging.RelabelRecent sau khi request đã
	// đóng, để chứng minh hai vòng đó không phá trạng thái. Cả hai vòng đã bị xoá
	// (anh Hà: "Đúng duy nhất 1 luồng log phải chuẩn từ đầu đến cuối"), nên bằng chứng
	// bây giờ mạnh hơn: gọi lại chính hook đóng hàng cũng không được đổi gì.
	completeRequest(t, requestID, "canceled", "context canceled", 499)
	assertCanceledInputOnlyState(t, db, requestID)
}

func assertCanceledInputOnlyState(t *testing.T, db *store.DB, requestID string) {
	t.Helper()
	var outcome, code, billingStatus string
	var served, cost, estimateRows int64
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(error_code,''),
		       COALESCE(upstream_served,0), COALESCE(cost,0),
		       COALESCE(billing_status,'')
		  FROM request_logs WHERE request_id = ?`, requestID).
		Scan(&outcome, &code, &served, &cost, &billingStatus); err != nil {
		t.Fatalf("read request state: %v", err)
	}
	if err := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM usage_records
		 WHERE request_id = ? AND ref_id = ?`, requestID, "estimate:"+requestID).
		Scan(&estimateRows); err != nil {
		t.Fatalf("count estimate usage: %v", err)
	}
	if outcome != "canceled" || code != logging.CodeClientCanceled ||
		served != 0 || cost != 0 || billingStatus != "released" || estimateRows != 0 {
		t.Fatalf("bad final state: outcome=%s code=%s served=%d cost=%d billing=%s estimates=%d",
			outcome, code, served, cost, billingStatus, estimateRows)
	}
}
