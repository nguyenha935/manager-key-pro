package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh tuyến quản trị của tập credential gói.
//
// Phép hỏi "credential có thật không" nằm ở tầng này chứ không ở gói plans, vì
// danh mục credential ở bậc cao hơn gói ấy. Nó phải chạy TRƯỚC khi ghi: một gói
// ghim credential không tồn tại sẽ trả 403 cho mọi lượt gọi của mọi key đã mua,
// mà không có lỗi nào để đọc ở chỗ bán.

func gieoCredential(t *testing.T, app *App, id, provider string) {
	t.Helper()
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label,
			base_url, status, disabled, status_message, unavailable, retry_after,
			sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES (?, '', ?, 'apikey', '', '', 'active', 0, '', 0, 0, 1, ?, ?, ?, 0)`,
		id, provider, store.Now(), store.Now(), store.Now()); err != nil {
		t.Fatalf("gieo credential: %v", err)
	}
}

func thânGói(creds string) []byte {
	return []byte(`{"name":"gói ghim","price_credit":0,` +
		`"windows":[{"dimension":"token","total_amount":1000,"window_hours":0}],` +
		`"credentials":` + creds + `}`)
}

func TestTaoGoiGhimCredentialKhongTonTaiBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"codex:khong-co-that","cap_dimension":"token","cap_amount":100,"cap_window_hours":24}]`))
	if status == 200 {
		t.Fatalf("gói ghim credential không tồn tại mà vẫn tạo được: %s", body)
	}
	if !strings.Contains(string(body), "danh mục") {
		t.Fatalf("thông điệp không nói lý do: %s", body)
	}
	// Và KHÔNG được để lại một gói nửa vời trong danh mục.
	var đếm int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM packages`).Scan(&đếm); err != nil {
		t.Fatalf("đếm gói: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("còn %d gói trong danh mục sau khi từ chối", đếm)
	}
}

func TestTaoGoiGhimCredentialThieuTranBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "codex:apikey:abc", "codex")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"codex:apikey:abc","cap_dimension":"token","cap_amount":0,"cap_window_hours":24}]`))
	if status == 200 {
		t.Fatalf("gói gán credential mà thiếu trần vẫn tạo được: %s", body)
	}
	// Và phải bị từ chối TRƯỚC khi ghi hàng nào. Phép canh hình dạng cũng nằm
	// trong ReplaceCredentials, nên chỉ đòi "bị từ chối" là một phép kiểm
	// không phân biệt được hai chuyện: từ chối ở cửa, và từ chối sau khi đã
	// tạo gói rồi để nó nằm lại nửa vời.
	var đếm int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM packages`).Scan(&đếm); err != nil {
		t.Fatalf("đếm gói: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("còn %d gói trong danh mục sau khi từ chối", đếm)
	}
}

func TestTaoGoiGhimCredentialHopLeThiDocLaiDuoc(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "codex:apikey:abc", "codex")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"codex:apikey:abc","cap_dimension":"token","cap_amount":5000,"cap_window_hours":24}]`))
	if status != 200 {
		t.Fatalf("gói hợp lệ mà bị từ chối: %d %s", status, body)
	}
	var out struct {
		Package struct {
			ID          string `json:"id"`
			Credentials []struct {
				AccountRef string `json:"account_ref"`
				CapAmount  int64  `json:"cap_amount"`
			} `json:"credentials"`
		} `json:"package"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc câu trả lời: %v (%s)", err, body)
	}
	if len(out.Package.Credentials) != 1 {
		t.Fatalf("đường đọc gói không trả tập credential: %s", body)
	}
	if out.Package.Credentials[0].AccountRef != "codex:apikey:abc" ||
		out.Package.Credentials[0].CapAmount != 5000 {
		t.Fatalf("tập credential đọc ra sai: %s", body)
	}

	// Đường LIỆT KÊ phải trả cùng hình dạng với đường chi tiết, nếu không hai
	// màn hình sẽ nói hai điều khác nhau về cùng một gói.
	statusList, bodyList := call(t, app, "GET", "/packages", nil)
	if statusList != 200 {
		t.Fatalf("liệt kê gói: %d %s", statusList, bodyList)
	}
	if !strings.Contains(string(bodyList), "codex:apikey:abc") {
		t.Fatalf("đường liệt kê không trả tập credential: %s", bodyList)
	}
}
