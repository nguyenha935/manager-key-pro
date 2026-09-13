package plugin

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// BA CA CANH CÒN THIẾU CỦA CỬA KẾT TOÁN DUY NHẤT.
//
// Ba test dưới đây canh ba vế mà bản trước để trống, và cả ba đều là vế TIỀN chứ
// không phải vế hình thức:
//
//	retry nhiều lượt   -> SUM(usage_records.cost) phải HỘI TỤ về cost_micro, không
//	                      nhân theo số lượt (1.073 request mang hai hàng usage trên
//	                      hệ thật, tổng 835.998.984 micro thu trùng)
//	host im lặng       -> ~5% request kết thúc mà usage.handle không hề về; không
//	                      sinh hàng bằng chứng thì SUM = 0 trong khi tiền đã trừ
//	divergence         -> số host lệch số đã chốt phải để lại DẤU VẾT đọc được, nếu
//	                      không thì quy ước cache lệch âm thầm không ai biết
//
// Ba vế này thuộc CÙNG một luật: request_settlements là nguồn chuẩn, mọi bảng khác
// chỉ chép lại từ nó. Test đo đúng chỗ chép.

// usageRowCount đếm số hàng bằng chứng của một request. Tách khỏi usageCostSum vì
// hai câu hỏi khác nhau: "có hàng không" và "cộng tiền ra bao nhiêu".
func usageRowCount(t *testing.T, db *store.DB, reqID string) int64 {
	t.Helper()
	var n int64
	if errScan := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM usage_records WHERE request_id = ?`, reqID).
		Scan(&n); errScan != nil {
		t.Fatalf("đếm hàng usage_records %s: %v", reqID, errScan)
	}
	return n
}

// RETRY NHIỀU LƯỢT: TIỀN HỘI TỤ, KHÔNG NHÂN THEO SỐ LƯỢT.
//
// usage_records là bảng PER-ATTEMPT: host gửi một hàng cho mỗi lượt gọi upstream, và
// ~26% request finalized trên hệ thật có nhiều hơn một hàng. request_settlements thì
// PER-REQUEST — một tổng duy nhất. Nên phép cộng mà các trang thống kê dùng
// (SUM(usage_records.cost), xem mgmt_analytics.go:238 và portal/stats.go:49) chỉ đúng
// khi PasteUsageSettlement dồn trọn tổng lên ĐÚNG MỘT lượt và zero-hoá các lượt còn
// lại. Dán tổng lên mọi hàng là nhân đôi đúng con số người dùng nhìn thấy.
//
// Test dựng hai lượt usage cho cùng một request rồi đòi SUM == cost_micro.
func TestRetryAttemptsKeepUsageCostConverged(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_retry", "u_retry")
	seedPackageForKey(t, db, "k_retry", "u_retry", 500_000_000)

	const reqID = "req-retry-converge"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"type":"message","usage":{"input_tokens":4000,"output_tokens":100}}`)

	_, costMicro, found := settlementOf(t, db, reqID)
	if !found || costMicro <= 0 {
		t.Fatalf("chuẩn bị sai: chưa chốt tiền (found=%v cost=%d)", found, costMicro)
	}

	// HAI lượt usage của host về sau, đúng hình dạng retry trên hệ thật.
	for i := 0; i < 2; i++ {
		if _, errUsage := handleUsage(hostUsagePayload(t, "k_retry", 4000, 100, 4100)); errUsage != nil {
			t.Fatalf("usage.handle lượt %d: %v", i+1, errUsage)
		}
	}

	// VẾ CHÍNH: cộng cả chuỗi vẫn ra đúng tổng đã chốt, dù chuỗi dài bao nhiêu.
	if sum := usageCostSum(t, db, reqID); sum != costMicro {
		t.Errorf("SUM(usage_records.cost) = %d, muốn %d (= cost_micro) — tiền nhân"+
			" theo số lượt retry, đúng lỗi 1.073 request thu trùng trên hệ thật",
			sum, costMicro)
	}
	// Và hàng log — cột mọi trang hiển thị đọc — cũng bám sổ cái.
	var logCost int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(cost,0) FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&logCost); errRow != nil {
		t.Fatalf("đọc request_logs.cost: %v", errRow)
	}
	if logCost != costMicro {
		t.Errorf("request_logs.cost = %d, muốn %d (= cost_micro)", logCost, costMicro)
	}
}

// HOST IM LẶNG: VẪN PHẢI CÓ HÀNG BẰNG CHỨNG.
//
// Đo trên hệ thật: 2.540 request trong một ngày kết thúc mà usage.handle không hề
// về. Với những request đó, tiền ĐÃ trừ ở cửa complete nhưng không có hàng
// usage_records nào để các trang thống kê cộng — SUM = 0 trong khi ví đã hụt. Người
// dùng đọc thành "bị trừ tiền mà không có lượt gọi nào".
//
// settleRecoveredRow sinh MỘT hàng attempt_no=0 từ hàng log để bịt khoảng đó. Test
// chạy TRỌN đường complete mà KHÔNG gọi handleUsage — đúng cảnh host im lặng.
func TestSilentHostStillLeavesUsageEvidence(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_silent", "u_silent")
	seedPackageForKey(t, db, "k_silent", "u_silent", 500_000_000)

	const reqID = "req-host-silent"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"type":"message","usage":{"input_tokens":4000,"output_tokens":100}}`)

	_, costMicro, found := settlementOf(t, db, reqID)
	if !found || costMicro <= 0 {
		t.Fatalf("chuẩn bị sai: chưa chốt tiền (found=%v cost=%d)", found, costMicro)
	}
	// KHÔNG gọi handleUsage — host im lặng.
	if n := usageRowCount(t, db, reqID); n == 0 {
		t.Fatalf("không có hàng usage_records nào — request đã trừ %d micro mà các"+
			" trang thống kê cộng ra 0 (2.540 request/ngày rơi vào cảnh này)", costMicro)
	}
	if sum := usageCostSum(t, db, reqID); sum != costMicro {
		t.Errorf("SUM(usage_records.cost) = %d, muốn %d (= cost_micro)", sum, costMicro)
	}
}

// NHÃN 'ĐÃ THU' PHẢI BÁM SỔ CÁI, KHÔNG BÁM CỜ billed CỦA HÀNG USAGE.
//
// Sau khi hạ usage.handle xuống vai bằng chứng, RecordUsageOnly ghi billed = 0 cho
// mọi hàng — đúng chủ đích. Nhưng nhãn billing_status vẫn đọc cờ đó, nên nó nói
// "chưa thu" về đúng những request đã thu đủ. Đo trên hệ thật 2026-09-12:
// 7.180/7.184 hàng 'unverified' CÓ request_settlements.cost_micro > 0, và nhãn
// 'charged' chết hẳn từ 2026-09-10 09:58 — đúng lúc refactor gỡ billing.Charge.
//
// Đây là badge "chưa thu được" hiện trên hàng đã thu đủ, đúng ca plan gọi tên.
func TestBillingLabelFollowsSettlementNotUsageFlag(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_label", "u_label")
	seedPackageForKey(t, db, "k_label", "u_label", 500_000_000)

	const reqID = "req-label-settled"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"type":"message","usage":{"input_tokens":4000,"output_tokens":100}}`)

	_, costMicro, found := settlementOf(t, db, reqID)
	if !found || costMicro <= 0 {
		t.Fatalf("chuẩn bị sai: chưa chốt tiền (found=%v cost=%d)", found, costMicro)
	}

	var status string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(billing_status,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&status); errRow != nil {
		t.Fatalf("đọc billing_status: %v", errRow)
	}
	if status != "charged" {
		t.Errorf("billing_status = %q sau khi đã chốt %d micro, muốn \"charged\" —"+
			" badge \"chưa thu được\" hiện trên hàng đã thu đủ", status, costMicro)
	}

	// Host về SAU cũng không được hạ nhãn xuống lại: sổ cái vẫn là nguồn chuẩn.
	if _, errUsage := handleUsage(hostUsagePayload(t, "k_label", 4000, 100, 4100)); errUsage != nil {
		t.Fatalf("usage.handle: %v", errUsage)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(billing_status,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&status); errRow != nil {
		t.Fatalf("đọc lại billing_status: %v", errRow)
	}
	if status != "charged" {
		t.Errorf("billing_status = %q sau khi host về, muốn \"charged\" — đường bằng"+
			" chứng (billed=0) kéo tụt nhãn của hàng đã thu", status)
	}

	// VẾ ĐUA: AttachUsage đáp SAU khi cửa đã chốt.
	//
	// Hai hook đi trên hai hàng đợi không ràng buộc thứ tự, nên gọi handleUsage trọn
	// vẹn như trên chưa đo được ca xấu — trong hook đó recomputeRequestState chạy
	// ngay sau AttachUsage và sửa lại nhãn. Ca xấu là AttachUsage của goroutine usage
	// đáp sau lần recompute cuối của complete. Đo trên hệ thật 2026-09-12 sau deploy:
	// 3/4 hàng non-stream ra 'charged', hàng cd3e1de5 (cost_micro=319.750, usage
	// ...713 / Finalize ...760 / settle ...813) ra 'unverified'.
	//
	// Gọi thẳng AttachUsage là cách duy nhất đặt được thứ tự đó một cách xác định.
	if errAttach := booted.db.RequestLogs().AttachUsage(store.UsageUpdate{
		RequestID: reqID, Provider: "claude", ModelServed: "claude-opus-5",
		InputTokens: 4000, OutputTokens: 100, TotalTokens: 4100,
		Status: "ok", UpstreamServed: true,
		TokenSource: "host", TokenQuality: "verified",
	}); errAttach != nil {
		t.Fatalf("AttachUsage muộn: %v", errAttach)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(billing_status,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&status); errRow != nil {
		t.Fatalf("đọc billing_status sau AttachUsage muộn: %v", errRow)
	}
	if status != "charged" {
		t.Errorf("billing_status = %q sau AttachUsage muộn, muốn \"charged\" — đường"+
			" bằng chứng ghi đè KẾT LUẬN của cửa kết toán", status)
	}

	// VẾ ĐUA THỨ HAI: Finalize mang nhãn ĐỌC TỪ TRƯỚC khi cửa chốt.
	//
	// recomputeRequestState đọc sổ cái rồi vài dòng sau mới ghi. Giữa hai bước đó
	// goroutine kia kịp settle, nên lời ghi mang kết luận của một thời điểm đã cũ và
	// đè lên nhãn đúng. Đo trên hệ thật 2026-09-12 sau deploy 11:12: hàng 6b0d9ed5
	// (cost_micro=269.245) có usage ...607 / Finalize ...680 / settle ...743 và đọng
	// 'unverified'. Không thứ tự nào của hai hook chữa được — cửa sổ nằm GIỮA lần đọc
	// và lần ghi của cùng một lời gọi, nên câu UPDATE phải tự hỏi sổ cái.
	if errFinal := booted.db.RequestLogs().Finalize(store.FinalizeInput{
		RequestID: reqID, Outcome: "succeeded", HTTPStatus: 200,
		UpstreamAttempted: true, UpstreamServed: true,
		TokenSource: "provider", TokenQuality: "verified",
		BillingStatus: "unverified",
	}); errFinal != nil {
		t.Fatalf("Finalize với nhãn cũ: %v", errFinal)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(billing_status,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&status); errRow != nil {
		t.Fatalf("đọc billing_status sau Finalize nhãn cũ: %v", errRow)
	}
	if status != "charged" {
		t.Errorf("billing_status = %q sau Finalize mang nhãn đọc-trước-khi-chốt, muốn"+
			" \"charged\" — cửa sổ đua giữa lần đọc và lần ghi", status)
	}
}

// DIVERGENCE: SỐ HOST LỆCH SỐ ĐÃ CHỐT PHẢI ĐỂ LẠI DẤU VẾT.
//
// Sau khi hạ usage.handle xuống vai bằng chứng, số host KHÔNG còn đổi được tiền —
// đó là chủ đích. Nhưng "không đổi được" mà cũng "không ai biết" thì một quy ước
// cache lệch, hay một upstream khai sai, sẽ trôi qua âm thầm. Vế đối chiếu ở
// hooks.go ghi log DIVERGENCE đúng để chặn chuyện đó.
//
// Test cho host khai số LỚN HƠN hẳn số cửa đã chốt rồi đòi đúng dòng log đó. Bắt log
// bằng log.SetOutput — API chuẩn của thư viện, khôi phục lại ở cuối test.
func TestHostNumberDivergingFromSettlementIsLogged(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_div", "u_div")
	seedPackageForKey(t, db, "k_div", "u_div", 500_000_000)

	const reqID = "req-divergence"
	runEstimatedThenComplete(t, db, reqID, plaintext,
		`{"type":"message","usage":{"input_tokens":4000,"output_tokens":100}}`)

	_, costMicro, found := settlementOf(t, db, reqID)
	if !found || costMicro <= 0 {
		t.Fatalf("chuẩn bị sai: chưa chốt tiền (found=%v cost=%d)", found, costMicro)
	}

	var captured bytes.Buffer
	previousFlags := log.Flags()
	log.SetOutput(&captured)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(previousFlags)
	}()

	// Host khai gấp nhiều lần số cửa đã chốt.
	if _, errUsage := handleUsage(
		hostUsagePayload(t, "k_div", 400_000, 10_000, 410_000)); errUsage != nil {
		t.Fatalf("usage.handle: %v", errUsage)
	}

	if !strings.Contains(captured.String(), "DIVERGENCE req="+reqID) {
		t.Errorf("không thấy log DIVERGENCE cho %s — số host lệch sổ cái mà không để"+
			" lại dấu vết nào để soi. Log bắt được:\n%s", reqID, captured.String())
	}
	// VẾ THỨ HAI, quan trọng ngang: đối chiếu chỉ GHI LẠI, KHÔNG sửa số. Tiền đã chốt
	// phải y nguyên sau khi host khai một con số lớn hơn hẳn.
	if _, after, ok := settlementOf(t, db, reqID); !ok || after != costMicro {
		t.Errorf("cost_micro = %d sau khi host khai số lớn, muốn %d — host vẫn đổi"+
			" được tiền, tức chưa thật sự hạ xuống vai bằng chứng", after, costMicro)
	}
}
