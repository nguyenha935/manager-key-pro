package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// TestBangDichNhungVaoTrang canh việc trang KHÔNG mang bảng dịch viết tay.
//
// Trang từng khai bảng dịch mã lỗi ngay trong tệp HTML, và nó lệch với bảng của
// tầng Go: mã sinh ở một chỗ, chữ hiển thị viết ở chỗ khác. Lược đồ v1 bỏ hẳn
// tám mã cũ và bảng viết tay không biết điều đó. Giờ chỉ có một bảng, sinh từ
// gói phân loại kết quả và thay vào lúc phục vụ.
func TestBangDichNhungVaoTrang(t *testing.T) {
	page := string(AdminHTML(ngonngu.Việt))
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

// TestCotNhatKyDayDu canh danh sách cột của bảng log dùng chung.
//
// Bản v1 có MỘT bảng log 24 cột cho mọi màn hình, khai ở LOG_COLS; mỗi trang
// chỉ khác bộ cột đang bật. Thiếu một cột thì một phần số liệu biến mất khỏi
// mọi màn hình cùng lúc mà không ai báo.
func TestCotNhatKyDayDu(t *testing.T) {
	page := string(AdminHTML(ngonngu.Việt))
	for _, col := range []string{
		"Thời điểm", "Key", "User", "Model", "Nhà cung cấp", "Credential", "Kết quả",
		"Lượt gọi", "Độ trễ", "TTFT", "Token/s", "Vào", "Ra", "Suy luận", "Đọc cache",
		"Ghi cache", "Tổng token", "Nguồn token", "Lệch host", "Chi phí", "Đã thu",
		"Stream", "IP", "Request ID",
	} {
		if !strings.Contains(page, "title:'"+col+"'") {
			t.Errorf("bảng log thiếu cột %q", col)
		}
	}
	// Bộ cột mặc định của ba trang phải tồn tại và trỏ vào cột có thật.
	for _, preset := range []string{"log:", "dashboard:", "keypage:"} {
		if !strings.Contains(page, preset) {
			t.Errorf("thiếu bộ cột mặc định %q", preset)
		}
	}
}

// TestTrangCoDuManHinh canh rằng mọi màn hình đã kiểm kê đều có mặt.
func TestTrangCoDuManHinh(t *testing.T) {
	page := string(AdminHTML(ngonngu.Việt))
	for _, screen := range []string{
		"dashboard", "keys", "key", "users", "packages", "pricing", "logs", "system",
	} {
		if !strings.Contains(page, "page==='"+screen+"'") {
			t.Errorf("trang thiếu màn hình %q", screen)
		}
	}
}

// TestTrangCoKhoiCSSDungChung canh phép thay khối CSS.
//
// Thay hụt KHÔNG làm trang lỗi cú pháp và không làm trang trắng: bản đã thay
// vẫn là HTML hợp lệ, chỉ mất sạch giao diện. Không phép kiểm nào khác thấy
// được điều đó, nên nó cần phép kiểm riêng.
func TestTrangCoKhoiCSSDungChung(t *testing.T) {
	page := string(AdminHTML(ngonngu.Việt))
	if strings.Contains(page, sharedCSSPlaceholder) {
		t.Error("trang còn nguyên chỗ dành sẵn cho khối CSS")
	}
	for _, luat := range []string{"--bg-primary:", ".masthead h1{", ".pill{"} {
		if !strings.Contains(page, luat) {
			t.Errorf("trang thiếu luật CSS dùng chung %q", luat)
		}
	}
	// Luật riêng của trang phải đứng SAU khối chung để đè được luật cùng bậc.
	if chung, rieng := strings.Index(page, ".masthead h1{"), strings.LastIndex(page, ".tok-head{"); rieng < chung {
		t.Errorf("luật riêng của trang đứng TRƯỚC khối chung (%d < %d)", rieng, chung)
	}
}

// TestTrangKhongTaiGiTuMang canh một ràng buộc của môi trường.
//
// Trang được phục vụ từ chính tiến trình plugin, và máy chủ đó không ra được
// internet trong nhiều lần cài. Một thẻ trỏ ra ngoài sẽ chỉ là một ô trống trên
// màn hình của người vận hành.
func TestTrangKhongTaiGiTuMang(t *testing.T) {
	// NGOẠI LỆ DUY NHẤT, đúng ngoại lệ đã khai ở scripts/webcheck/run.sh: thẻ <a>
	// mở t.me là liên kết người dùng BẤM (danh tính Telegram), không phải tài
	// nguyên trang tự tải. Hai bản của cùng một luật phải cùng một ngoại lệ.
	page := strings.ReplaceAll(string(AdminHTML(ngonngu.Việt)), `<a href="https://t.me/`, "")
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
	for _, must := range []string{"/stats", "/logs", "/logs/attempts", "/keys", "/users", "/pricing", "/settings",
		"/combos", "/combos/enabled", "/combos/usage", "/combos/delete", "/combos/import"} {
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
