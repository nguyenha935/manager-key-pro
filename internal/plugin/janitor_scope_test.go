package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// JANITOR CHỈ ĐƯỢC DỌN RÁC THEO THỜI GIAN, KHÔNG ĐƯỢC SỬA SỐ LIỆU HAY NHÃN.
//
// Anh Hà: "Đúng duy nhất 1 luồng log phải chuẩn từ đầu đến cuối từng lượt gọi đều
// chuẩn và xong luôn. Tao từng nói rõ đéo có truy thu truy thủng gì cả. Cuối cùng
// vẫn còn để lại janitor làm cái đéo gì vậy?"
//
// Sáu vòng vá ngọn đã bị xoá khỏi nguồn (Q49 kèm 3 bước tổng hợp, Q59, Q61, Q51,
// Q57). Test này là cái chặn để chúng không mọc lại: nó quét CHÍNH thân hàm
// startJanitor và từ chối bất cứ lời gọi nào thuộc lớp "sửa lại số/nhãn của request".
//
// Vì sao là test quét nguồn: không có hành vi runtime nào để kiểm — cái sai là sự
// TỒN TẠI của một vòng chạy mãi, và nó chỉ đọc được ở mã nguồn. Cùng khuôn
// TestConfigBlobIsNeverLogged.
func TestJanitorNeverRewritesRequestData(t *testing.T) {
	body := janitorBody(t)

	// Lớp bị cấm: mọi thứ đọc lại một hàng đã đóng rồi ghi lại số/nhãn của nó.
	forbidden := []struct{ pattern, why string }{
		{`RecoverSweep|RecoverBatch`, "vòng cứu token — token phải chốt ngay khi lượt gọi kết thúc"},
		{`Relabel`, "vòng gán lại nhãn — nhãn phải chốt sau khi đã có token, một lần"},
		{`BackfillUsageAttribution|BackfillHostError|BackfillFinalAttempt`,
			"vòng dọn dữ liệu cũ — anh Hà đã bỏ việc xử lý req đã lỗi"},
		{`Reaggregate|ReconcileAttemptOutcomes|DeriveAttemptTotals|RebuildAttemptTotals`,
			"vòng tổng hợp lại token/nhãn từ bảng khác"},
		{`Calibrate`, "hiệu chuẩn tham số tính tiền — tiền không được phụ thuộc tham số máy tự sửa"},
		{`chargeRecoveredRow|ChargeEstimated`,
			"tính tiền trong janitor — tiền phải thu trong chính lượt gọi, không truy thu"},
	}
	for _, f := range forbidden {
		if regexp.MustCompile(f.pattern).MatchString(body) {
			t.Errorf("startJanitor gọi lại %s: %s", f.pattern, f.why)
		}
	}
}

// Và mặt còn lại: những việc janitor ĐƯỢC phép làm phải còn nguyên. Xoá quá tay
// cũng là một lỗi — tiền giữ bị treo sau một lần crash thì giữ vĩnh viễn.
func TestJanitorStillDoesTimeBasedCleanup(t *testing.T) {
	body := janitorBody(t)
	required := []struct{ pattern, why string }{
		{`ReleaseStale`, "hoàn lại tiền giữ bị treo — không có sự kiện nào khác để móc vào"},
		{`Purge`, "xoá nội dung request/phản hồi hết hạn lưu (TTL)"},
		{`Sessions\(\)\.DeleteExpired`, "xoá phiên đăng nhập hết hạn"},
		{`SyncAll`, "đồng bộ bảng giá 24 giờ, gọi mạng nên không được nằm ở boot"},
		{`RequestAttempts\(\)\.ExpireStaleInFlight`,
			"đóng lượt gọi mà CPA không bao giờ publish usage — chỉ còn hạn giờ"},
	}
	for _, r := range required {
		if !regexp.MustCompile(r.pattern).MatchString(body) {
			t.Errorf("startJanitor thiếu %s: %s", r.pattern, r.why)
		}
	}
}

// janitorBody trả về thân hàm startJanitor, đã bỏ mọi dòng chú thích.
//
// Bỏ chú thích là vế bắt buộc: thân hàm này CỐ Ý kể tên sáu vòng đã xoá để người sau
// đọc được lý do, nên quét cả chú thích thì test tự đỏ trên chính lời giải thích của
// nó.
func janitorBody(t *testing.T) string {
	t.Helper()
	root, errWd := os.Getwd()
	if errWd != nil {
		t.Fatalf("cwd: %v", errWd)
	}
	raw, errRead := os.ReadFile(filepath.Join(root, "app.go"))
	if errRead != nil {
		t.Fatalf("đọc app.go: %v", errRead)
	}
	src := string(raw)
	start := strings.Index(src, "func startJanitor(")
	if start < 0 {
		t.Fatal("không tìm thấy startJanitor")
	}
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		t.Fatal("không tìm thấy cuối startJanitor")
	}
	var code []string
	for _, line := range strings.Split(src[start:start+end], "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "//") {
			continue
		}
		code = append(code, line)
	}
	return strings.Join(code, "\n")
}
