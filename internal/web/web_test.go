package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// TestAdminHTMLEmbedsLabels canh điều đã sai ở bản trước: trang tự giữ một bảng
// dịch thứ hai. Ở đây bảng dịch phải tới từ gói outcome, và chỗ dành sẵn không
// được còn lại trên trang đã phục vụ.
func TestAdminHTMLEmbedsLabels(t *testing.T) {
	page := string(AdminHTML())
	if strings.Contains(page, errCodesPlaceholder) {
		t.Fatal("chỗ dành sẵn cho bảng dịch vẫn còn trên trang đã phục vụ")
	}
	labels := map[string]outcome.Label{}
	if errLabels := json.Unmarshal(outcome.LabelsJSON(), &labels); errLabels != nil {
		t.Fatalf("đọc bảng dịch: %v", errLabels)
	}
	if len(labels) == 0 {
		t.Fatal("bảng dịch rỗng")
	}
	for code, label := range labels {
		if !strings.Contains(page, string(code)) {
			t.Errorf("trang thiếu mã %s", code)
		}
		if !strings.Contains(page, label.Short) {
			t.Errorf("trang thiếu nhãn %q của mã %s", label.Short, code)
		}
	}
}

// TestAdminHTMLHasLogTable canh các cột bắt buộc của bảng log.
func TestAdminHTMLHasLogTable(t *testing.T) {
	page := string(AdminHTML())
	for _, column := range []string{"Khi", "Key", "Model", "Nhà cung cấp", "Vào", "Ra",
		"Tiền", "Kết quả", "Số lượt"} {
		if !strings.Contains(page, ">"+column+"<") {
			t.Errorf("bảng log thiếu cột %q", column)
		}
	}
	// Trang gọi ba tuyến, và chỉ ba tuyến đó.
	for _, path := range []string{"'health'", "'logs?'", "'logs/attempts?request_id='"} {
		if !strings.Contains(page, path) {
			t.Errorf("trang không gọi %s", path)
		}
	}
}

// TestAdminHTMLHasNoExternalAssets canh lời hứa "không thư viện ngoài": trang
// chạy trong tiến trình plugin, nơi không có đường ra mạng, nên một thẻ trỏ ra
// ngoài chỉ là một ô trống trên màn hình người vận hành.
func TestAdminHTMLHasNoExternalAssets(t *testing.T) {
	page := string(AdminHTML())
	for _, mark := range []string{"http://", "https://", "//cdn"} {
		if strings.Contains(page, mark) {
			t.Errorf("trang tham chiếu tài nguyên ngoài: %q", mark)
		}
	}
}
