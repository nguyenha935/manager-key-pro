package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func đọcCàiĐặt(t *testing.T, app *App, method string, thân []byte) map[string]string {
	t.Helper()
	status, body := call(t, app, method, "/settings", thân)
	if status != http.StatusOK {
		t.Fatalf("%s /settings trả %d: %s", method, status, body)
	}
	var out struct {
		Settings map[string]string `json:"settings"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc trả lời: %v", err)
	}
	return out.Settings
}

// TestCaiDatChuaDatTraMacDinhThat: trang Cài đặt vẽ thẳng câu trả lời này, nên khoá
// chưa đặt hay để trống phải ra đúng con số máy chủ đang dùng. Trang tự chép số mặc
// định thì bản cài mới hiện 30 ngày trong khi phiên sống 14, và hiện cột Nhà cung cấp
// như thể khách đã thấy nó.
func TestCaiDatChuaDatTraMacDinhThat(t *testing.T) {
	muốn := map[string]string{
		"user_log_columns":         "time,key,model,result,latency,input,output,cost",
		"session_ttl_days":         "14",
		"min_password_len":         "8",
		"login_lock_after":         "5",
		"public_auth_rpm":          "10",
		"portal_path":              "/user",
		"full_log_retention_hours": "72",
		"history_retention_days":   "90",
	}
	app := newTestApp(t)
	canh := func(lúc string, got map[string]string) {
		t.Helper()
		for k, v := range muốn {
			if got[k] != v {
				t.Errorf("%s: %s = %q, muốn %q", lúc, k, got[k], v)
			}
		}
	}
	canh("chưa đặt gì", đọcCàiĐặt(t, app, "GET", nil))
	trống := map[string]string{}
	for k := range muốn {
		trống[k] = " "
	}
	thân, _ := json.Marshal(trống)
	canh("trả lời của lần lưu ô trống", đọcCàiĐặt(t, app, "POST", thân))
	canh("ô để trống", đọcCàiĐặt(t, app, "GET", nil))

	// Đã đặt thì giữ nguyên, kể cả số 0 của trần xác thực: 0 là bỏ chặn.
	got := đọcCàiĐặt(t, app, "POST", []byte(`{"public_auth_rpm":"0","session_ttl_days":"30","user_log_columns":"time,provider"}`))
	if got["public_auth_rpm"] != "0" || got["session_ttl_days"] != "30" || got["user_log_columns"] != "time,provider" {
		t.Errorf("giá trị đã đặt bị thay: %v", got)
	}
}

// TestHanGiuLichSuSaiThiKhongGhi: con số này quyết định dữ liệu nào bị xoá, nên giá trị
// ngoài khoảng bị từ chối nguyên cả lô, còn 0 là giữ mãi và phải ghi được.
func TestHanGiuLichSuSaiThiKhongGhi(t *testing.T) {
	app := newTestApp(t)
	for _, sai := range []string{"9", "-1", "abc", "99999"} {
		thân, _ := json.Marshal(map[string]string{"history_retention_days": sai, "session_ttl_days": "33"})
		if status, body := call(t, app, "POST", "/settings", thân); status != http.StatusBadRequest {
			t.Errorf("hạn giữ %q trả %d: %s", sai, status, body)
		}
	}
	if got := đọcCàiĐặt(t, app, "GET", nil); got["history_retention_days"] != "90" || got["session_ttl_days"] != "14" {
		t.Errorf("lô bị từ chối vẫn ghi: %v", got)
	}
	if got := đọcCàiĐặt(t, app, "POST", []byte(`{"history_retention_days":"0"}`)); got["history_retention_days"] != "0" {
		t.Errorf("giữ mãi ghi thành %q", got["history_retention_days"])
	}
}
