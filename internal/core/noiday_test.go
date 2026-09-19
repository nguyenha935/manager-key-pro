package core

import (
	"os"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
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
		{"app.go", "keys.KiemKhoa(", "khởi động phải hỏi dữ liệu xem khoá mã hoá có khớp"},
		{"app.go", "a.SecretFault =", "trạng thái khoá phải ghi lại để phơi ra /health"},
		{"management.go", "SecretFault: a.SecretFault", "trạng thái khoá phải đi sang tuyến quản trị"},
		{"../api/system.go", "\"secret_fault\"", "/health phải trả trạng thái khoá"},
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

// TestTenTieuDeTinCayKhaiGiongNhau ghim hai hằng số cùng nội dung ở hai gói.
//
// Gói portal nằm DƯỚI gói core trong thứ tự phụ thuộc nên nó không import được
// core, và khoá cài đặt trusted_ip_header phải khai lại ở đó. Hai chuỗi lệch
// nhau thì cổng người dùng đọc một khoá không ai ghi: nó lặng lẽ không tin tiêu
// đề nào, mọi người chung một xô đếm tần suất, và IP trong sổ thao tác thành
// địa chỉ của cloudflared.
func TestTenTieuDeTinCayKhaiGiongNhau(t *testing.T) {
	if portal.SettingTrustedIPHeader != SettingTrustedIPHeader {
		t.Fatalf("portal khai %q, core khai %q",
			portal.SettingTrustedIPHeader, SettingTrustedIPHeader)
	}
}
