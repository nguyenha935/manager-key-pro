package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// TestBangDichNhungVaoTrang canh việc trang KHÔNG mang bảng dịch viết tay.
//
// Trang từng khai bảng dịch mã lỗi ngay trong tệp HTML, và nó lệch với bảng của
// tầng Go: mã sinh ở một chỗ, chữ hiển thị viết ở chỗ khác. Lược đồ v1 bỏ hẳn
// tám mã cũ và bảng viết tay không biết điều đó. Giờ chỉ có một bảng, sinh từ
// gói phân loại kết quả và thay vào lúc phục vụ.
func TestBangDichNhungVaoTrang(t *testing.T) {
	page := string(AdminHTML())
	if strings.Contains(page, errCodesPlaceholder) {
		t.Fatal("chỗ dành cho bảng dịch chưa được thay")
	}
	// Bản đã thay phải là JavaScript hợp lệ. Phép thay hụt một cặp ngoặc rỗng
	// từng làm cả tệp hỏng cú pháp ngay dòng đầu, và mọi màn hình trắng trơn;
	// lỗi đó chỉ lộ khi mở trang bằng trình duyệt thật.
	if !strings.Contains(page, "const ERROR_CODES = {") {
		t.Fatal("bảng dịch không được gán vào ERROR_CODES đúng cách")
	}
	if strings.Contains(page, "} {};") || strings.Contains(page, "}{};") {
		t.Fatal("phép thay để lại một cặp ngoặc thừa, tệp hỏng cú pháp")
	}

	var labels map[string]outcome.Label
	if err := json.Unmarshal(outcome.LabelsJSON(), &labels); err != nil {
		t.Fatalf("đọc bảng dịch: %v", err)
	}
	for code, label := range labels {
		if !strings.Contains(page, `"`+code+`"`) {
			t.Errorf("mã %q không có trong trang", code)
		}
		if !strings.Contains(page, label.Short) {
			t.Errorf("chữ hiển thị của %q không có trong trang", code)
		}
	}
}

// TestCotNhatKyDayDu canh danh sách cột của bảng nhật ký.
//
// Cột là hợp đồng với người vận hành: thiếu một cột thì một phần số liệu biến
// mất khỏi màn hình mà không ai báo. Tiêu đề sinh ở logTableHead, cùng nguồn
// với logRow, nên số cột không lệch được.
func TestCotNhatKyDayDu(t *testing.T) {
	page := string(AdminHTML())
	for _, col := range []string{
		"Thời điểm", "Key", "Model", "Token vào / ra", "Chi phí", "Credential", "Kết quả",
	} {
		if !strings.Contains(page, "<th>"+col+"</th>") &&
			!strings.Contains(page, `<th class="num">`+col+"</th>") {
			t.Errorf("bảng nhật ký thiếu cột %q", col)
		}
	}
}

// TestTrangCoDuManHinh canh rằng mọi màn hình đã kiểm kê đều có mặt.
func TestTrangCoDuManHinh(t *testing.T) {
	page := string(AdminHTML())
	for _, screen := range []string{
		"dashboard", "keys", "key", "users", "packages", "pricing", "logs", "system",
	} {
		if !strings.Contains(page, "page==='"+screen+"'") {
			t.Errorf("trang thiếu màn hình %q", screen)
		}
	}
}

// TestTrangKhongTaiGiTuMang canh một ràng buộc của môi trường.
//
// Trang được phục vụ từ chính tiến trình plugin, và máy chủ đó không ra được
// internet trong nhiều lần cài. Một thẻ trỏ ra ngoài sẽ chỉ là một ô trống trên
// màn hình của người vận hành.
func TestTrangKhongTaiGiTuMang(t *testing.T) {
	page := string(AdminHTML())
	for _, pattern := range []string{`src="http`, `href="http`, `@import`, `//cdn.`} {
		if strings.Contains(page, pattern) {
			t.Errorf("trang tham chiếu tài nguyên ngoài: %q", pattern)
		}
	}
}

func TestTrangCoGoiApi(t *testing.T) {
	paths := APIPaths()
	if len(paths) < 20 {
		t.Fatalf("chỉ tìm thấy %d đường dẫn API trong trang, quá ít: %v", len(paths), paths)
	}
	for _, must := range []string{"/stats", "/logs", "/logs/attempts", "/keys", "/users", "/pricing", "/settings"} {
		found := false
		for _, p := range paths {
			if p == must {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("trang không gọi %q", must)
		}
	}
}
