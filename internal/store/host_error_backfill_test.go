package store

import "testing"

// Cột host_error_message là BẰNG CHỨNG, không phải kết luận. Ba tính chất dưới đây
// là những gì làm nó khác error_message, và cùng nhau chúng cắt vòng tròn mà v23
// sinh ra để cắt: ApplyRelabel ghi đè error_message bằng câu do plugin sinh, còn
// bộ đọc bằng chứng lại đọc chính cột đó — lần gán nhãn thứ hai đọc kết luận của
// lần thứ nhất, và trên bản sao DB thật việc đó làm sai 18 hàng.

// Finalize chạy nhiều lần cho một request (host dispatch mỗi model execution).
// Câu của lần ĐẦU gần nhất với nguyên nhân thật, nên cột này chỉ điền khi trống.
func TestHostErrorMessageIsWriteOnce(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-once", "key-h")

	if errFirst := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: "req-once", Outcome: "failed", ErrorCode: "upstream_failing",
		ErrorMessage:     "The upstream provider is failing right now",
		HostErrorMessage: "The upstream provider is failing right now",
	}); errFirst != nil {
		t.Fatalf("finalize 1: %v", errFirst)
	}
	// Lần hai mang câu KHÁC, và error_message (cột hiển thị) phải đi theo nó.
	if errSecond := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: "req-once", Outcome: "failed", ErrorCode: "no_tokens",
		ErrorMessage:     "không lượt gọi nào sinh token",
		HostErrorMessage: "không lượt gọi nào sinh token",
	}); errSecond != nil {
		t.Fatalf("finalize 2: %v", errSecond)
	}

	var display, host string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(error_message,''), COALESCE(host_error_message,'')
		  FROM request_logs WHERE request_id = 'req-once'`).Scan(&display, &host); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if display != "không lượt gọi nào sinh token" {
		t.Errorf("error_message = %q — cột HIỂN THỊ phải theo kết luận mới nhất", display)
	}
	if host != "The upstream provider is failing right now" {
		t.Errorf("host_error_message = %q — cột BẰNG CHỨNG bị ghi đè, đúng vòng tròn v23 cắt", host)
	}
}

// Vòng điền cho dữ liệu cũ KHÔNG được copy câu do chính plugin viết: làm vậy là
// đưa kết luận cũ vào cột bằng chứng, tức tái tạo vòng tròn ở một cột mới.
func TestBackfillHostErrorNeverCopiesPluginPhrase(t *testing.T) {
	db := raTestDB(t)

	// A: câu THẬT của host còn ở error_message (3.633 hàng đo được) → phải copy.
	seedLog(t, db, "req-real", "key-h")
	if _, errA := db.SQL().Exec(`
		UPDATE request_logs SET error_message = 'model is disabled: claude-fable-5'
		 WHERE request_id = 'req-real'`); errA != nil {
		t.Fatalf("seed A: %v", errA)
	}

	// B: câu do PLUGIN viết, và KHÔNG lượt nào có câu → không được copy, và hàng
	// này cũng không phải ứng viên.
	seedLog(t, db, "req-plugin", "key-h")
	if _, errB := db.SQL().Exec(`
		UPDATE request_logs SET error_message = 'không lượt gọi nào sinh token'
		 WHERE request_id = 'req-plugin'`); errB != nil {
		t.Fatalf("seed B: %v", errB)
	}

	// C: câu ở tầng log ĐÃ BỊ ghi đè, nhưng lượt cuối còn câu thật (104 hàng đo
	// được cứu lại được đúng theo đường này).
	seedLog(t, db, "req-rescue", "key-h")
	if _, errC := db.SQL().Exec(`
		UPDATE request_logs SET error_message = 'upstream không trả phản hồi nào'
		 WHERE request_id = 'req-rescue'`); errC != nil {
		t.Fatalf("seed C: %v", errC)
	}
	no, errReg := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-rescue", KeyID: "key-h", UpstreamAccount: "claude:apikey:h1",
		Model: "claude-opus-5", Provider: "claude", StartedAt: Now(),
	})
	if errReg != nil {
		t.Fatalf("register: %v", errReg)
	}
	if _, errMark := db.SQL().Exec(`
		UPDATE request_attempts SET error_message = 'connection reset by peer'
		 WHERE request_id = 'req-rescue' AND attempt_no = ?`, no); errMark != nil {
		t.Fatalf("mark attempt: %v", errMark)
	}

	if _, errFill := db.BackfillHostErrorBatch(500); errFill != nil {
		t.Fatalf("backfill: %v", errFill)
	}
	if !db.HostErrorBackfillDone() {
		t.Error("một lô 500 phải đi hết 3 hàng, mà cờ Done vẫn false")
	}

	read := func(rid string) string {
		t.Helper()
		var host string
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(host_error_message,'') FROM request_logs WHERE request_id = ?`,
			rid).Scan(&host); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		return host
	}
	if got := read("req-real"); got != "model is disabled: claude-fable-5" {
		t.Errorf("req-real → %q, câu thật của host không được copy", got)
	}
	if got := read("req-plugin"); got != "" {
		t.Errorf("req-plugin → %q — câu do plugin viết bị đưa vào cột bằng chứng", got)
	}
	if got := read("req-rescue"); got != "connection reset by peer" {
		t.Errorf("req-rescue → %q, phải cứu câu thật từ lượt cuối", got)
	}

	// Chạy lại: không hàng nào đổi nữa (cột đã có giá trị, và hàng B không bao giờ
	// là ứng viên). Vòng janitor chạy mỗi 5 phút nên tính chất này là bắt buộc.
	if filled, errAgain := db.BackfillHostErrorBatch(500); errAgain != nil {
		t.Fatalf("backfill 2: %v", errAgain)
	} else if filled != 0 {
		t.Errorf("lượt hai điền %d hàng — phải là 0", filled)
	}
}

// CỬA CỨU LÀ ĐIỀU KIỆN ỨNG VIÊN, KHÔNG PHẢI MỘT CỘT TRẠNG THÁI.
//
// Test này thay ba test cũ (TestRecoveryReopensWhenHostNumberVanished,
// TestNoneVerdictWithBodyIsReconsidered, TestEstimatedRowWithBodyUsageIsReconsidered).
// Cả ba khoá cùng một chuyện — "nhãn X phải được mở lại" — và mỗi lần thêm một nhãn
// mới lại phải thêm một test nữa, vì cột recovery_state là cửa gác. Bỏ cột đó thì
// câu hỏi chỉ còn một: hàng này CÓ TOKEN chưa.
//
// Đo trên hệ thật 2026-09-01: ma trận trạng thái trước khi bỏ cột có 13 tổ hợp cho
// một câu hỏi hai nhánh, trong đó 54 hàng vừa mang 'host' (host ĐÃ khai 186.185 và
// 197.277 token) vừa mang 'none' ("thân không khai gì") cùng lúc.
func TestRecoveryCandidatesAreDefinedByTokensNotByState(t *testing.T) {
	db := raTestDB(t)

	// A: chưa có token nào, còn thân → ứng viên. Trước đây hàng này phải mang đúng
	// một trong các nhãn '' / 'superseded' / 'none' / 'estimated' mới được xét lại.
	seedLog(t, db, "req-open", "key-r")
	if _, errA := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?,
			response_body = '{"usage":{"input_tokens":22902}}'
		 WHERE request_id = 'req-open'`, Now()); errA != nil {
		t.Fatalf("seed A: %v", errA)
	}

	// B: host ĐÃ khai token → không phải ứng viên, và không nhãn nào cần nói điều đó.
	seedLog(t, db, "req-has-host", "key-r")
	if _, errB := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?, input_tokens = 5000,
			output_tokens = 20, response_body = '{"usage":{"input_tokens":5000}}'
		 WHERE request_id = 'req-has-host'`, Now()); errB != nil {
		t.Fatalf("seed B: %v", errB)
	}

	// C: đã cứu được rồi → không phải ứng viên.
	seedLog(t, db, "req-recovered", "key-r")
	if _, errC := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?, recovered_input_tokens = 22902,
			response_body = '{"usage":{"input_tokens":22902}}'
		 WHERE request_id = 'req-recovered'`, Now()); errC != nil {
		t.Fatalf("seed C: %v", errC)
	}

	// D: không còn thân VÀ không có request_bytes → không còn gì để đọc, cũng không
	// có gì để đếm.
	seedLog(t, db, "req-purged", "key-r")
	if _, errD := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?, output_tokens = 7, response_body = ''
		 WHERE request_id = 'req-purged'`, Now()); errD != nil {
		t.Fatalf("seed D: %v", errD)
	}

	// E: thân đã bị purge NHƯNG còn request_bytes → VẪN là ứng viên, vì nhánh tự đếm
	// chỉ cần độ dài. Đây là nhóm mà cột trạng thái cũ khoá lại: nó đã kết luận
	// 'none' ("thân không khai") và coi đó là câu trả lời cuối cùng.
	seedLog(t, db, "req-bytes-only", "key-r")
	if _, errE := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?, response_body = '', request_bytes = 400000
		 WHERE request_id = 'req-bytes-only'`, Now()); errE != nil {
		t.Fatalf("seed E: %v", errE)
	}

	// F: chưa đóng → chưa tới lượt. KHÔNG bị loại vĩnh viễn: không còn con trỏ nào
	// bước qua nó, nên vòng sau nó vẫn ở đây (xem
	// logging.TestRowSkippedOnceIsStillReconsidered).
	seedLog(t, db, "req-inflight", "key-r")
	if _, errF := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = 0,
			response_body = '{"choices":[{"delta":{"content":"dang chay"}}]}'
		 WHERE request_id = 'req-inflight'`); errF != nil {
		t.Fatalf("seed F: %v", errF)
	}

	got, errList := db.RequestLogs().RecoveryCandidates(100)
	if errList != nil {
		t.Fatalf("candidates: %v", errList)
	}
	seen := map[string]bool{}
	for _, c := range got {
		seen[c.RequestID] = true
	}
	for _, want := range []string{"req-open", "req-bytes-only"} {
		if !seen[want] {
			t.Errorf("%s KHÔNG phải ứng viên — hàng chưa có token mà cửa vẫn đóng", want)
		}
	}
	for _, reject := range []string{"req-has-host", "req-recovered", "req-purged", "req-inflight"} {
		if seen[reject] {
			t.Errorf("%s là ứng viên — vòng cứu sẽ ghi lên hàng đã có số, hoặc kết luận"+
				" trên một thân còn đang dài ra", reject)
		}
	}

	// Cổng của janitor phải nói CÙNG một chuyện với câu đọc ứng viên: hai điều kiện
	// lệch nhau thì cổng chốt "xong" trong khi vẫn còn hàng, vòng cứu không bao giờ
	// chạy và không có dòng lỗi nào để đọc.
	if pending := db.RequestLogs().RecoveryPending(); pending != int64(len(got)) {
		t.Errorf("RecoveryPending = %d nhưng Candidates trả %d hàng — cổng và câu đọc"+
			" lệch nhau", pending, len(got))
	}
}

// Bằng chứng "thân đã có nội dung" chỉ được có MỘT định nghĩa.
//
// Trước bản này luật có hai bản viết tay: một Go (logging.ResponseHasRealContent)
// và một khối LIKE trong RelabelCandidates. Chúng đã lệch nhau thật — bản SQL thiếu
// `"content":""` nên gán "có nội dung" cho 6 hàng mà bản Go gán "im lặng", và nhãn
// nhảy tuỳ theo đường nào chạy sau. Trước đó bản SQL còn bỏ sót cả stream kiểu
// OpenAI (287 hàng) và mọi phản hồi tool_use.
//
// Giờ câu SQL được SINH RA từ cùng danh sách. Test này chạy cả hai đường trên cùng
// một tập thân phản hồi và đòi chúng khớp từng hàng — nếu ai đó thêm một dấu hiệu
// mà chỉ sửa một bên, test đỏ ngay.
func TestContentEvidenceGoAndSQLAgree(t *testing.T) {
	db := raTestDB(t)

	bodies := []struct {
		name string
		body string
	}{
		{"trống", ""},
		{"claude mở stream rồi im lặng", `{"type":"message_start","message":{"content":[]}}`},
		{"claude có nội dung", `{"type":"content_block_delta","delta":{"text":"hi"}}`},
		{"claude kết thúc tử tế", `{"type":"message_stop"}`},
		{"claude tool_use", `{"type":"content_block_start","content_block":{"type":"tool_use"}}`},
		{"openai delta", `{"choices":[{"delta":{"content":"hi"}}]}`},
		{"openai delta có khoảng trắng", `{"choices":[{"delta": {"content":"hi"}}]}`},
		{"openai suy luận", `{"choices":[{"delta":{"reasoning_content":"nghĩ"}}]}`},
		{"openai gọi công cụ", `{"choices":[{"delta":{"tool_calls":[{}]}}]}`},
		{"openai kết thúc", `{"choices":[{"finish_reason":"stop"}]}`},
		{"openai hết độ dài", `{"choices":[{"finish_reason":"length"}]}`},
		{"json một cục có nội dung", `{"content":"xin chào"}`},
		{"json một cục content rỗng", `{"content":""}`},
		{"json một cục mảng rỗng", `{"content": []}`},
		{"chỉ có usage-node", `{"usage":{"input_tokens":22902}}`},
		{"upstream trả lỗi ngay", `{"error":{"message":"boom"}}`},
		{"nhiều frame, frame cuối text rỗng",
			`{"type":"content_block_delta","delta":{"text":"a"}}` + "\n" + `{"delta":{"text":""}}`},
	}
	for i, b := range bodies {
		if _, errSeed := db.SQL().Exec(`
			INSERT INTO request_logs (request_id, key_id, mode, created_at, response_body)
			VALUES (?, 'key-ce', 'full', ?, ?)`,
			"req-ce-"+string(rune('a'+i)), Now(), b.body); errSeed != nil {
			t.Fatalf("seed %s: %v", b.name, errSeed)
		}
	}

	rows, errQuery := db.SQL().Query(`
		SELECT request_id, COALESCE(response_body,''), ` +
		contentEvidenceSQL("response_body") + `
		  FROM request_logs WHERE key_id = 'key-ce' ORDER BY id`)
	if errQuery != nil {
		t.Fatalf("query: %v", errQuery)
	}
	defer func() { _ = rows.Close() }()
	checked := 0
	for rows.Next() {
		var rid, body string
		var sqlSays int
		if errScan := rows.Scan(&rid, &body, &sqlSays); errScan != nil {
			t.Fatalf("scan: %v", errScan)
		}
		checked++
		if goSays := HasContentEvidence(body); goSays != (sqlSays != 0) {
			t.Errorf("%s: Go=%v nhưng SQL=%v — hai đường lệch nhau, nhãn sẽ nhảy"+
				" tuỳ đường nào chạy sau", rid, goSays, sqlSays != 0)
		}
	}
	if errRows := rows.Err(); errRows != nil {
		t.Fatalf("iterate: %v", errRows)
	}
	if checked != len(bodies) {
		t.Fatalf("xét %d thân, muốn %d", checked, len(bodies))
	}

	// Và luật phải ĐÚNG, không chỉ nhất quán: mảng content rỗng của message_start
	// KHÔNG là nội dung (30 hàng từng bị gán usage_missing vì việc này), còn stream
	// OpenAI thì LÀ (287 hàng từng bị gán "upstream không trả lời").
	if HasContentEvidence(`{"type":"message_start","message":{"content":[]}}`) {
		t.Error("mảng content RỖNG của message_start bị đọc thành đã có nội dung")
	}
	if !HasContentEvidence(`{"choices":[{"delta":{"content":"hi"}}]}`) {
		t.Error("stream kiểu OpenAI bị đọc thành upstream không trả lời")
	}
}

// Bằng chứng "thân đã có nội dung" phải SỐNG LÂU HƠN thân.
//
// Bậc 7 của chuẩn phân loại đọc thân để phân biệt "upstream im lặng" với "token bị
// mất ở đường usage". Nhưng thân là dữ liệu khách hàng và PurgeExpired xoá nó khi
// hết TTL — đo trên DB thật 2026-08-31: 15.971/20.240 hàng mode=full đã mất thân.
// Nên nếu bằng chứng CHỈ nằm trong thân thì nó chết theo lịch giữ dữ liệu, và mỗi
// lần gán nhãn lại sau đó hạ usage_missing xuống no_tokens. Chạy thử vòng gán nhãn
// hai chiều trên bản sao DB thật: đúng 40 hàng bị hạ, cả 40 đều đã mất thân.
//
// Dấu là một số 0/1, không phải nội dung, nên nó được phép sống lâu hơn TTL.
func TestContentEvidenceOutlivesThePurgedBody(t *testing.T) {
	db := raTestDB(t)
	past := Now() - 1000

	// A: thân CÓ nội dung và TTL đã hết → purge xoá thân, dấu phải được đóng.
	seedLog(t, db, "req-purge-content", "key-p")
	if _, errA := db.SQL().Exec(`
		UPDATE request_logs SET mode = 'full', purge_after = ?,
			response_body = '{"type":"content_block_delta","delta":{"text":"hi"}}'
		 WHERE request_id = 'req-purge-content'`, past); errA != nil {
		t.Fatalf("seed A: %v", errA)
	}

	// B: thân chỉ MỞ stream rồi im lặng, TTL đã hết → dấu phải là 0, không phải 1.
	// Đây là 30 hàng từng bị gán usage_missing oan vì message_start luôn mang
	// `"content":[]`.
	seedLog(t, db, "req-purge-silent", "key-p")
	if _, errB := db.SQL().Exec(`
		UPDATE request_logs SET mode = 'full', purge_after = ?,
			response_body = '{"type":"message_start","message":{"content":[]}}'
		 WHERE request_id = 'req-purge-silent'`, past); errB != nil {
		t.Fatalf("seed B: %v", errB)
	}

	// C: thân CÓ nội dung nhưng TTL CHƯA hết → không bị chạm, bằng chứng thật vẫn ở
	// nguyên trong thân.
	seedLog(t, db, "req-keep-body", "key-p")
	if _, errC := db.SQL().Exec(`
		UPDATE request_logs SET mode = 'full', purge_after = ?,
			response_body = '{"type":"content_block_delta","delta":{"text":"hi"}}'
		 WHERE request_id = 'req-keep-body'`, Now()+3_600_000); errC != nil {
		t.Fatalf("seed C: %v", errC)
	}

	if _, errPurge := db.RequestLogs().PurgeExpired(); errPurge != nil {
		t.Fatalf("purge: %v", errPurge)
	}

	readFlag := func(rid string) (int, string) {
		t.Helper()
		var flag int
		var body string
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(had_response_content,0), COALESCE(response_body,'')
			  FROM request_logs WHERE request_id = ?`, rid).Scan(&flag, &body); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		return flag, body
	}

	if flag, body := readFlag("req-purge-content"); flag != 1 || body != "" {
		t.Errorf("req-purge-content → dấu %d, thân %q — thân phải bị xoá VÀ dấu phải đóng"+
			" (nếu không nhãn usage_missing sẽ bị hạ xuống no_tokens ở lần gán lại)", flag, body)
	}
	if flag, _ := readFlag("req-purge-silent"); flag != 0 {
		t.Errorf("req-purge-silent → dấu %d, phải là 0: mảng content RỖNG của"+
			" message_start không phải nội dung", flag)
	}
	if _, body := readFlag("req-keep-body"); body == "" {
		t.Error("req-keep-body bị xoá thân dù TTL chưa hết")
	}

	// Và câu đọc bằng chứng phải THẤY dấu đó, không chỉ thấy thân.
	rows, errRows := db.RelabelCandidates(0, 100)
	if errRows != nil {
		t.Fatalf("candidates: %v", errRows)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.RequestID] = r.ResponseHasContent
	}
	if !seen["req-purge-content"] {
		t.Error("hàng đã mất thân mà dấu đã đóng vẫn bị đọc là 'không có nội dung' —" +
			" bằng chứng chết theo TTL, đúng 40 hàng đo được")
	}
	if seen["req-purge-silent"] {
		t.Error("hàng upstream im lặng bị đọc là đã có nội dung")
	}
	if !seen["req-keep-body"] {
		t.Error("hàng còn thân bị đọc là không có nội dung")
	}
}

// Phần cứu phải áp ĐÚNG quy ước cache mà mọi chỗ khác áp.
//
// Đường cứu đọc BA SỐ TÁCH RỜI từ thân (input / cache_read / cache_creation), còn
// total_tokens là MỘT tổng. Bản trước cộng cả ba vô điều kiện, nên với provider
// khai input ĐÃ GỒM cache (32/32 hàng cứu được trên DB thật thoả input >= cache)
// tổng gấp đúng đôi: hàng 57736 cứu 71.593 với cache_read 71.591 mà total ghi
// 143.184.
//
// Quy ước đọc TỪ HÌNH DẠNG TRƯỜNG (cờ CacheSeparate mà tầng logging đặt theo tên
// trường có mặt trong thân), KHÔNG từ độ lớn con số. DeriveAttemptTotals và hai
// file UI thôi suy lại quy ước cùng bản này — bốn bản của một luật thì chắc chắn
// lệch nhau, và bản cũ đã bỏ mất 254.371.691 token.
func TestRecoveredInputFollowsTheCacheConvention(t *testing.T) {
	db := raTestDB(t)

	// QUY ƯỚC ĐỌC TỪ CacheSeparate — cờ mà tầng logging đặt theo TÊN TRƯỜNG có mặt
	// trong thân, không theo độ lớn con số.
	//
	// Ca 2 và ca 3 dưới đây là bằng chứng vì sao phải vậy: hàng 26571 (input
	// 102.829, cache_read 102.232, kiểu Anthropic → TÁCH RỜI) và hàng 59568 (input
	// 1.198.022, cache_read 1.197.991, kiểu OpenAI → TẬP CON) có CÙNG quan hệ độ
	// lớn input > cache mà cần HAI kết quả khác nhau. Phép so số cũ trả cùng một
	// đáp án cho cả hai, và trên 2.307 hàng claude:apikey nó bỏ mất 254.371.691
	// token.
	cases := []struct {
		name          string
		requestID     string
		input         int64
		cacheRead     int64
		cacheCreate   int64
		separate      bool
		wantRecovered int64
	}{
		{
			// Hàng 57736: hình dạng OpenAI — cache là TẬP CON của input.
			name: "cache LÀ TẬP CON của input", requestID: "req-merged",
			input: 71593, cacheRead: 71591, wantRecovered: 71593,
		},
		{
			// Hình dạng Anthropic Messages, input NHỎ hơn cache.
			name: "cache TÁCH RỜI, input nhỏ hơn", requestID: "req-separate",
			input: 2, cacheRead: 561602, separate: true, wantRecovered: 561604,
		},
		{
			// Hình dạng Anthropic Messages, input LỚN hơn cache — hàng 26571. Phép
			// so số cũ đọc thành "đã gồm" và bỏ mất đúng phần cache ở đây.
			name: "cache TÁCH RỜI, input lớn hơn", requestID: "req-sep-big",
			input: 102829, cacheRead: 102232, separate: true, wantRecovered: 205061,
		},
		{
			name: "không cache", requestID: "req-nocache",
			input: 22902, wantRecovered: 22902,
		},
	}
	for _, tc := range cases {
		seedLog(t, db, tc.requestID, "key-cv")
		saved, errSave := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
			RequestID: tc.requestID, InputTokens: tc.input,
			CacheReadTokens: tc.cacheRead, CacheCreationTokens: tc.cacheCreate,
			CacheSeparate: tc.separate,
		})
		if errSave != nil {
			t.Fatalf("%s: save: %v", tc.name, errSave)
		}
		if !saved {
			t.Fatalf("%s: không ghi được", tc.name)
		}
		var recovered, total, ccRead, ccNew int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(recovered_input_tokens,0), COALESCE(total_tokens,0),
			       COALESCE(cache_read_tokens,0), COALESCE(cache_creation_tokens,0)
			  FROM request_logs WHERE request_id = ?`, tc.requestID).
			Scan(&recovered, &total, &ccRead, &ccNew); errRow != nil {
			t.Fatalf("%s: read: %v", tc.name, errRow)
		}
		if recovered != tc.wantRecovered {
			t.Errorf("%s: recovered_input_tokens = %d, muốn %d", tc.name, recovered, tc.wantRecovered)
		}
		// total và cột cứu phải NÓI CÙNG một số: cột cứu giữ con số ĐÃ GỘP, nên tổng
		// bằng đúng nó. Gấp đôi ở đây là lỗi đo được ở 13 hàng.
		if total != tc.wantRecovered {
			t.Errorf("%s: total_tokens = %d, muốn %d (gấp đôi nghĩa là cache bị cộng hai lần)",
				tc.name, total, tc.wantRecovered)
		}
		// Ba cột thành phần vẫn giữ nguyên từng số: chúng là bằng chứng đọc từ thân.
		if ccRead != tc.cacheRead || ccNew != tc.cacheCreate {
			t.Errorf("%s: cache_read/creation = %d/%d, muốn %d/%d",
				tc.name, ccRead, ccNew, tc.cacheRead, tc.cacheCreate)
		}
	}
}

// CỜ BỀN vs PHÉP SO ĐỘNG: cổng gác một vòng dọn lịch sử KHÔNG được là một phép so
// con-trỏ-với-MAX(id) khi con trỏ đó có thể đóng băng.
//
// Lỗi đo được trên hệ thật 2026-08-31: cổng của vòng gán nhãn Q51 dùng
// BackfillDone(), hàm so q49_backfill_cursor với MAX(usage_records.id). Chỗ DUY
// NHẤT đẩy con trỏ đó nằm trong khối Q49, mà khối đó tự khoá một lần bằng
// q49_backfill_final_done (đúng thiết kế: hai câu UPDATE toàn bảng không được chạy
// lại trên dữ liệu sống). Nên cờ vừa bật là con trỏ đóng băng, lưu lượng sống đẩy
// MAX(id) lên, và cổng đóng VĨNH VIỄN — q51 chạy lần cuối 07:58:35 rồi im lặng 5
// tiếng, 20.500 hàng không được gán lại và mọi lần tăng RelabelStandardVersion vô
// hiệu lực.
//
// Test này khoá đúng tính chất phân biệt hai loại cổng, trong ĐÚNG hoàn cảnh sinh
// ra lỗi: cờ đã chốt VÀ có lưu lượng mới sau đó.
func TestFinalDoneFlagSurvivesNewTrafficUnlikeCursorCompare(t *testing.T) {
	db := raTestDB(t)

	// Dựng lại đúng hoàn cảnh: lịch sử đã dồn xong, con trỏ bằng MAX(id) lúc đó, và
	// cờ một-lần đã chốt.
	seedLog(t, db, "req-hist", "key-g")
	if _, errUsage := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, request_id, model, input_tokens,
			output_tokens, cost, status, created_at)
		VALUES ('key-g', 'user-g', 'req-hist', 'claude-opus-5', 100, 10, 500, 'ok', ?)`,
		Now()); errUsage != nil {
		t.Fatalf("seed usage: %v", errUsage)
	}
	var maxID int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(MAX(id),0) FROM usage_records`).
		Scan(&maxID); errRow != nil {
		t.Fatalf("max id: %v", errRow)
	}
	if errCursor := db.Settings().SetInt(SettingBackfillCursor, maxID); errCursor != nil {
		t.Fatalf("set cursor: %v", errCursor)
	}
	db.MarkBackfillFinalDone()

	// Ngay lúc này CẢ HAI cổng đều mở — đây là lý do lỗi lọt qua mọi test cũ.
	if !db.BackfillDone() {
		t.Fatal("con trỏ đang bằng MAX(id) mà BackfillDone false")
	}
	if !db.BackfillFinalDone() {
		t.Fatal("cờ vừa chốt mà BackfillFinalDone false")
	}

	// LƯU LƯỢNG MỚI: một usage record nữa về, đúng như hệ thật mỗi phút. Không ai
	// đẩy con trỏ nữa, vì chỗ đẩy nằm trong khối đã bị cờ khoá.
	if _, errNew := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, request_id, model, input_tokens,
			output_tokens, cost, status, created_at)
		VALUES ('key-g', 'user-g', 'req-live', 'claude-opus-5', 200, 20, 900, 'ok', ?)`,
		Now()); errNew != nil {
		t.Fatalf("seed live usage: %v", errNew)
	}

	// Phép so động ĐÓNG LẠI và không bao giờ mở nữa: đây là lỗi, được khoá ở đây để
	// không ai dùng lại hàm này làm cổng cho một vòng dọn lịch sử.
	if db.BackfillDone() {
		t.Error("BackfillDone vẫn true sau khi có usage mới — hàm này không còn mô tả" +
			" đúng lớp lỗi, hãy đọc lại chú thích ở cổng Q51 trong app.go")
	}
	// Cờ bền thì KHÔNG: "lịch sử đã dồn xong" là một sự đã xong.
	if !db.BackfillFinalDone() {
		t.Error("BackfillFinalDone thành false sau khi có usage mới — cổng của vòng gán" +
			" nhãn sẽ đóng vĩnh viễn, đúng lỗi đã đo trên hệ thật")
	}
}
