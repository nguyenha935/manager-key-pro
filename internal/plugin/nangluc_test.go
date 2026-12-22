package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestBietPluginQuiesce: CPA gọi plugin.quiesce ở bản cũ trước khi nạp bản mới.
// Trả "không biết phương thức" thì CPA nạp bản mới đè lên một bản cũ còn giữ cổng
// và tệp dữ liệu. Chưa gắn lõi thì câu trả lời đúng là "chưa sẵn sàng".
func TestBietPluginQuiesce(t *testing.T) {
	raw, err := handleMethod("plugin.quiesce", nil)
	if err != nil || !strings.Contains(string(raw), `"not_ready"`) {
		t.Fatalf("plugin.quiesce trả %s %v", raw, err)
	}
}

// TestKhaiNangLucChonCredentialQuaMoiBacUuTien canh một cờ mà thiếu nó thì
// tính năng chết LẶNG.
//
// Không khai scheduler_across_priorities thì máy chủ CHỈ đưa bậc ưu tiên cao
// nhất vào danh sách ứng viên. Gói ghim một credential ở bậc thấp hơn sẽ không
// bao giờ có mặt trong danh sách, và cổng chặn trả 403 "nhà cung cấp bị chặn"
// mà không có lỗi nào để đọc và không có gì để tra.
func TestKhaiNangLucChonCredentialQuaMoiBacUuTien(t *testing.T) {
	raw, err := RegistrationEnvelope(map[string]any{"name": "test"})
	if err != nil {
		t.Fatalf("dựng bản khai: %v", err)
	}
	var bọc struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &bọc); err != nil {
		t.Fatalf("đọc phong bì: %v", err)
	}
	if !bọc.OK {
		t.Fatalf("phong bì không ok: %s", raw)
	}
	var reg struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(bọc.Result, &reg); err != nil {
		t.Fatalf("đọc bản khai: %v (thân %s)", err, bọc.Result)
	}
	for _, cờ := range []string{"scheduler", "scheduler_across_priorities"} {
		if reg.Capabilities[cờ] != true {
			t.Fatalf("cờ %q = %#v, muốn true", cờ, reg.Capabilities[cờ])
		}
	}
}
