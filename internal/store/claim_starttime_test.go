package store

import (
	"fmt"
	"sync"
	"testing"
)

// registerAt đăng ký một attempt với started_at cố định, để test kiểm được phép
// ghép theo MỐC BẮT ĐẦU chứ không theo thứ tự hàng đợi.
func registerAt(t *testing.T, db *DB, requestID, keyID, cred string, startedAt int64) int {
	t.Helper()
	no, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: requestID, KeyID: keyID, UpstreamAccount: cred,
		Model: "claude-opus-5", Provider: "claude", StartedAt: startedAt,
	})
	if errRegister != nil {
		t.Fatalf("register %s: %v", requestID, errRegister)
	}
	return no
}

// TestClaimPicksAttemptByStartTime là test GỐC của Q49.
//
// Trước Q49: Claim lấy "oldest unclaimed" trong cùng (key, credential). Hai
// request chạy song song trên CÙNG credential thì usage của request thứ hai rơi
// vào attempt của request thứ nhất — đo được 3.872 / 9.216 cặp gán sai trên DB
// thật (670 triệu token, 4.018 credit sai chủ).
//
// Sau Q49: usage mang RequestedAt (mốc CPA mở lượt gọi, per-attempt), Claim ghép
// với attempt có started_at gần mốc đó nhất trong ±2s.
func TestClaimPicksAttemptByStartTime(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-A", "key-x")
	seedLog(t, db, "req-B", "key-x")

	const cred = "claude:apikey:shared00"
	base := Now()
	// A mở trước 60 giây, B mở sau. CÙNG key, CÙNG credential.
	registerAt(t, db, "req-A", "key-x", cred, base)
	registerAt(t, db, "req-B", "key-x", cred, base+60_000)

	// Usage của B về TRƯỚC (B trả lời nhanh hơn). Mốc bắt đầu của nó khớp B.
	requestID, attemptNo, ok, errClaim := db.RequestAttempts().Claim("key-x", cred,
		AttemptUsage{Model: "claude-opus-5", TotalTokens: 500, Cost: 1200,
			Outcome: "succeeded", HTTPStatus: 200},
		base+60_000+120) // lệch 120ms so với started_at của B
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("claim thất bại dù có attempt trong cửa sổ")
	}
	if requestID != "req-B" {
		t.Fatalf("requestID = %q, muốn req-B (ghép theo mốc bắt đầu, không theo hàng đợi)", requestID)
	}
	if attemptNo != 1 {
		t.Errorf("attempt_no = %d, muốn 1", attemptNo)
	}

	// A vẫn còn trống — đây là điều Q49 sửa: trước đây A bị B chiếm.
	attemptsA, _ := db.RequestAttempts().ListByRequest("req-A")
	if len(attemptsA) != 1 {
		t.Fatalf("req-A có %d attempt, muốn 1", len(attemptsA))
	}
	if attemptsA[0].TotalTokens != 0 {
		t.Errorf("req-A bị cộng %d token của request khác", attemptsA[0].TotalTokens)
	}
	if attemptsA[0].ClaimedAt != 0 {
		t.Errorf("req-A đã bị claim (claimed_at=%d) dù usage không phải của nó",
			attemptsA[0].ClaimedAt)
	}

	// Usage của A về sau, mốc khớp A.
	ridA, _, okA, errA := db.RequestAttempts().Claim("key-x", cred,
		AttemptUsage{Model: "claude-opus-5", TotalTokens: 300, Cost: 700,
			Outcome: "succeeded", HTTPStatus: 200},
		base+90)
	if errA != nil || !okA {
		t.Fatalf("claim A: ok=%v err=%v", okA, errA)
	}
	if ridA != "req-A" {
		t.Errorf("requestID = %q, muốn req-A", ridA)
	}
}

// TestClaimFallsBackWithoutStartTime: host không gửi RequestedAt (đường
// in-executor retry) thì Claim phải quay về hàng đợi cũ, không được bỏ usage —
// đó là tiền thật.
func TestClaimFallsBackWithoutStartTime(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-noclock", "key-y")
	const cred = "claude:apikey:noclock0"
	registerAt(t, db, "req-noclock", "key-y", cred, Now())

	requestID, _, ok, errClaim := db.RequestAttempts().Claim("key-y", cred,
		AttemptUsage{TotalTokens: 42, Cost: 99, Outcome: "succeeded"}, 0)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("usageStartMs=0 phải rơi về hàng đợi cũ, không được bỏ usage")
	}
	if requestID != "req-noclock" {
		t.Errorf("requestID = %q, muốn req-noclock", requestID)
	}
}

// TestClaimFallsBackWhenWindowEmpty: có mốc nhưng lệch quá xa mọi attempt (ví
// dụ clock của host lệch) — vẫn phải gán được, không bỏ tiền.
func TestClaimFallsBackWhenWindowEmpty(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-far", "key-z")
	const cred = "claude:apikey:farclock"
	base := Now()
	registerAt(t, db, "req-far", "key-z", cred, base)

	// Mốc lệch 10 phút: ngoài cả ±2s và ±30s.
	requestID, _, ok, errClaim := db.RequestAttempts().Claim("key-z", cred,
		AttemptUsage{TotalTokens: 7, Cost: 11, Outcome: "succeeded"},
		base+600_000)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("lệch mốc quá xa vẫn phải rơi về hàng đợi cũ")
	}
	if requestID != "req-far" {
		t.Errorf("requestID = %q, muốn req-far", requestID)
	}
}

// TestClaimConcurrentRequestsEachGetOwnUsage: 16 request song song trên cùng
// key + credential, mỗi cái một usage. Mỗi attempt phải nhận ĐÚNG usage của nó.
// Đây là hình dạng thật đã đo trên production (16 request chồng nhau).
func TestClaimConcurrentRequestsEachGetOwnUsage(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:parallel"
	const n = 16
	base := Now()

	starts := make([]int64, n)
	for i := 0; i < n; i++ {
		rid := fmt.Sprintf("req-p%02d", i)
		seedLog(t, db, rid, "key-p")
		// Mỗi request mở cách nhau 5 giây — ngoài cửa sổ ±2s của nhau, nên phép
		// ghép theo mốc phải phân biệt được từng cái.
		starts[i] = base + int64(i)*5_000
		registerAt(t, db, rid, "key-p", cred, starts[i])
	}

	var wg sync.WaitGroup
	type got struct {
		rid string
		tok int64
	}
	results := make([]got, n)
	// Gửi usage theo thứ tự NGƯỢC để chứng minh không phụ thuộc thứ tự đến.
	for i := n - 1; i >= 0; i-- {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok := int64(1000 + i)
			rid, _, ok, errClaim := db.RequestAttempts().Claim("key-p", cred,
				AttemptUsage{TotalTokens: tok, Cost: tok * 2,
					Outcome: "succeeded", HTTPStatus: 200},
				starts[i]+50)
			if errClaim != nil || !ok {
				return
			}
			results[i] = got{rid: rid, tok: tok}
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		want := fmt.Sprintf("req-p%02d", i)
		if results[i].rid != want {
			t.Errorf("usage %d gán vào %q, muốn %q", i, results[i].rid, want)
			continue
		}
		attempts, _ := db.RequestAttempts().ListByRequest(want)
		if len(attempts) != 1 {
			t.Errorf("%s có %d attempt", want, len(attempts))
			continue
		}
		if attempts[0].TotalTokens != int64(1000+i) {
			t.Errorf("%s có %d token, muốn %d", want,
				attempts[0].TotalTokens, 1000+i)
		}
	}
}

// TestClaimLeavesRecoveredToAttachUsage khoá luật MỘT CHỦ cho việc "host đã khai
// số thật nên bỏ phần plugin cứu": chủ đó là AttachUsage, không phải Claim.
//
// Bản Q58 cho Claim tự dọn recovered_* của hàng log, với lý do "usage về muộn
// không đi qua AttachUsage". Lý do đó sai — hooks.handleUsage gọi billing.Charge
// (→ Claim) rồi NGAY SAU đó gọi AttachUsage với chính requestID Claim vừa trả
// về. Và khối đó tạo ra đúng lỗi nó định chữa: xoá phần cứu TRƯỚC thì vế trừ của
// AttachUsage đọc được 0 và không trừ gì, nên token vào tổng HAI LẦN (đo trên DB
// thật: 22.437 hàng có total sai, ví dụ hàng 52557 tự khai 73.607 mà DB ghi
// 146.793).
//
// Test đi đúng chuỗi hook thật, nên nó bắt cả hai chiều: Claim lấn sân, hay
// AttachUsage mất vế trừ.
func TestClaimLeavesRecoveredToAttachUsage(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-rec", "key-r")

	// Plugin đọc lại token vào từ thân phản hồi trước khi usage của host về.
	if _, errSave := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: "req-rec", InputTokens: 265678,
	}); errSave != nil {
		t.Fatalf("save recovered: %v", errSave)
	}

	const cred = "claude:apikey:rec00001"
	base := Now()
	registerAt(t, db, "req-rec", "key-r", cred, base)

	requestID, _, ok, errClaim := db.RequestAttempts().Claim("key-r", cred,
		AttemptUsage{Model: "claude-opus-5", InputTokens: 265678, OutputTokens: 46,
			TotalTokens: 265724, Cost: 43843, Outcome: "succeeded", HTTPStatus: 200},
		base+100)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("claim thất bại")
	}
	if requestID != "req-rec" {
		t.Fatalf("requestID = %q, muốn req-rec", requestID)
	}

	// Sau Claim: cột cứu của hàng log còn NGUYÊN. Claim là chủ của bảng attempt;
	// nó không có bằng chứng nào về hàng log mà AttachUsage không có.
	var recovered, total int64
	var source string
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(recovered_input_tokens,0),
		total_tokens, COALESCE(usage_source,'') FROM request_logs
		WHERE request_id = 'req-rec'`).Scan(&recovered, &total, &source); errRow != nil {
		t.Fatalf("đọc sau claim: %v", errRow)
	}
	if recovered != 265678 {
		t.Errorf("Claim đã đụng recovered_input_tokens: %d, muốn giữ 265678", recovered)
	}
	// Nhãn NGUỒN thay cho cột trạng thái đã bỏ: nó nói con số đang hiển thị đến từ
	// đâu, và đó là câu duy nhất cần lưu.
	if source != "body" {
		t.Errorf("Claim đã đụng usage_source: %q, muốn giữ 'body'", source)
	}

	// Đúng thứ tự thật: AttachUsage chạy ngay sau, với cùng requestID.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: requestID, InputTokens: 265678, OutputTokens: 46,
		TotalTokens: 265724, Cost: 43843,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var input int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(recovered_input_tokens,0),
		input_tokens, total_tokens, COALESCE(usage_source,'') FROM request_logs
		WHERE request_id = 'req-rec'`).
		Scan(&recovered, &input, &total, &source); errRow != nil {
		t.Fatalf("đọc sau attach: %v", errRow)
	}
	if recovered != 0 {
		t.Errorf("recovered_input_tokens = %d sau khi host khai, muốn 0", recovered)
	}
	// Số của host thắng, và nhãn nguồn đi theo con số — thứ tự tin cậy một chiều
	// host > body > estimated. Nhãn 'superseded' của cột trạng thái cũ không còn:
	// nó là một trạng thái thứ 14 chỉ để nói điều mà nhãn nguồn đã nói.
	if source != "host" {
		t.Errorf("usage_source = %q sau khi host khai, muốn 'host'", source)
	}
	if input != 265678 {
		t.Errorf("input_tokens = %d, muốn 265678", input)
	}
	// 265.678 (phần cứu đã cộng vào tổng) + 265.724 (tổng host mang tới)
	// − 265.678 (phần cứu bị thay thế). Nếu Claim dọn trước, số này là 531.402.
	if total != 265724 {
		t.Errorf("total_tokens = %d, muốn 265724 (không được đếm token vào hai lần)", total)
	}
}

// TestAttachUsageKeepsRecoveredForDimensionHostDidNotDeclare: host khai MỘT chiều
// thì AttachUsage chỉ dọn phần cứu của CHÍNH chiều đó. Chiều host vẫn im lặng thì
// phần cứu là con số duy nhất đúng — dọn cả hai là quay lại đúng lỗi Q56 đã vá
// (tổng hợp xoá công của vòng cứu).
//
// Trước đây phép dọn theo-chiều này bị đặt trong Claim; nó đã dời hẳn về
// AttachUsage (chủ duy nhất của recovered_* trên hàng log). Test đi qua đúng
// AttachUsage — nơi luật thực sự sống — chứ không qua Claim nữa.
func TestAttachUsageKeepsRecoveredForDimensionHostDidNotDeclare(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-half", "key-h")
	if _, errSeed := db.SQL().Exec(`UPDATE request_logs
		   SET recovered_input_tokens = 1000, recovered_output_tokens = 2495
		 WHERE request_id = 'req-half'`); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}

	// Host khai token VÀO nhưng không khai token RA.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-half", InputTokens: 5000, OutputTokens: 0,
		TotalTokens: 5000, Cost: 1234,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var ri, ro int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(recovered_input_tokens,0),
		COALESCE(recovered_output_tokens,0) FROM request_logs
		WHERE request_id = 'req-half'`).Scan(&ri, &ro); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if ri != 0 {
		t.Errorf("chiều VÀO host đã khai: recovered_input = %d, muốn 0", ri)
	}
	if ro != 2495 {
		t.Errorf("chiều RA host không khai: recovered_output = %d, muốn giữ 2495", ro)
	}
}
