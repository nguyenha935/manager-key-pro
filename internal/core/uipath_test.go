package core

import (
	"sort"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/web"
)

// TestMoiDuongDanGiaoDienDeuCoTuyen canh đúng lỗi đã sống nhiều tháng trên máy
// thật: giao diện gọi một đường dẫn mà máy chủ không đăng ký.
//
// Bản trước có hai danh sách tuyến viết tay, một để đăng ký với máy chủ và một
// để điều phối, cộng thêm một danh sách thứ ba nằm rải trong tệp HTML. Bốn
// thao tác trên màn hình quản trị vì thế lặng lẽ trả về không tìm thấy: xoá
// người dùng, mở khoá, xem key của một người, và phép đếm trước khi xoá.
//
// Phép kiểm này đọc đường dẫn THẲNG TỪ tệp giao diện, nên nó không thể lệch với
// thứ giao diện thật sự gọi.
func TestMoiDuongDanGiaoDienDeuCoTuyen(t *testing.T) {
	known := map[string]bool{}
	for _, r := range api.Routes(&api.App{}) {
		known[r.Path] = true
	}

	var missing []string
	for _, path := range web.APIPaths() {
		if !known[path] {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("giao diện gọi %d đường dẫn không có trong bảng tuyến: %v", len(missing), missing)
	}
}
