package store

import "testing"

// SỐ ĐÁNG TIN HƠN THẮNG SỐ ÍT ĐÁNG TIN, và phép thay phải TRỪ phần cũ.
//
// Thứ tự tin cậy là MỘT CHIỀU: host > body > estimated. Bốn test dưới đây khoá đúng
// thứ tự đó ở cả hai chiều token và ở cột total_tokens.
//
// Toàn bộ nhóm test epoch/con trỏ trước đây đã BỎ cùng bộ máy chúng khoá
// (SettingRecoveryCursor, SettingRecoveryStandard, EnsureRecoveryStandard,
// RecoveryStandardStale). Chúng tồn tại để chữa một vòng tròn do chính con trỏ sinh
// ra: cổng !RecoveryDone() chỉ đếm ứng viên PHÍA SAU con trỏ, nên nó khoá luôn việc
// đặt lại con trỏ. Không còn con trỏ thì không còn vòng tròn, và tính chất "hàng bị
// bỏ qua một vòng vẫn được xét lại" nay nằm ở logging.TestRowSkippedOnceIsStillReconsidered.

// TỰ ĐẾM chỉ được ghi khi KHÔNG nguồn nào có số, và nó phải nói rõ đó là ước lượng.
func TestEstimatedUsageOnlyWhenNoSourceKnowsAndIsLabelled(t *testing.T) {
	db := raTestDB(t)

	seedLog(t, db, "req-est", "key-t")
	saved, errSave := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-est", InputTokens: 1200, OutputTokens: 80,
	})
	if errSave != nil {
		t.Fatalf("save: %v", errSave)
	}
	if !saved {
		t.Fatal("hàng không nguồn nào có số mà không ghi được ước lượng")
	}
	var src string
	var recIn, recOut, out, total int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(usage_source,''),
		       COALESCE(recovered_input_tokens,0), COALESCE(recovered_output_tokens,0),
		       COALESCE(output_tokens,0), COALESCE(total_tokens,0)
		  FROM request_logs WHERE request_id = 'req-est'`).
		Scan(&src, &recIn, &recOut, &out, &total); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if src != "estimated" {
		t.Errorf("usage_source = %q — con số suy ra mà KHÔNG có nhãn là một lời nói"+
			" dối im lặng: admin không phân biệt được nó với số upstream đo", src)
	}
	if recIn != 1200 || recOut != 80 {
		t.Errorf("cột cứu = %d/%d, muốn 1200/80 — phải ghi vào cột RIÊNG để"+
			" AttachUsage xoá được khi số của host về muộn", recIn, recOut)
	}
	if total != 1280 {
		t.Errorf("total = %d, muốn 1280", total)
	}

	// Hàng ĐÃ CÓ số của host: không được ghi đè. Số chia-4 không thắng số upstream đo.
	seedLog(t, db, "req-host", "key-t")
	if _, errHost := db.SQL().Exec(`
		UPDATE request_logs SET input_tokens = 5000, output_tokens = 20
		 WHERE request_id = 'req-host'`); errHost != nil {
		t.Fatalf("seed host: %v", errHost)
	}
	if savedHost, _ := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-host", InputTokens: 999, OutputTokens: 9,
	}); savedHost {
		t.Error("ghi ước lượng lên hàng ĐÃ CÓ số của host")
	}

	// Hàng đã ĐỌC ĐƯỢC từ thân: cũng không ghi đè.
	seedLog(t, db, "req-body", "key-t")
	if _, errBody := db.SQL().Exec(`
		UPDATE request_logs SET recovered_input_tokens = 7000, usage_source = 'body'
		 WHERE request_id = 'req-body'`); errBody != nil {
		t.Fatalf("seed body: %v", errBody)
	}
	if savedBody, _ := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-body", InputTokens: 111, OutputTokens: 1,
	}); savedBody {
		t.Error("ghi ước lượng lên hàng đã đọc được số từ thân")
	}
}

// SỐ ĐỌC ĐƯỢC TỪ THÂN THAY ĐƯỢC SỐ ƯỚC LƯỢNG — cả hai chiều, và phải TRỪ phần cũ.
//
// Đo trên hệ thật 2026-09-01, hàng 77538: mang usage_source='estimated' với 8.195
// token vào (= 32.782/4, đúng độ dài CÁI TRẦN 32KB chứ không của prompt) trong khi
// chính thân nó khai "prompt_tokens":104324. Guard cũ là recovered_input_tokens = 0,
// mà bậc tự đếm đã ghi số vào đúng cột đó — nên hàng nào đã ước lượng thì cửa đóng
// vĩnh viễn và con số sai 12,7 lần đứng lại mãi.
func TestBodyNumberReplacesEstimateAndSubtractsIt(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-est-then-body", "key-t")

	if _, errEst := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-est-then-body", InputTokens: 8195, OutputTokens: 36,
	}); errEst != nil {
		t.Fatalf("estimate: %v", errEst)
	}

	savedIn, errIn := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: "req-est-then-body", InputTokens: 104324,
	})
	if errIn != nil {
		t.Fatalf("recover input: %v", errIn)
	}
	if !savedIn {
		t.Fatal("số ĐỌC ĐƯỢC từ thân không ghi được lên hàng đã ước lượng — đúng" +
			" hàng 77538: giữ 8.195 trong khi thân khai 104.324")
	}
	savedOut, errOut := db.RequestLogs().SaveRecoveredOutput("req-est-then-body", 1416)
	if errOut != nil {
		t.Fatalf("recover output: %v", errOut)
	}
	if !savedOut {
		t.Fatal("token RA đọc được không ghi được lên phần ước lượng")
	}

	var src string
	var recIn, recOut, out, total int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(usage_source,''),
		       COALESCE(recovered_input_tokens,0), COALESCE(recovered_output_tokens,0),
		       COALESCE(output_tokens,0), COALESCE(total_tokens,0)
		  FROM request_logs WHERE request_id = 'req-est-then-body'`).
		Scan(&src, &recIn, &recOut, &out, &total); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if recIn != 104324 || recOut != 1416 || out != 1416 {
		t.Errorf("cột cứu = %d vào / %d ra (output_tokens %d), muốn 104324/1416/1416",
			recIn, recOut, out)
	}
	if src != "body" {
		t.Errorf("usage_source = %q, muốn 'body' — thứ tự tin cậy là một chiều"+
			" host > body > estimated", src)
	}
	if want := int64(104324 + 1416); total != want {
		t.Errorf("total = %d, muốn %d — không trừ phần ước lượng ra là đếm hai lần",
			total, want)
	}
}

// Số của host về SAU khi đã ước lượng: host thắng, và nhãn nguồn đi theo con số.
func TestHostNumberSupersedesEstimateAndRelabelsSource(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-late", "key-t")
	if _, errEst := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-late", InputTokens: 1000, OutputTokens: 40,
	}); errEst != nil {
		t.Fatalf("estimate: %v", errEst)
	}
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-late", InputTokens: 5000, OutputTokens: 60,
		TotalTokens: 5060, Status: "ok",
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	var src string
	var recIn, recOut, in, out int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(usage_source,''), COALESCE(recovered_input_tokens,0),
		       COALESCE(recovered_output_tokens,0), COALESCE(input_tokens,0),
		       COALESCE(output_tokens,0)
		  FROM request_logs WHERE request_id = 'req-late'`).
		Scan(&src, &recIn, &recOut, &in, &out); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if src != "host" {
		t.Errorf("usage_source = %q, muốn 'host' — đường của host là nguồn tin cậy"+
			" nhất và nó ghi đè mọi nhãn thấp hơn", src)
	}
	if recIn != 0 || recOut != 0 {
		t.Errorf("cột ước lượng chưa được xoá (%d/%d) — hàng mang cả hai là đếm hai"+
			" lần cùng một lượng token", recIn, recOut)
	}
	if in != 5000 || out != 60 {
		t.Errorf("số của host = %d/%d, muốn 5000/60", in, out)
	}
}

// KHÔNG hạ nhãn 'host' xuống 'body'.
//
// Host có thể khai token RA mà không khai token VÀO. Đo trên hệ thật 2026-09-01:
// hàng 68528 — usage_source 'host', input/cache đều 0, output_tokens 411 của host —
// và nó là ứng viên của vòng cứu. Hạ nhãn ở đó là nói rằng 411 đọc từ thân, trong
// khi chính host đo nó.
func TestRecoveryNeverDowngradesHostLabel(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-host-out", "key-t")
	if _, errSeed := db.SQL().Exec(`
		UPDATE request_logs SET usage_source = 'host', output_tokens = 411,
			total_tokens = 411 WHERE request_id = 'req-host-out'`); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}
	if _, errIn := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: "req-host-out", InputTokens: 22902,
	}); errIn != nil {
		t.Fatalf("recover input: %v", errIn)
	}
	var src string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(usage_source,'') FROM request_logs
		 WHERE request_id = 'req-host-out'`).Scan(&src); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if src != "host" {
		t.Errorf("usage_source = %q sau khi cứu token vào, muốn giữ 'host' — host đã"+
			" đo 411 token ra, nói nó đọc từ thân là sai", src)
	}
}

// SỐ TỰ ĐẾM PHẢI ĐI VÀO TIỀN, và không được ghi đè tiền THẬT của host.
//
// Bản trước ghi số tự đếm rồi dừng, nên nhà cung cấp không gửi token thì mọi request
// qua nó miễn phí — đo trên hệ thật 2026-09-01: 405 hàng estimated, cost = 0 và
// quota_charged = 0 toàn bộ. Đó là thất thu, không phải "chưa hỗ trợ".
func TestEstimatedCostIsWrittenButNeverOverridesHost(t *testing.T) {
	db := raTestDB(t)

	// A: hàng tự đếm → nhận được tiền.
	seedLog(t, db, "req-est-cost", "key-c")
	if _, errEst := db.RequestLogs().SaveEstimatedUsage(EstimatedUsageInput{
		RequestID: "req-est-cost", InputTokens: 250000, OutputTokens: 100,
	}); errEst != nil {
		t.Fatalf("estimate: %v", errEst)
	}
	if errCost := db.RequestLogs().SetEstimatedCost("req-est-cost", 43843, 500); errCost != nil {
		t.Fatalf("set cost: %v", errCost)
	}
	var cost, charged int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(cost,0), COALESCE(quota_charged,0) FROM request_logs
		 WHERE request_id = 'req-est-cost'`).Scan(&cost, &charged); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if cost != 43843 || charged != 500 {
		t.Errorf("tiền = %d / hạn mức = %d, muốn 43843/500 — đếm được mà không thu"+
			" được thì mọi request của nhà cung cấp im lặng đều miễn phí", cost, charged)
	}

	// B: hàng host đã khai → tiền của host, không được ghi đè bằng số suy ra.
	seedLog(t, db, "req-host-cost", "key-c")
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-host-cost", InputTokens: 5000, OutputTokens: 20,
		TotalTokens: 5020, Cost: 99999, Status: "ok",
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	if errCost := db.RequestLogs().SetEstimatedCost("req-host-cost", 111, 1); errCost != nil {
		t.Fatalf("set cost host row: %v", errCost)
	}
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(cost,0) FROM request_logs
		 WHERE request_id = 'req-host-cost'`).Scan(&cost); errRow != nil {
		t.Fatalf("read host row: %v", errRow)
	}
	if cost != 99999 {
		t.Errorf("tiền = %d, muốn giữ 99999 của host — một con số suy ra không được"+
			" thay con số đo được", cost)
	}
}
