package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestXoaNguoiDung canh tuyến xoá người dùng — tuyến này chưa từng có phép kiểm
// nào, và một nút "Xoá" trên màn hình trỏ vào một tuyến chưa ai chạy là một
// nút không biết có hoạt động hay không.
//
// Hai đường: người dùng sạch thì xoá được và đọc lại ra không tìm thấy; mã
// không tồn tại thì 404 chứ không phải 500.
func TestXoaNguoiDung(t *testing.T) {
	app := newTestApp(t)

	body, _ := json.Marshal(map[string]any{"username": "xoa-thu", "password": "matkhau-dai-du"})
	status, raw := call(t, app, "POST", "/users", body)
	if status != http.StatusOK {
		t.Fatalf("tạo người dùng trả %d: %s", status, raw)
	}
	var created struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.User.ID == "" {
		t.Fatalf("đọc người dùng vừa tạo: %v / %s", err, raw)
	}
	id := created.User.ID

	status, raw = call(t, app, "GET", "/users/delete-preflight?id="+id, nil)
	if status != http.StatusOK {
		t.Fatalf("kiểm trước khi xoá trả %d: %s", status, raw)
	}
	var pre struct {
		Clean    bool     `json:"clean"`
		Blockers []string `json:"blockers"`
	}
	if err := json.Unmarshal(raw, &pre); err != nil {
		t.Fatalf("đọc kiểm trước: %v", err)
	}
	if !pre.Clean || len(pre.Blockers) != 0 {
		t.Fatalf("người dùng mới phải sạch, có: %+v", pre)
	}

	status, raw = call(t, app, "DELETE", "/users?id="+id, nil)
	if status != http.StatusOK {
		t.Fatalf("xoá trả %d: %s", status, raw)
	}
	// Danh sách lọc theo mã trả một danh sách, và danh sách đó phải rỗng.
	status, raw = call(t, app, "GET", "/users?id="+id, nil)
	var after struct {
		Users []json.RawMessage `json:"users"`
	}
	if err := json.Unmarshal(raw, &after); err != nil {
		t.Fatalf("đọc lại danh sách: %v / %s", err, raw)
	}
	if status != http.StatusOK || len(after.Users) != 0 {
		t.Errorf("đọc lại người dùng đã xoá trả %d với %d hàng, mong 0: %s", status, len(after.Users), raw)
	}
	status, _ = call(t, app, "DELETE", "/users?id=usr_khong_co", nil)
	if status != http.StatusNotFound {
		t.Errorf("xoá mã không tồn tại trả %d, mong 404", status)
	}
}
