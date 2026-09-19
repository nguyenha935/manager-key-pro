// Phép kiểm này nằm ở gói thử NGOÀI (portal_test) vì nó nhập cả api lẫn
// portal, còn api thì nhập portal. Gói thử ngoài là cách duy nhất đối chiếu
// được hai bề mặt mà không tạo vòng nhập.
package portal_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var paritySecret = []byte("0123456789abcdef0123456789abcdef")

// TestTrangNguoiDungVaTrangQuanTriNoiCungMotConSo là phép kiểm mà LUẬT SỐ LIỆU
// của dự án này tồn tại vì nó.
//
// Bản trước để bốn cột tiền ở bốn bảng khác nhau và mỗi màn hình đọc một cột,
// nên trang người dùng và trang quản trị nói hai con số cho cùng một request.
// Ở đây cả hai đọc khung nhìn request_view, và phép kiểm so từng con số một.
func TestTrangNguoiDungVaTrangQuanTriNoiCungMotConSo(t *testing.T) {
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
		map[string]string{"username": "nguoidung", "password": "matkhaurat-dai"})
	profile := getJSON(t, client, base+"/me")
	user, _ := profile["user"].(map[string]any)
	userID, _ := user["id"].(string)
	if userID == "" {
		t.Fatalf("không đọc được mã người dùng: %v", profile)
	}

	key, _, errKey := keys.Create(db, paritySecret, keys.CreateInput{
		ID: "k_doi_chieu", UserID: userID, Name: "key đối chiếu",
		ExpiresAt: keys.NeverExpires,
	})
	if errKey != nil {
		t.Fatalf("tạo key: %v", errKey)
	}

	// Con số cố ý lẻ: một sai lệch một đồng cũng phải lộ ra.
	const (
		tokens   int64 = 1234
		cost     int64 = 7_654_321
		wallet   int64 = 4_000_000
		quota    int64 = 3_000_000
		uncover  int64 = 654_321
		requestI       = "req_doi_chieu"
	)
	seed(t, db, requestI, key.ID, userID, tokens, cost, wallet, quota, uncover)

	// Mở mọi cột cho trang người dùng: phép đối chiếu chỉ có nghĩa khi hai bề
	// mặt được xem cùng một bộ trường. Bộ cột mặc định cố ý hẹp hơn.
	if _, errCols := db.SQL().Exec(`INSERT INTO settings (key, value) VALUES ('user_log_columns', ?)`,
		strings.Join(portal.AllUserLogColumns(), ",")); errCols != nil {
		t.Fatalf("mở cột: %v", errCols)
	}

	// Bề mặt người dùng.
	portalBody := getJSON(t, client, base+"/me/logs")
	portalRows, _ := portalBody["logs"].([]any)
	if len(portalRows) != 1 {
		t.Fatalf("trang người dùng thấy %d dòng, muốn 1", len(portalRows))
	}
	mine, _ := portalRows[0].(map[string]any)

	// Bề mặt quản trị, gọi đúng đường máy chủ gọi.
	admin := &api.App{DB: db, Secret: paritySecret}
	adminRows := adminLogs(t, admin, userID)
	if len(adminRows) != 1 {
		t.Fatalf("trang quản trị thấy %d dòng, muốn 1", len(adminRows))
	}
	theirs := adminRows[0]

	for _, field := range []string{
		"cost_micro", "charged_micro", "uncovered_micro", "settlement_lines",
		"total_tokens", "input_tokens", "output_tokens", "uncached_input",
		"cache_read", "cache_write", "reasoning_tokens",
		"outcome", "error_code", "http_status", "model_resolved", "started_at",
	} {
		if mine[field] != theirs[field] {
			t.Errorf("%s: trang người dùng nói %v, trang quản trị nói %v",
				field, mine[field], theirs[field])
		}
	}
	// Và con số đã thu phải đúng bằng tổng hai cột đã thu thật, chứ không phải
	// một con số nào đó gần đúng.
	if got, want := mine["charged_micro"], float64(wallet+quota); got != want {
		t.Fatalf("đã thu %v, muốn %v", got, want)
	}

	// VÀ Ở ĐÚNG BỘ CỘT ĐANG DÙNG THẬT.
	//
	// Phần trên mở hết cột, đúng cho việc đối chiếu con số, nhưng nó không nói
	// được gì về bộ cột người vận hành thật sự đặt — và chính ở bộ ấy bảng thật
	// đã hỏng: với time,key,model,result,latency,total,cost thì ô Tổng token mất
	// năm trường và in ra "↓0 / ↑0" dưới một con số tổng đúng.
	for _, bộ := range []struct {
		tên string
		cột []string
	}{
		{"bộ mặc định", portal.DefaultUserLogColumns},
		{"bộ đang dùng trên máy thật", []string{"time", "key", "model", "result", "latency", "total", "cost"}},
	} {
		if _, err := db.SQL().Exec(
			`INSERT INTO settings (key, value) VALUES ('user_log_columns', ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			strings.Join(bộ.cột, ",")); err != nil {
			t.Fatalf("%s: đặt cột: %v", bộ.tên, err)
		}
		thân := getJSON(t, client, base+"/me/logs")
		hàng, _ := thân["logs"].([]any)
		if len(hàng) != 1 {
			t.Fatalf("%s: thấy %d dòng, muốn 1", bộ.tên, len(hàng))
		}
		có, _ := hàng[0].(map[string]any)

		for _, cột := range bộ.cột {
			for _, f := range portal.FieldsOfColumn(cột) {
				if _, ok := có[f]; !ok {
					t.Errorf("%s: cột %q được tick mà JSON thiếu trường %q;"+
						" ô ấy sẽ in ra số 0 chứ không phải dấu gạch",
						bộ.tên, cột, f)
				}
			}
		}
	}

	// VÀ KHÔNG CÓ TUYẾN CHI TIẾT CHO NGƯỜI DÙNG.
	//
	// Con số tiền của người dùng đọc ở CỘT của bảng log - phần trên vừa so
	// từng con số một - chứ không ở một màn hình chi tiết: chi tiết là của
	// admin.
	//
	// Nó từng trả logRow THÔ - không qua restrictLogs - cùng các dòng chốt có
	// cả provider và hệ số giá, tức người dùng đọc được nhà cung cấp bất kể
	// người vận hành cho phép cột nào. Một lệnh cấm không có phép kiểm thì bản
	// sau ai thêm lại là không ai biết.
	resp, errDetail := client.Get(base + "/me/logs/detail?request_id=" + requestI)
	if errDetail != nil {
		t.Fatalf("gọi tuyến chi tiết: %v", errDetail)
	}
	if errClose := resp.Body.Close(); errClose != nil {
		t.Errorf("đóng thân trả lời: %v", errClose)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("/me/logs/detail trả %d, muốn 404: chi tiết log là của admin",
			resp.StatusCode)
	}
}

// seed dựng một request đã chốt tiền.
func seed(t *testing.T, db *store.DB, requestID, keyID, userID string,
	tokens, cost, wallet, quota, uncovered int64) {
	t.Helper()
	now := store.Now()
	errTx := db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			INSERT INTO requests (request_id, key_id, user_id, kind, model_requested,
				model_resolved, started_at, finalized_at, outcome, http_status)
			VALUES (?, ?, ?, 'chat', 'mo-hinh-thu', 'mo-hinh-thu', ?, ?, 'ok', 200)`,
			requestID, keyID, userID, now, now); err != nil {
			return err
		}
		_, err := tx.Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model,
				uncached_input, cache_read, cache_write, output, reasoning,
				total_tokens, cost_micro, charged_wallet_micro, charged_quota_micro_equiv,
				uncovered_micro, settled_at)
			VALUES (?, 'served', 'served', ?, ?, 'mo-hinh-thu',
				700, 200, 34, 300, 0, ?, ?, ?, ?, ?, ?)`,
			requestID, keyID, userID, tokens, cost, wallet, quota, uncovered, now)
		return err
	})
	if errTx != nil {
		t.Fatalf("dựng request mẫu: %v", errTx)
	}
}

// adminLogs gọi tuyến /logs của bảng tuyến quản trị và bóc hai lớp vỏ.
func adminLogs(t *testing.T, app *api.App, userID string) []map[string]any {
	t.Helper()
	raw, errDispatch := app.Dispatch("GET", "/logs?user_id="+userID, nil)
	if errDispatch != nil {
		t.Fatalf("gọi tuyến quản trị: %v", errDispatch)
	}
	var envelope api.Envelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("đọc vỏ trả lời: %v", err)
	}
	if !envelope.OK {
		t.Fatalf("tuyến quản trị trả lỗi: %v", envelope.Error)
	}
	var response struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	if err := json.Unmarshal(envelope.Result, &response); err != nil {
		t.Fatalf("đọc trả lời HTTP của tuyến quản trị: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("tuyến quản trị trả %d: %s", response.StatusCode, response.Body)
	}
	var body struct {
		Logs []map[string]any `json:"logs"`
	}
	if err := json.Unmarshal(response.Body, &body); err != nil {
		t.Fatalf("đọc danh sách nhật ký quản trị: %v", err)
	}
	return body.Logs
}

func post(t *testing.T, client *http.Client, url string, body any) map[string]any {
	t.Helper()
	raw, errMarshal := json.Marshal(body)
	if errMarshal != nil {
		t.Fatalf("đóng gói thân yêu cầu: %v", errMarshal)
	}
	resp, errPost := client.Post(url, "application/json", bytes.NewReader(raw))
	if errPost != nil {
		t.Fatalf("gọi %s: %v", url, errPost)
	}
	return decode(t, resp, url)
}

func getJSON(t *testing.T, client *http.Client, url string) map[string]any {
	t.Helper()
	resp, errGet := client.Get(url)
	if errGet != nil {
		t.Fatalf("gọi %s: %v", url, errGet)
	}
	return decode(t, resp, url)
}

func decode(t *testing.T, resp *http.Response, url string) map[string]any {
	t.Helper()
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("đóng thân trả lời: %v", err)
		}
	}()
	raw, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		t.Fatalf("đọc thân trả lời: %v", errRead)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s trả %d: %s", url, resp.StatusCode, raw)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("đọc JSON của %s: %v (%s)", url, err, raw)
	}
	return out
}
