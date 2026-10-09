package portal_test

import (
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestKetQuaLuotDemCungMotConSoHaiTrang canh kết quả của lượt đếm token trên
// trang người dùng: nó đi qua restrictLogs với đúng bộ cột thật (cột Kết quả
// bật), và nói cùng một con số với trang quản trị.
func TestKetQuaLuotDemCungMotConSoHaiTrang(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES ('registration_open', '1'),
		 ('user_log_columns', 'time,model,result')`); err != nil {
		t.Fatalf("đặt cài đặt: %v", err)
	}
	server, errStart := portal.StartWith(db, portal.Config{Listen: "127.0.0.1:0", Secret: paritySecret})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	defer func() { _ = server.Close() }()
	base := "http://" + server.Addr()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	post(t, client, base+"/auth/register",
		map[string]string{"username": "nguoidem", "password": "matkhaurat-dai"})
	user, _ := getJSON(t, client, base+"/me")["user"].(map[string]any)
	userID, _ := user["id"].(string)
	key, _, errKey := keys.Create(db, paritySecret, keys.CreateInput{
		ID: "k_dem", UserID: userID, Name: "key đếm", ExpiresAt: keys.NeverExpires,
	})
	if errKey != nil {
		t.Fatalf("tạo key: %v", errKey)
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, started_at, finalized_at, outcome, http_status)
		VALUES ('d1', ?, ?, 'count', ?, ?, 'ok', 200)`, key.ID, userID, now, now); err != nil {
		t.Fatalf("dựng lượt đếm: %v", err)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO request_count_results (request_id, input_tokens) VALUES ('d1', 8538)`); err != nil {
		t.Fatalf("ghi kết quả đếm: %v", err)
	}

	hàng, _ := getJSON(t, client, base+"/me/logs")["logs"].([]any)
	if len(hàng) != 1 {
		t.Fatalf("trang người dùng thấy %d dòng, muốn 1", len(hàng))
	}
	mine, _ := hàng[0].(map[string]any)
	if mine["count_tokens"] != float64(8538) {
		t.Errorf("trang người dùng: count_tokens = %v, muốn 8538", mine["count_tokens"])
	}
	theirs := adminLogs(t, &api.App{DB: db, Secret: paritySecret}, userID)
	if len(theirs) != 1 || theirs[0]["count_tokens"] != mine["count_tokens"] {
		t.Errorf("trang quản trị nói %v, trang người dùng nói %v", theirs, mine["count_tokens"])
	}
}
