package portal_test

import (
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDoiTenKeyKhongResetBinding là phép kiểm của một lỗi ÂM THẦM.
//
// keys.Update ghi đè CẢ hàng, và literal ở keys_me.go bỏ trống BindingMode với
// BindingStrategy, nên normalizeBinding biến chuỗi rỗng thành cpa/priority.
// Hậu quả: người dùng đổi tên key là cách chọn credential của key ấy đổi theo,
// luồng đổ vào credential đầu danh sách thay vì xoay vòng. Comment ngay trên
// literal lại nói "Mọi trường khác chép NGUYÊN", nên lỗi vô hình với người đọc.
func TestDoiTenKeyKhongResetBinding(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	}()
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES ('registration_open', '1')`); err != nil {
		t.Fatalf("mở cửa đăng ký: %v", err)
	}

	server, errStart := portal.StartWith(db, portal.Config{
		Listen: "127.0.0.1:0", Secret: paritySecret,
	})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	defer func() {
		if err := server.Close(); err != nil {
			t.Errorf("đóng cổng: %v", err)
		}
	}()
	base := "http://" + server.Addr()

	jar, errJar := cookiejar.New(nil)
	if errJar != nil {
		t.Fatalf("dựng hũ cookie: %v", errJar)
	}
	client := &http.Client{Jar: jar}
	post(t, client, base+"/auth/register",
		map[string]string{"username": "chubinding", "password": "matkhaurat-dai"})
	profile := getJSON(t, client, base+"/me")
	user, _ := profile["user"].(map[string]any)
	userID, _ := user["id"].(string)
	if userID == "" {
		t.Fatalf("không đọc được mã người dùng: %v", profile)
	}

	key, _, errKey := keys.Create(db, paritySecret, keys.CreateInput{
		ID: "k_binding", UserID: userID, Name: "tên cũ", ExpiresAt: keys.NeverExpires,
		BindingMode: keys.BindingModePlugin, BindingStrategy: keys.StrategyRoundRobin,
	})
	if errKey != nil {
		t.Fatalf("tạo key: %v", errKey)
	}
	if key.BindingMode != keys.BindingModePlugin {
		t.Fatalf("key dựng ra đã sai chế độ: %q", key.BindingMode)
	}

	post(t, client, base+"/me/keys/update",
		map[string]any{"id": key.ID, "name": "tên mới"})

	sau, errĐọc := keys.ByID(db, key.ID)
	if errĐọc != nil {
		t.Fatalf("đọc lại key: %v", errĐọc)
	}
	if sau.Name != "tên mới" {
		t.Errorf("tên key = %q, muốn %q", sau.Name, "tên mới")
	}
	if sau.BindingMode != keys.BindingModePlugin {
		t.Errorf("chế độ gán credential thành %q, muốn giữ %q - đổi tên key đã reset binding",
			sau.BindingMode, keys.BindingModePlugin)
	}
	if sau.BindingStrategy != keys.StrategyRoundRobin {
		t.Errorf("chiến lược thành %q, muốn giữ %q",
			sau.BindingStrategy, keys.StrategyRoundRobin)
	}
}
