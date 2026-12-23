package api

import (
	"bytes"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/ui"
)

// TestDuongResourceChiCoTepTinh: đường /v0/resource của CPA không có khoá quản trị đứng
// trước, nên MKP chỉ được để tệp tĩnh ở đó. Trang quản trị phải ra đúng từng byte như nhau
// dù cài đặt đổi, và ảnh người vận hành tải lên không được khai ở đường ấy.
func TestDuongResourceChiCoTepTinh(t *testing.T) {
	app := newTestApp(t)
	_, trước := call(t, app, "GET", "/index.html", nil)
	for _, câu := range []string{
		`INSERT OR REPLACE INTO settings (key, value) VALUES ('` + ui.SettingBackground + `', 'dots')`,
		`INSERT OR REPLACE INTO settings (key, value) VALUES ('registration_open', 'true')`,
	} {
		if _, err := app.DB.SQL().Exec(câu); err != nil {
			t.Fatal(err)
		}
	}
	if _, sau := call(t, app, "GET", "/index.html", nil); !bytes.Equal(trước, sau) {
		t.Error("trang quản trị đổi theo cài đặt: nó đang mang trạng thái ra một đường không có khoá")
	}
	raw, err := Registration()
	if err != nil {
		t.Fatal(err)
	}
	for _, cấm := range []string{"ui/background/file\"}"} {
		if i := bytes.Index(raw, []byte(`"resources"`)); bytes.Contains(raw[i:], []byte(cấm)) {
			t.Errorf("%s còn khai ở đường không có khoá", cấm)
		}
	}
}
