package api

import (
	"encoding/json"
	"net/http"
	"strings"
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

// Người vận hành gỡ được Telegram của một tài khoản: đó là cách đuổi một
// Telegram lạ khỏi tài khoản khách, nên phiên đang mở cũng phải đi theo.
func TestNguoiVanHanhGoTelegram(t *testing.T) {
	app := newTestApp(t)
	id := int64(940002)
	u, err := account.Create(app.DB, account.CreateUserInput{Username: "tg940002", TelegramID: &id})
	if err != nil {
		t.Fatal(err)
	}
	if err := account.SaveTelegramProfile(app.DB, account.TelegramProfile{TelegramID: id, Username: "nguoi_la"}); err != nil {
		t.Fatal(err)
	}
	if _, err := account.CreateSession(app.DB, u.ID, "", "", 1); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, app, "POST", "/users/telegram/unlink", []byte(`{"id":"`+u.ID+`"}`))
	var out struct {
		User            userRow `json:"user"`
		SessionsDropped int64   `json:"sessions_dropped"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &out) != nil {
		t.Fatalf("gỡ Telegram trả %d (%s)", status, body)
	}
	if out.User.TelegramID != nil || out.User.TelegramUsername != "" || out.User.HasPassword || out.SessionsDropped != 1 {
		t.Errorf("sau khi gỡ: %+v, thu hồi %d phiên", out.User, out.SessionsDropped)
	}
	if m, err := account.TelegramProfiles(app.DB, []int64{id}); err != nil || len(m) != 0 {
		t.Errorf("đã gỡ mà hệ còn giữ tên Telegram: %v %v", m, err)
	}
	var chiTiết string
	if err := app.DB.SQL().QueryRow(`SELECT detail FROM audit_log WHERE user_id = ? AND action = 'user.telegram.unlink'`, u.ID).Scan(&chiTiết); err != nil || !strings.Contains(chiTiết, "940002") {
		t.Errorf("sổ thao tác không nói đã gỡ Telegram nào: %q %v", chiTiết, err)
	}
	if status, body := call(t, app, "POST", "/users/telegram/unlink", []byte(`{"id":"`+u.ID+`"}`)); status != http.StatusBadRequest {
		t.Errorf("chưa gắn gì mà gỡ trả %d (%s)", status, body)
	}
}

// Mỗi hàng người dùng mang sẵn tên người giới thiệu: danh sách đã lọc thường không có người
// ấy, nên trang tự tra thì chỉ còn mã. Hàng trả về sau khi sửa hay gỡ Telegram thay hàng
// trong bộ nhớ của trang, nên cũng phải mang tên.
func TestNguoiDungKemTenNguoiGioiThieu(t *testing.T) {
	app := newTestApp(t)
	tgID := int64(777)
	cha, err := account.Create(app.DB, account.CreateUserInput{Username: "nguoi-moi"})
	if err != nil {
		t.Fatal(err)
	}
	con, err := account.Create(app.DB, account.CreateUserInput{Username: "tuyen-duoi", ReferredBy: cha.ID, TelegramID: &tgID})
	if err != nil {
		t.Fatal(err)
	}
	type hàng struct {
		Tên string `json:"referred_by_name"`
	}
	gọi := func(cách, tuyến, thân string, vào any) {
		t.Helper()
		status, body := call(t, app, cách, tuyến, []byte(thân))
		if status != http.StatusOK {
			t.Fatalf("%s %s trả %d: %s", cách, tuyến, status, body)
		}
		if err := json.Unmarshal(body, vào); err != nil {
			t.Fatal(err)
		}
	}
	for q, muốn := range map[string]string{"tuyen-duoi": "nguoi-moi", "nguoi-moi": ""} {
		var out struct {
			Users []hàng `json:"users"`
		}
		gọi("GET", "/users?q="+q, "", &out)
		if len(out.Users) != 1 || out.Users[0].Tên != muốn {
			t.Errorf("tìm %q ra %+v, muốn một hàng với người giới thiệu %q", q, out.Users, muốn)
		}
	}
	for _, g := range []struct{ tuyến, thân string }{
		{"/users/update", `{"id":"` + con.ID + `","credit_limit":0}`},
		{"/users/telegram/unlink", `{"id":"` + con.ID + `"}`},
	} {
		var out struct {
			User hàng `json:"user"`
		}
		gọi("POST", g.tuyến, g.thân, &out)
		if out.User.Tên != "nguoi-moi" {
			t.Errorf("%s trả hàng với người giới thiệu %q, muốn nguoi-moi", g.tuyến, out.User.Tên)
		}
	}
}
