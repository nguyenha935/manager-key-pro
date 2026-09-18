package api

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/config"
)

// resourcePrefix là đường máy chủ mở cho TRÌNH DUYỆT xem thẳng tài nguyên của
// plugin. Khai ở internal/pluginhost/management.go của máy chủ, mốc v7.3.7:
//
//	resourcePluginBasePath = "/v0/resource/plugins"
const resourcePrefix = "/v0/resource/plugins/manager-key-pro"

// TestLogoTroVaoDuongTrinhDuyetXemDuoc canh đúng lỗi đã đo được: logo không
// hiện vì đường dẫn khai trong metadata trỏ vào hư không.
//
// Số đo trên bản đang chạy, cùng một tệp logo dưới ba đường dẫn:
//
//	/plugins/manager-key-pro/brand                404
//	/v0/management/plugins/manager-key-pro/brand  401, đòi khoá quản trị
//	/v0/resource/plugins/manager-key-pro/brand    200 image/svg+xml, 2029 byte
//
// Panel vẽ logo bằng một thẻ ảnh, mà thẻ ảnh không gửi được khoá quản trị, nên
// đường /v0/management cũng vô dụng dù nó tồn tại. Chỉ một đường dùng được.
func TestLogoTroVaoDuongTrinhDuyetXemDuoc(t *testing.T) {
	meta := config.RegistrationMetadata()
	logo, ok := meta["Logo"].(string)
	if !ok || logo == "" {
		t.Fatal("metadata đăng ký không khai Logo: panel sẽ vẽ biểu tượng chung")
	}
	if !strings.HasPrefix(logo, resourcePrefix+"/") {
		t.Fatalf("Logo = %q, phải nằm dưới %q: mọi đường khác hoặc 404 hoặc đòi"+
			" khoá quản trị, mà thẻ ảnh không gửi khoá được", logo, resourcePrefix)
	}

	// Và nó phải trỏ vào một tài nguyên THẬT SỰ ĐƯỢC KHAI. Một đường dẫn đúng
	// tiền tố mà không có trong bản khai thì máy chủ vẫn trả 404, và lỗi ấy
	// trông y hệt lỗi vừa sửa.
	duoi := strings.TrimPrefix(logo, resourcePrefix)
	reg := decodeRegistration(t)
	for _, r := range reg.Resources {
		if strings.TrimPrefix(r.Path, routePrefix) == duoi {
			return
		}
	}
	t.Fatalf("Logo trỏ vào %q nhưng bản khai không có tài nguyên nào ở đó", duoi)
}
