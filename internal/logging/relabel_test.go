package logging

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestRelabelBatchFollowsLastFallback là bài kiểm cuối-đến-cuối của Q51: hàng log
// cũ đi qua janitor phải ra ĐÚNG nhãn mà ClassifyFinal nói, chứ không phải nhãn
// khối CASE trong SQL từng đặt.
//
// Ba hàng dưới đây là ba hình dạng đo được nhiều nhất trên DB thật, và cả ba đều
// từng bị bản cũ gán sai.
func TestRelabelBatchFollowsLastFallback(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "relabel.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})

	now := store.Now()
	// message đi vào host_error_message — cột BẤT BIẾN giữ câu của host, nguồn của
	// bậc 4. error_message giữ CÙNG câu ở đây chỉ để hàng giống dữ liệu thật; vòng
	// gán nhãn được phép ghi đè cột đó và bằng chứng vẫn còn nguyên. Trước v23 hai
	// việc dùng một cột, nên chính vòng này xoá bằng chứng của lần chạy sau.
	seed := func(requestID, outcome, code, message string, status int) {
		t.Helper()
		if _, errExec := db.SQL().Exec(`
			INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
				outcome, error_code, error_message, host_error_message, upstream_status)
			VALUES (?, 'key-q51', 'standard', ?, ?, ?, ?, ?, ?, ?)`,
			requestID, now, now, outcome, code, message, message, status); errExec != nil {
			t.Fatalf("seed log %s: %v", requestID, errExec)
		}
	}
	attempt := func(requestID, cred, outcome, code, message string, status, tokens int) {
		t.Helper()
		no, errRegister := db.RequestAttempts().Register(store.RegisterAttemptInput{
			RequestID: requestID, KeyID: "key-q51", UpstreamAccount: cred,
			Model: "claude-opus-5", Provider: "claude", StartedAt: now,
		})
		if errRegister != nil {
			t.Fatalf("register %s: %v", requestID, errRegister)
		}
		if _, errExec := db.SQL().Exec(`
			UPDATE request_attempts SET outcome = ?, error_code = ?, error_message = ?,
				http_status = ?, total_tokens = ?, input_tokens = ?, output_tokens = CASE WHEN ? > 0 THEN 1 ELSE 0 END
			 WHERE request_id = ? AND attempt_no = ?`,
			outcome, code, message, status, tokens, tokens, tokens, requestID, no); errExec != nil {
			t.Fatalf("seed attempt %s/%d: %v", requestID, no, errExec)
		}
	}

	// A (147 hàng): nhãn cũ 'no_tokens' trong khi nguyên nhân thật nằm ngay ở
	// error_message của chính hàng đó. Đây là bậc thứ tư của chuẩn.
	seed("req-a", "failed", CodeNoTokens,
		"The upstream provider is failing right now. Please retry the request.", 0)
	attempt("req-a", "claude:apikey:a1", "abandoned", "", "", 0, 0)

	// B (3 hàng): lượt cuối THÀNH CÔNG mà hàng log ghi 'failed'.
	seed("req-b", "failed", "upstream_failing", "upstream error: do request failed", 500)
	attempt("req-b", "claude:apikey:b1", "failed", "upstream_failing", "boom", 500, 0)
	attempt("req-b", "claude:apikey:b2", "succeeded", "", "", 200, 640)

	// C (556 hàng): lượt cuối lỗi có mã hẳn hoi — mã và HTTP phải cùng nguồn đó,
	// không lấy status của hàng log.
	seed("req-c", "failed", CodeNoTokens, "", 500)
	attempt("req-c", "claude:apikey:c1", "failed", CodeUpstreamGatewayError,
		"502 Bad Gateway", 502, 0)

	changed, seen := RelabelBatch(db)
	if seen != 3 {
		t.Fatalf("xét %d hàng, muốn 3", seen)
	}
	if changed != 3 {
		t.Errorf("sửa %d hàng, muốn 3 (cả ba nhãn cũ đều sai)", changed)
	}

	read := func(rid string) (string, string, string, int) {
		t.Helper()
		var outcome, code, etype string
		var status int
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(outcome,''), COALESCE(error_code,''), COALESCE(error_type,''),
			       COALESCE(upstream_status,0)
			  FROM request_logs WHERE request_id = ?`, rid).
			Scan(&outcome, &code, &etype, &status); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		return outcome, code, etype, status
	}

	if oc, code, etype, _ := read("req-a"); oc != "failed" ||
		code != CodeUpstreamFailing || etype != "upstream" {
		t.Errorf("req-a → %q/%q/%q, muốn failed/%s/upstream (nguyên nhân nằm ở câu lỗi)",
			oc, code, etype, CodeUpstreamFailing)
	}
	if oc, code, _, status := read("req-b"); oc != "succeeded" ||
		code != CodeRetrySucceeded || status != 0 {
		t.Errorf("req-b → %q/%q/HTTP %d, muốn succeeded/%s/0 (lượt cuối phục vụ được)",
			oc, code, status, CodeRetrySucceeded)
	}
	if oc, code, _, status := read("req-c"); oc != "failed" ||
		code != CodeUpstreamGatewayError || status != 502 {
		t.Errorf("req-c → %q/%q/HTTP %d, muốn failed/%s/502 (mã và HTTP cùng lượt cuối)",
			oc, code, status, CodeUpstreamGatewayError)
	}

	// Con trỏ đã tới hàng cuối ⇒ janitor chốt được là XONG, không quét lại.
	if !db.RelabelDone() {
		t.Errorf("RelabelDone() = false dù đã xét hết bảng")
	}
	// Chạy lại: không hàng nào đổi nữa (phép ghi idempotent).
	if again, _ := RelabelBatch(db); again != 0 {
		t.Errorf("chạy lại sửa %d hàng — phải là 0", again)
	}
}

// Hàng có TOKEN PLUGIN TỰ CỨU phải ra nhãn ĐÃ PHỤC VỤ.
//
// Đây là hình dạng của 15 hàng đo được trên DB thật: thân phản hồi có
// content_block_delta + message_stop và khai output_tokens thật, nhưng đường usage
// của host không mang số về nên request_attempts và usage_records đều trống. Bậc 2
// của ClassifyFinal (AnyOutputServed) chỉ hỏi đúng hai bảng đó, nên cứu được token
// mà không dạy bậc 2 đọc cột cứu thì nhãn chỉ chuyển từ upstream_no_reply sang
// usage_missing — vẫn sai, chỉ đổi tên.
func TestRelabelCountsRecoveredTokensAsServed(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "recovered.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})

	now := store.Now()
	body := `event: content_block_delta` + "\n" +
		`data: {"delta":{"text":"Chào anh"}}` + "\n" +
		`event: message_stop` + "\n" +
		`data: {"type":"message_delta","usage":{"output_tokens":625}}`
	if _, errSeed := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
			outcome, error_code, error_message, response_body,
			output_tokens, recovered_input_tokens)
		VALUES ('req-rec', 'key-q56', 'standard', ?, ?, 'failed', ?,
			'upstream không trả phản hồi nào', ?, 625, 22902)`,
		now, now, CodeUpstreamNoReply, body); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}
	// Lượt gọi DUY NHẤT không bao giờ được claim — đúng như 15 hàng thật.
	if _, errAttempt := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: "req-rec", KeyID: "key-q56", UpstreamAccount: "claude:apikey:x",
		Model: "claude-opus-5", Provider: "claude", StartedAt: now,
	}); errAttempt != nil {
		t.Fatalf("register attempt: %v", errAttempt)
	}
	if _, errMark := db.SQL().Exec(
		`UPDATE request_attempts SET outcome = 'abandoned' WHERE request_id = 'req-rec'`,
	); errMark != nil {
		t.Fatalf("mark abandoned: %v", errMark)
	}

	if _, seen := RelabelBatch(db); seen != 1 {
		t.Fatalf("xét %d hàng, muốn 1", seen)
	}
	var outcome, code string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(error_code,'')
		  FROM request_logs WHERE request_id = 'req-rec'`).
		Scan(&outcome, &code); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if outcome != "succeeded" {
		t.Errorf("outcome = %q, muốn succeeded (token cứu được là bằng chứng đã phục vụ)",
			outcome)
	}
	if code == CodeUsageMissing || code == CodeUpstreamNoReply {
		t.Errorf("code = %q — token đã có mà nhãn vẫn nói mất số liệu/không trả lời", code)
	}
}

// Vòng cửa sổ (Q57) đi HAI CHIỀU, và tính chất khiến điều đó an toàn là BẰNG
// CHỨNG BẤT BIẾN — không phải một cái chặn theo hướng.
//
// Bản trước phải chặn chỉ-được-NÂNG (recentUpgradeOnly). Lý do đo được trên bản
// sao DB thật: vòng không chặn sửa đúng 2 hàng cần sửa nhưng LÀM SAI 18 hàng khác
// (9 hàng canceled→failed, 5 hàng succeeded→usage_missing, 2 hàng
// succeeded→no_tokens). Nguyên nhân KHÔNG phải chiều gán nhãn: ApplyRelabel ghi đè
// error_message bằng câu do plugin sinh, mà evidenceOf lại đọc CHÍNH cột đó làm
// câu lỗi của host, nên lần gán thứ hai đọc bằng chứng mà lần thứ nhất đã xoá.
//
// v23 đưa câu của host sang cột riêng, bất biến. Test này khoá cả hai vế của việc
// đó: vòng được phép HẠ nhãn (đường duy nhất về cho 87 hàng 'succeeded' mà không
// token, không tiền, không cứu được gì), VÀ chạy lại nhiều lần không làm nhãn nhảy.
func TestRelabelRecentIsTwoWayAndStable(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "recent.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})

	now := store.Now()
	// A: hàng 47196 trên DB thật — failed/client_canceled với 183.333 token vào và
	// 916.815 micro đã thu. PHẢI được nâng lên succeeded.
	if _, errExec := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
			outcome, error_code, error_message, host_error_message,
			input_tokens, output_tokens, cost)
		VALUES ('req-upgrade', 'key-q57', 'standard', ?, ?, 'failed', ?,
			'context canceled', 'context canceled', 183333, 6, 916815)`,
		now, now, CodeClientCanceled); errExec != nil {
		t.Fatalf("seed upgrade: %v", errExec)
	}
	no, errRegister := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: "req-upgrade", KeyID: "key-q57", UpstreamAccount: "claude:apikey:q57",
		Model: "claude-opus-5", Provider: "claude", StartedAt: now,
	})
	if errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}
	if _, errMark := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'succeeded', input_tokens = 183333,
			output_tokens = 6, total_tokens = 183339 WHERE request_id = 'req-upgrade' AND attempt_no = ?`,
		no); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	// B: hàng client ngắt THẬT, không token nào. Đây là nhóm 9 hàng mà bản không
	// chặn đã hạ oan từ canceled xuống failed — giờ nó KHÔNG bị hạ nữa, và lý do là
	// host_error_message giữ nguyên "context canceled" qua mọi lần gán lại.
	if _, errKeep := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
			outcome, error_code, error_type, error_message, host_error_message)
		VALUES ('req-keep', 'key-q57', 'standard', ?, ?, 'canceled', ?, 'client',
			'context canceled', 'context canceled')`,
		now, now, CodeClientCanceled); errKeep != nil {
		t.Fatalf("seed keep: %v", errKeep)
	}

	// C: 87 hàng đo được — ghi 'succeeded' KHÔNG mã lỗi mà 0 token, 0 tiền, 0 cứu
	// được, lượt duy nhất 'abandoned'. Nhãn ra đời khi hàng còn mang token của
	// request KHÁC; backfill đã chuyển token về chủ đúng và không vòng nào quay lại.
	// Chỉ vòng HAI CHIỀU sửa được nhóm này.
	if _, errDown := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
			outcome, input_tokens, output_tokens, total_tokens, cost)
		VALUES ('req-downgrade', 'key-q57', 'standard', ?, ?, 'succeeded', 0, 0, 0, 0)`,
		now, now); errDown != nil {
		t.Fatalf("seed downgrade: %v", errDown)
	}
	noDown, errRegDown := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: "req-downgrade", KeyID: "key-q57", UpstreamAccount: "claude:apikey:q57b",
		Model: "claude-opus-5", Provider: "claude", StartedAt: now,
	})
	if errRegDown != nil {
		t.Fatalf("register downgrade: %v", errRegDown)
	}
	if _, errAband := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'abandoned'
		 WHERE request_id = 'req-downgrade' AND attempt_no = ?`, noDown); errAband != nil {
		t.Fatalf("mark abandoned: %v", errAband)
	}

	changed, seen := RelabelRecent(db)
	if seen < 3 {
		t.Fatalf("xét %d hàng, phải thấy cả ba", seen)
	}
	// ĐÚNG 2: một nâng (req-upgrade), một hạ (req-downgrade). req-keep đã nhất quán
	// nên không được đụng tới — nếu con số này là 3 thì vòng đang ghi lại một hàng
	// mà kết luận không đổi, và đó là dấu hiệu nhãn sẽ nhảy mỗi 5 phút.
	if changed != 2 {
		t.Errorf("sửa %d hàng, muốn 2 (một nâng, một hạ; hàng ngắt thật giữ nguyên)", changed)
	}

	read := func(rid string) (string, string) {
		t.Helper()
		var outcome, code string
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(outcome,''), COALESCE(error_code,'')
			  FROM request_logs WHERE request_id = ?`, rid).Scan(&outcome, &code); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		return outcome, code
	}
	if oc, code := read("req-upgrade"); oc != "canceled" || code != CodeClientCanceledAfterServe {
		t.Errorf("req-upgrade → %q/%q, muốn canceled_after_serve", oc, code)
	}
	if oc, code := read("req-keep"); oc != "canceled" || code != CodeClientCanceled {
		t.Errorf("req-keep → %q/%q — hàng ngắt thật không token PHẢI giữ nguyên", oc, code)
	}
	if oc, code := read("req-downgrade"); oc == "succeeded" && code == "" {
		t.Errorf("req-downgrade vẫn đọc là thành công trơn (%q/%q) — 0 token, 0 tiền", oc, code)
	}
	if oc, code := read("req-downgrade"); code != CodeUpstreamNoReply {
		t.Errorf("req-downgrade → %q/%q, muốn mã %s (lượt duy nhất không bao giờ được claim)",
			oc, code, CodeUpstreamNoReply)
	}

	// Chạy lại HAI lượt nữa: không đổi gì. Đây là tính chất mà cái chặn một hướng
	// từng phải giả lập — giờ nó đến từ bằng chứng không bị xoá.
	for lap := 2; lap <= 3; lap++ {
		if again, _ := RelabelRecent(db); again != 0 {
			t.Errorf("lượt %d sửa %d hàng — phải là 0", lap, again)
		}
	}
	if oc, code := read("req-keep"); oc != "canceled" || code != CodeClientCanceled {
		t.Errorf("sau 3 lượt req-keep → %q/%q — bằng chứng đã bị một lượt gán nhãn xoá", oc, code)
	}
}
