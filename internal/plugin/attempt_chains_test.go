package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Chuỗi retry mà trang log vẽ phải nói đúng lượt nào lỗi vì sao: lỗi của lượt 1
// KHÔNG được dán lên lượt 2, và hàng request chỉ mang kết quả cuối.
//
// Đây là bài kiểm tra cho cả đường đi: endpoint batch /logs/attempts trả về
// chains — thứ mà một trang log đọc để nhóm các lượt dưới đúng request của nó.
func TestAttemptChainsEndpointKeepsErrorsPerAttempt(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	seedUserAndKey(t, db, "k_chain", "u_chain")

	const reqRetried = "req-chain-retried"
	const reqSolo = "req-chain-solo"
	for _, reqID := range []string{reqRetried, reqSolo} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, created_at)
			VALUES (?, 'k_chain', 'standard', 'in_flight', ?)`, reqID, store.Now()); errExec != nil {
			t.Fatalf("seed log %s: %v", reqID, errExec)
		}
	}
	// Hai credential khác nhau cho cùng một request: lượt 1 lỗi 502, lượt 2 xong.
	for _, acct := range []string{"claude:apikey:first0000", "claude:apikey:second000"} {
		if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
			RequestID: reqRetried, KeyID: "k_chain", UpstreamAccount: acct,
		}); errReg != nil {
			t.Fatalf("register %s: %v", acct, errReg)
		}
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k_chain", "claude:apikey:first0000",
		store.AttemptUsage{Outcome: "failed", HTTPStatus: 502,
			ErrorCode: "upstream_failing", ErrorType: "upstream",
			ErrorMessage: "upstream is failing"}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 1: %v ok=%v", errClaim, ok)
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k_chain", "claude:apikey:second000",
		store.AttemptUsage{Outcome: "succeeded", InputTokens: 4190, OutputTokens: 10, TotalTokens: 4200,
			Cost: 99000}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 2: %v ok=%v", errClaim, ok)
	}
	if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: reqSolo, KeyID: "k_chain", UpstreamAccount: "claude:apikey:only00000",
	}); errReg != nil {
		t.Fatalf("register solo: %v", errReg)
	}
	completeRequest(t, reqRetried, "succeeded", "", 200)

	raw, errHandle := mgmtLogDetailWithAttempts(managementRequest{
		Method: "GET", Path: "/logs/attempts",
		Query: map[string][]string{"request_ids": {reqRetried + "," + reqSolo}},
	})
	if errHandle != nil {
		t.Fatalf("mgmtLogDetailWithAttempts: %v", errHandle)
	}
	// Hai lớp vỏ: {ok,result} của ABI, rồi managementResponse bên trong.
	var envelope struct {
		OK     bool               `json:"ok"`
		Result managementResponse `json:"result"`
	}
	if errEnv := json.Unmarshal(raw, &envelope); errEnv != nil {
		t.Fatalf("unwrap envelope: %v", errEnv)
	}
	resp := envelope.Result
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
	}
	var body struct {
		Chains map[string][]store.RequestAttempt `json:"chains"`
	}
	if errBody := json.Unmarshal(resp.Body, &body); errBody != nil {
		t.Fatalf("decode chains: %v", errBody)
	}

	chain := body.Chains[reqRetried]
	if len(chain) != 2 {
		t.Fatalf("chuỗi phải có 2 lượt, có %d", len(chain))
	}
	if chain[0].AttemptNo != 1 || chain[1].AttemptNo != 2 {
		t.Fatalf("chuỗi lệch thứ tự: %d, %d", chain[0].AttemptNo, chain[1].AttemptNo)
	}
	if chain[0].ErrorCode != "upstream_failing" || chain[0].HTTPStatus != 502 {
		t.Errorf("lượt 1 mất lỗi của mình: %+v", chain[0])
	}
	if chain[0].UpstreamAccount == chain[1].UpstreamAccount {
		t.Error("hai lượt phải nằm trên hai credential khác nhau")
	}
	// Điều kiện gốc mà Cậu nêu: key sau không được mang lỗi của key trước.
	if chain[1].ErrorCode != "" || chain[1].HTTPStatus >= 400 {
		t.Errorf("lỗi của lượt 1 dán sang lượt 2: %+v", chain[1])
	}
	if chain[1].TotalTokens != 4200 {
		t.Errorf("lượt thành công mất token: %d", chain[1].TotalTokens)
	}
	// Hàng request chỉ mang kết quả cuối: chuỗi có lượt lỗi trước lượt thành công
	// nên mang nhãn thông tin retry_succeeded (chuẩn HadFailedAttemptBeforeServe),
	// KHÔNG phải mã lỗi của lượt đã retry qua.
	code, errType := logErrorCode(t, db, reqRetried)
	if code != "retry_succeeded" || errType != "retry" {
		t.Errorf("hàng request mang mã của lượt đã retry qua: code=%q type=%q", code, errType)
	}
	// Request một lượt vẫn có mặt trong map (UI tự bỏ chuỗi độ dài 1).
	if len(body.Chains[reqSolo]) != 1 {
		t.Errorf("request một lượt phải có đúng 1 attempt, có %d", len(body.Chains[reqSolo]))
	}
}
