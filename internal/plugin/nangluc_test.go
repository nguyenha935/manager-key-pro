package plugin

import (
	"encoding/json"
	"slices"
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

// TestLuatNangLucCuaCombo: CPA chỉ hỏi model.route khi đủ mọi điều dưới đây; thiếu một điều thì nó bỏ
// combo mà chỉ ghi một dòng cảnh báo. Và mọi phương thức CPA sẽ gọi theo bản khai đều phải có người
// trả lời.
func TestLuatNangLucCuaCombo(t *testing.T) {
	raw, err := RegistrationEnvelope(map[string]any{"name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			SchemaVersion int `json:"schema_version"`
			Capabilities  struct {
				Registrar bool     `json:"model_registrar"`
				Router    bool     `json:"model_router"`
				Executor  bool     `json:"executor"`
				Scope     string   `json:"executor_model_scope"`
				In        []string `json:"executor_input_formats"`
				Out       []string `json:"executor_output_formats"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	c := env.Result.Capabilities
	formats := []string{"openai", "openai-response", "claude", "gemini", "codex", "antigravity", "interactions"}
	if !c.Registrar || !c.Router || !c.Executor || c.Scope != "static" || !slices.Equal(c.In, formats) || !slices.Equal(c.Out, formats) {
		t.Fatalf("bản khai %+v", c)
	}
	if env.Result.SchemaVersion != 5 {
		t.Fatalf("bậc ABI %d: từ bậc 6 CPA đổi cách thoát ký tự của trang quản trị", env.Result.SchemaVersion)
	}
	for _, m := range []string{"model.register", "model.route", "executor.identifier", "executor.execute",
		"executor.execute_stream", "executor.count_tokens", "executor.http_request"} {
		raw, err := handleMethod(m, []byte("{}"))
		if err != nil || strings.Contains(string(raw), "unknown_method") {
			t.Errorf("%s: %s %v", m, raw, err)
		}
	}
}
