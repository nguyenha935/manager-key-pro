package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// TestBangDichNhungVaoTrang canh việc trang KHÔNG mang bảng dịch viết tay.
//
// Bản trước có hai bảng dịch, một cho trang quản trị và một cho trang người
// dùng, và chúng lệch nhau ba mã, nên trang thứ hai in ra nguyên chuỗi tiếng
// Anh. Giờ chỉ có một bảng, sinh từ gói phân loại kết quả và thay vào lúc phục
// vụ.
func TestBangDichNhungVaoTrang(t *testing.T) {
	page := string(AdminHTML())
	if strings.Contains(page, errCodesPlaceholder) {
		t.Fatal("chỗ dành cho bảng dịch chưa được thay")
	}
	if strings.Contains(page, sharedPlaceholder) {
		t.Fatal("chỗ dành cho lớp hàm dùng chung chưa được thay")
	}
	// Bản đã thay phải là JavaScript hợp lệ. Phép thay hụt một cặp ngoặc rỗng
	// từng làm cả tệp hỏng cú pháp ngay dòng đầu, và mọi màn hình trắng trơn;
	// lỗi đó chỉ lộ khi mở trang bằng trình duyệt thật.
	if !strings.Contains(page, "var CODES = {") {
		t.Fatal("bảng dịch không được gán vào biến CODES đúng cách")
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
// mất khỏi màn hình mà không ai báo.
func TestCotNhatKyDayDu(t *testing.T) {
	page := string(AdminHTML())
	// Tên cột phải nằm trong từ vựng tiêu đề đã chốt ở scripts/webcheck. Đó là
	// danh sách CHO PHÉP: một tên lạ là đỏ, chứ không phải chỉ những tên đã bị
	// cấm mới đỏ. Bản trước dùng danh sách cấm và nó xanh suốt trong khi mười
	// bảy bảng mọc ra năm mươi bảy tên khác nhau.
	for _, col := range []string{
		"Thời điểm", "Key", "Model", "Nhà cung cấp",
		"Token vào", "Token ra", "Chi phí", "Kết quả", "Lượt gọi",
	} {
		if !strings.Contains(page, "title: '"+col+"'") {
			t.Errorf("bảng nhật ký thiếu cột %q", col)
		}
	}
}

// TestTrangCoDuManHinh canh rằng mọi màn hình đã kiểm kê đều có mặt.
func TestTrangCoDuManHinh(t *testing.T) {
	page := string(AdminHTML())
	for _, route := range []string{
		"/tong-quan", "/key", "/key/", "/nguoi-dung", "/nguoi-dung/",
		"/goi", "/bang-gia", "/nhat-ky", "/he-thong",
	} {
		if !strings.Contains(page, "Router.on('"+route+"'") {
			t.Errorf("trang thiếu màn hình %q", route)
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
	for _, must := range []string{"/health", "/logs", "/logs/attempts", "/keys", "/users", "/pricing", "/settings"} {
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
