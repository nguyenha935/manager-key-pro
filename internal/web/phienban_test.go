package web

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/config"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

// TestTrangNhanDungPhienBanCuaGoiConfig canh rằng trang KHÔNG còn tự khai
// phiên bản.
//
// Trước bản này có ba nơi khai con số ấy, và hai trong số đó là chuỗi gõ cứng
// trong trang. Đúng cái lệch ấy đã xảy ra: mã nguồn khai 0.5.0 trong khi trang
// vẽ v1, và không phép kiểm nào thấy được vì không có phép kiểm nào cả.
func TestTrangNhanDungPhienBanCuaGoiConfig(t *testing.T) {
	trang := string(AdminHTML(ngonngu.Việt))

	if strings.Contains(trang, verPlaceholder) {
		t.Error("chỗ trống phiên bản chưa được thay: trang sẽ vẽ số dự phòng")
	}
	if strings.Contains(trang, "0.0.0-dev") {
		t.Error("trang đã phục vụ vẫn mang số dự phòng của tệp gốc")
	}
	if !strings.Contains(trang, "const VERSION = '"+config.Version+"'") {
		t.Errorf("trang không mang phiên bản %q của gói config", config.Version)
	}

	// Và không được có nhãn phiên bản nào gõ cứng nữa. Canh đúng hai chuỗi bản
	// trước dùng, vì chính chúng là thứ đã lệch.
	for _, cũ := range []string{`class="ver">v1<`, `opacity:.8">v1 · `} {
		if strings.Contains(trang, cũ) {
			t.Errorf("trang còn gõ cứng nhãn phiên bản %q", cũ)
		}
	}
}

// TestMetadataDangKyDungCungMotPhienBan: panel CPA và trang quản trị phải đọc
// cùng một con số, nếu không thì một trong hai lại nói sai như bản trước.
func TestMetadataDangKyDungCungMotPhienBan(t *testing.T) {
	v, ok := config.RegistrationMetadata()["Version"].(string)
	if !ok {
		t.Fatal("metadata đăng ký không khai Version dạng chuỗi")
	}
	if v != config.Version {
		t.Fatalf("metadata khai %q trong khi hằng là %q", v, config.Version)
	}
}
