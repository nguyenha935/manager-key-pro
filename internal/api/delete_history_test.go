package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestXoaNguoiDungCoLichSu canh cặp luật của lược đồ 2: xoá người dùng kéo theo
// key của họ, còn dòng log ở lại NGUYÊN VẸN với tên đã chụp — không cần key hay
// người dùng còn tồn tại để đọc.
func TestXoaNguoiDungCoLichSu(t *testing.T) {
	app := newTestApp(t)
	body, _ := json.Marshal(map[string]any{"username": "co-lich-su", "password": "matkhau-dai-du"})
	status, raw := call(t, app, "POST", "/users", body)
	if status != http.StatusOK {
		t.Fatalf("tạo người dùng: %d %s", status, raw)
	}
	var created struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(raw, &created)
	userID := created.User.ID

	// Chèn key thẳng vào bảng: phép kiểm này hỏi về xoá, không hỏi về mã hoá,
	// và app thử không mang khoá mã hoá.
	const keyID = "key-co-log-id"
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name,
			created_at, updated_at)
		VALUES (?, ?, 'hash-co-log', X'00', X'00', 'sk-', 'abcd', 'key-co-log', 1, 1)`,
		keyID, userID); err != nil {
		t.Fatal(err)
	}
	var key struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	key.Key.ID = keyID

	// Một request đã ghi cho key này, chụp tên như cổng vào sẽ chụp.
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, key_name, key_last4, user_name,
			model_requested, model_resolved, started_at, finalized_at, outcome)
		VALUES ('r-lich-su', ?, ?, 'key-co-log', 'abcd', 'co-lich-su',
			'claude-opus-5', 'claude-opus-5', 1000, 2000, 'ok')`, key.Key.ID, userID); err != nil {
		t.Fatal(err)
	}

	status, raw = call(t, app, "DELETE", "/users?id="+userID, nil)
	if status != http.StatusOK {
		t.Fatalf("xoá người dùng có lịch sử phải được: %d %s", status, raw)
	}
	var keys, requests int
	_ = app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM keys WHERE user_id = ?`, userID).Scan(&keys)
	_ = app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM requests WHERE request_id = 'r-lich-su'`).Scan(&requests)
	if keys != 0 {
		t.Errorf("key của người dùng đã xoá còn %d hàng, mong 0", keys)
	}
	if requests != 1 {
		t.Fatalf("dòng log biến mất theo người dùng: còn %d hàng, mong 1", requests)
	}

	// Và dòng log vẫn đọc được đủ tên qua tuyến log — không JOIN bảng nào.
	status, raw = call(t, app, "GET", "/logs?key_id="+key.Key.ID, nil)
	if status != http.StatusOK {
		t.Fatalf("đọc log: %d %s", status, raw)
	}
	var logs struct {
		Logs []struct {
			KeyName  string `json:"key_name"`
			KeyLast4 string `json:"key_last4"`
			UserName string `json:"user_name"`
		} `json:"logs"`
	}
	_ = json.Unmarshal(raw, &logs)
	if len(logs.Logs) != 1 || logs.Logs[0].KeyName != "key-co-log" || logs.Logs[0].KeyLast4 != "abcd" || logs.Logs[0].UserName != "co-lich-su" {
		t.Fatalf("hàng log sau khi xoá chủ = %+v, mong đủ tên đã chụp", logs.Logs)
	}
}
