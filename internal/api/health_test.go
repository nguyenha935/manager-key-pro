package api

import "testing"

// TestHealthNoiTrangThaiKhoaMaHoa canh đường phơi trạng thái khoá.
//
// Trước bản này, khoá mã hoá không dùng được chỉ để lại MỘT dòng log lúc khởi
// động. Ngày 2026-09-19 một khoá sai chạy bảy phút mà không màn hình nào nói
// gì; /health là chỗ ô tình trạng đọc ở mọi trang.
func TestHealthNoiTrangThaiKhoaMaHoa(t *testing.T) {
	for _, ca := range []struct {
		tên  string
		lỗi  string
		muốn string
	}{
		{"khoá hỏng", "khoá mã hoá không giải được key đã lưu", "khoá mã hoá không giải được key đã lưu"},
		{"khoá lành", "", ""},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			a := &App{SecretFault: ca.lỗi, StartedAt: 1, InFlight: func() int { return 0 }}
			out, err := health(a, &Ctx{})
			if err != nil {
				t.Fatalf("health trả lỗi: %v", err)
			}
			m, ok := out.(map[string]any)
			if !ok {
				t.Fatalf("health trả %T, muốn map", out)
			}
			got, có := m["secret_fault"]
			if !có {
				t.Fatal("thân trả về thiếu khoá secret_fault")
			}
			if got != ca.muốn {
				t.Fatalf("secret_fault = %q, muốn %q", got, ca.muốn)
			}
		})
	}
}
