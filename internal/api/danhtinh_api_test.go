package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// Trang quản lý hiện @username Telegram thay cho mã số: danh sách người dùng
// mang danh tính, và tuyến làm mới trả hàng mới nhất kể cả khi Telegram không
// trả lời được.
func TestNguoiDungMangDanhTinhTelegram(t *testing.T) {
	app := newTestApp(t)
	id := int64(940001)
	u, err := account.Create(app.DB, account.CreateUserInput{Username: "tg940001", TelegramID: &id})
	if err != nil {
		t.Fatal(err)
	}
	thường, err := account.Create(app.DB, account.CreateUserInput{Username: "matkhau"})
	if err != nil {
		t.Fatal(err)
	}
	if err := account.SaveTelegramProfile(app.DB, account.TelegramProfile{TelegramID: id, Username: "bao_an", FirstName: "Bảo", LastName: "An"}); err != nil {
		t.Fatal(err)
	}

	status, body := call(t, app, "GET", "/users?limit=50", nil)
	if status != http.StatusOK {
		t.Fatalf("danh sách trả %d (%s)", status, body)
	}
	var ds struct {
		Users []userRow `json:"users"`
	}
	if err := json.Unmarshal(body, &ds); err != nil {
		t.Fatal(err)
	}
	var hàng *userRow
	for i := range ds.Users {
		if ds.Users[i].ID == u.ID {
			hàng = &ds.Users[i]
		}
	}
	if hàng == nil || hàng.TelegramUsername != "bao_an" || hàng.TelegramName != "Bảo An" || hàng.TelegramCheckedAt == 0 {
		t.Fatalf("hàng người dùng không mang danh tính Telegram: %+v", hàng)
	}

	// Cổng không chạy thì không hỏi được Telegram: vẫn trả hàng đang có, kèm lý do.
	status, body = call(t, app, "POST", "/users/telegram/refresh", []byte(`{"id":"`+u.ID+`"}`))
	var làmMới struct {
		User         userRow `json:"user"`
		RefreshError string  `json:"refresh_error"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &làmMới) != nil || làmMới.User.TelegramUsername != "bao_an" || làmMới.RefreshError == "" {
		t.Fatalf("làm mới khi cổng tắt trả %d (%s)", status, body)
	}
	if status, body := call(t, app, "POST", "/users/telegram/refresh", []byte(`{"id":"`+thường.ID+`"}`)); status != http.StatusBadRequest {
		t.Fatalf("làm mới tài khoản chưa gắn Telegram trả %d (%s)", status, body)
	}
}
