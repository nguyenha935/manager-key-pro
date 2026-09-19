package core

import (
	"os"
	"strings"
	"testing"
)

// TestHaiHamCoNguoiGoi canh đúng lớp lỗi "tài liệu nói một đằng, mã làm một
// nẻo": một hàm có comment dặn gọi ở đâu, mà không ai gọi.
//
// Quét mã nguồn là cách duy nhất hỏi được câu ấy: một phép kiểm hành vi thấy
// hàm chạy đúng, nhưng không thấy việc chẳng ai gọi nó.
func TestHaiHamCoNguoiGoi(t *testing.T) {
	for _, ca := range []struct {
		tệp   string
		gọi   string
		vìSao string
	}{
		{"app.go", "account.DeleteExpiredSessions(", "vòng sáu giờ phải dọn phiên hết hạn"},
	} {
		raw, err := os.ReadFile(ca.tệp)
		if err != nil {
			t.Fatalf("đọc %s: %v", ca.tệp, err)
		}
		if !strings.Contains(string(raw), ca.gọi) {
			t.Errorf("%s không gọi %s: %s", ca.tệp, ca.gọi, ca.vìSao)
		}
	}
	raw, err := os.ReadFile("../api/keys.go")
	if err != nil {
		t.Fatalf("đọc api/keys.go: %v", err)
	}
	if n := strings.Count(string(raw), "policy.Forget("); n < 2 {
		t.Errorf("api/keys.go gọi policy.Forget %d lần, muốn ít nhất 2"+
			" (xoá key và đổi trạng thái sang không hoạt động)", n)
	}
}
