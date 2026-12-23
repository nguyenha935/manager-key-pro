package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh tuyến quản trị của tập credential gói.
//
// Phép hỏi "credential có thật không" nằm ở tầng này chứ không ở gói plans, vì
// danh mục credential ở bậc cao hơn gói ấy. Nó phải chạy TRƯỚC khi ghi: một gói
// ghim credential không tồn tại sẽ trả 403 cho mọi lượt gọi của mọi key đã mua,
// mà không có lỗi nào để đọc ở chỗ bán.
//
// MỌI MÃ Ở ĐÂY LÀ HÌNH DẠNG ĐO ĐƯỢC TRÊN MÁY ĐANG CHẠY, không phải chuỗi tự
// đặt cho dễ. Bản đầu của bộ kiểm này dùng "codex:apikey:abc" và nó xanh, vì
// chuỗi đó trùng nguyên một mã hàng danh mục nên phép tra cũ nhận ra ở nhánh
// mã trần. Màn hình không bao giờ sinh ra chuỗi ấy: nó ghép tên nhà cung cấp
// với MÃ ĐẦY ĐỦ, và mã đầy đủ của credential api-key tự chứa hai dấu hai
// chấm. Một phép kiểm xanh trên hình dạng không ai sinh ra là một phép kiểm
// không canh gì.
const (
	// api-key: mã tự chứa dấu hai chấm, nên mục có BỐN đoạn.
	mãAPIKey  = "claude:apikey:a1a1a1a1a1a1"
	mụcAPIKey = "claude:" + mãAPIKey
	// OAuth: mã là tên tệp đăng nhập, nên mục có HAI đoạn.
	mãOAuth  = "codex-12345678-a@gmail.com-free.json"
	mụcOAuth = "codex:" + mãOAuth
)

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
	gieoCredential(t, app, mãAPIKey, "claude")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"`+mụcAPIKey+`","cap_dimension":"token","cap_amount":0,"cap_window_hours":24}]`))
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
	gieoCredential(t, app, mãAPIKey, "claude")
	gieoCredential(t, app, mãOAuth, "codex")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"`+mụcAPIKey+`","cap_dimension":"token","cap_amount":5000,"cap_window_hours":24},`+
			`{"account_ref":"`+mụcOAuth+`","cap_dimension":"request","cap_amount":700,"cap_window_hours":5},`+
			`{"account_ref":"codex","cap_dimension":"token","cap_amount":9000,"cap_window_hours":0}]`))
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
	if len(out.Package.Credentials) != 3 {
		t.Fatalf("đường đọc gói không trả đủ tập credential: %s", body)
	}
	trần := map[string]int64{}
	for _, c := range out.Package.Credentials {
		trần[c.AccountRef] = c.CapAmount
	}
	for mục, muốn := range map[string]int64{mụcAPIKey: 5000, mụcOAuth: 700, "codex": 9000} {
		if trần[mục] != muốn {
			t.Fatalf("mục %q có trần %d, muốn %d: %s", mục, trần[mục], muốn, body)
		}
	}

	// Đường LIỆT KÊ phải trả cùng hình dạng với đường chi tiết, nếu không hai
	// màn hình sẽ nói hai điều khác nhau về cùng một gói.
	statusList, bodyList := call(t, app, "GET", "/packages", nil)
	if statusList != 200 {
		t.Fatalf("liệt kê gói: %d %s", statusList, bodyList)
	}
	var list struct {
		Packages []struct {
			Credentials []struct {
				AccountRef string `json:"account_ref"`
				CapAmount  int64  `json:"cap_amount"`
			} `json:"credentials"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(bodyList, &list); err != nil {
		t.Fatalf("đọc danh sách: %v (%s)", err, bodyList)
	}
	if len(list.Packages) != 1 {
		t.Fatalf("danh sách trả %d gói, muốn 1: %s", len(list.Packages), bodyList)
	}
	trầnList := map[string]int64{}
	for _, c := range list.Packages[0].Credentials {
		trầnList[c.AccountRef] = c.CapAmount
	}
	if len(trầnList) != len(trần) {
		t.Fatalf("danh sách trả %d mục, chi tiết trả %d: %s", len(trầnList), len(trần), bodyList)
	}
	for mục, muốn := range trần {
		if trầnList[mục] != muốn {
			t.Fatalf("mục %q: danh sách nói trần %d, chi tiết nói %d", mục, trầnList[mục], muốn)
		}
	}
}

// TestGhimCredentialSaiNhaCungCapBiTuChoi canh một mục CHẾT mà phép tra cũ
// không thấy: mã có thật, nhưng ghép với tên nhà cung cấp khác.
//
// Vì sao nó chết, đọc từ cổng cưỡng chế: candidateListed đòi KHỚP CẢ HAI, tên
// nhà cung cấp của ứng viên và mã của nó. Ứng viên mang mã
// "claude:apikey:…" luôn khai nhà cung cấp "claude", nên mục
// "codex:claude:apikey:…" không bao giờ khớp ứng viên nào. Gói đó hứa quyền
// dùng một thứ không tồn tại, và người mua chỉ biết khi mọi lượt gọi trả 403.
func TestGhimCredentialSaiNhaCungCapBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, mãAPIKey, "claude")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"codex:`+mãAPIKey+`","cap_dimension":"token","cap_amount":100,"cap_window_hours":0}]`))
	if status == 200 {
		t.Fatalf("mục ghép sai nhà cung cấp mà vẫn tạo được gói: %s", body)
	}
	var đếm int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM packages`).Scan(&đếm); err != nil {
		t.Fatalf("đếm gói: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("còn %d gói trong danh mục sau khi từ chối", đếm)
	}
}

// TestGhimCaNhaCungCapKhongCoCredentialNaoBiTuChoi: ghim cả một nhà cung cấp
// mà danh mục không có hàng nào của nhà cung cấp ấy cũng là mục chết.
func TestGhimCaNhaCungCapKhongCoCredentialNaoBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, mãAPIKey, "claude")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"gemini","cap_dimension":"token","cap_amount":100,"cap_window_hours":0}]`))
	if status == 200 {
		t.Fatalf("ghim nhà cung cấp không có credential nào mà vẫn tạo được gói: %s", body)
	}
}

// TestGanGoiVaoKeyMaMaGoiKhongTraDuocBiTuChoi canh đường gắn gói của quản trị,
// nơi PackageID trước đây đi thẳng từ thân yêu cầu vào dữ liệu.
//
// PHẠM VI, nói rõ vì em đã đo: mã BỊA bị khoá ngoại của key_packages chặn sẵn
// từ trước, nên đột biến bỏ phép tra vẫn xanh trên ca ấy — phép tra là ổ khoá
// THỨ HAI cho nó, và giá trị của nó là một câu 400 đọc được thay vì một lỗi
// khoá ngoại 500. Thứ chỉ phép tra làm được là ca dưới: gói CÓ THẬT nhưng đang
// chờ xoá. Gắn thêm dòng vào nó là dựng lại đúng thứ vừa được lệnh dọn đi, và
// không khoá ngoại nào biết điều đó.
func TestGanGoiVaoKeyMaMaGoiKhongTraDuocBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u9','nguoi','REF9',?)`,
		now); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k9','u9','hash9',X'00',X'00',?,?)`, now, now); err != nil {
		t.Fatalf("gieo key: %v", err)
	}

	status, body := call(t, app, "POST", "/keys/packages", []byte(`{
		"key_id": "k9", "package_id": "pkg-khong-co-that",
		"quota_mode": "lifetime",
		"lines": [{"dimension": "token", "total_amount": 1000}]}`))
	if status == 200 {
		t.Fatalf("gắn gói với mã không tra được mà vẫn qua: %s", body)
	}
	var đếm int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM key_packages`).Scan(&đếm); err != nil {
		t.Fatalf("đếm dòng hạn mức: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("còn %d dòng hạn mức sau khi từ chối", đếm)
	}

	// CA CHỈ PHÉP TRA BẮT ĐƯỢC: gói CÓ THẬT và ĐANG CHỜ XOÁ.
	//
	// Gói phải còn một dòng còn dùng được, nếu không MarkPurge xoá luôn hàng
	// gói và ca này lại rơi về khoá ngoại — đúng cái bẫy làm đột biến đầu của
	// em xanh oan.
	pkg, errPkg := plans.CreatePackage(app.DB, plans.Package{Name: "gói chờ xoá"})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	// Gói phải có dòng hạn mức: gắn gói có sẵn giờ dựng grant từ CHÍNH các dòng
	// của gói (plans.FromPackage), và gói không dòng nào bị từ chối 400.
	nghìn := int64(1000)
	if errW := plans.ReplaceWindows(app.DB, pkg.ID, []plans.Window{
		{Dimension: "token", TotalAmount: &nghìn}}); errW != nil {
		t.Fatalf("khai dòng gói: %v", errW)
	}
	thânGắn := func(id string) []byte {
		return []byte(`{"key_id": "k9", "package_id": "` + id + `",
			"quota_mode": "lifetime",
			"lines": [{"dimension": "token", "total_amount": 1000}]}`)
	}
	if st, bd := call(t, app, "POST", "/keys/packages", thânGắn(pkg.ID)); st != 200 {
		t.Fatalf("gắn dòng đầu vào gói còn bán: %d %s", st, bd)
	}
	if err := plans.MarkPurge(app.DB, pkg.ID, 0); err != nil {
		t.Fatalf("đánh dấu xoá gói: %v", err)
	}
	if _, errGet := plans.GetPackage(app.DB, pkg.ID); errGet != nil {
		t.Fatalf("gói phải còn tồn tại vì dòng của nó còn dùng được: %v", errGet)
	}

	statusPurge, bodyPurge := call(t, app, "POST", "/keys/packages", thânGắn(pkg.ID))
	if statusPurge == 200 {
		t.Fatalf("gắn thêm dòng vào gói đang chờ xoá mà vẫn qua: %s", bodyPurge)
	}
	if err := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE package_id = ?`, pkg.ID).Scan(&đếm); err != nil {
		t.Fatalf("đếm dòng hạn mức: %v", err)
	}
	if đếm != 1 {
		t.Fatalf("gói chờ xoá có %d dòng, muốn đúng 1 dòng đã gắn trước đó", đếm)
	}
}

// TestTaoKeyPhaiKemGoi canh luật người vận hành chốt: user không tạo được key, nên gói là
// điều kiện tiên quyết để có key. Đường quản trị cũng phải theo, nếu không nó
// là cái cửa hậu DUY NHẤT sinh ra key trắng.
//
// Trạng thái ấy đã xảy ra đủ nhiều để có tên sẵn trong mã: StateNoPackage.
func TestTaoKeyPhaiKemGoi(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u7','chu','REF7',?)`,
		now); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}

	status, body := call(t, app, "POST", "/keys", []byte(`{"user_id":"u7","name":"key trắng"}`))
	if status == 200 {
		t.Fatalf("tạo được key không kèm gói: %s", body)
	}
	var đếm int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM keys`).Scan(&đếm); err != nil {
		t.Fatalf("đếm key: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("còn %d key sau khi từ chối", đếm)
	}
}

// TestTaoKeyKemGoiLamCaHaiViecMotLan canh chiều dương, và canh cả BẤT BIẾN mới:
// một key vừa tạo phải có ít nhất một dòng hạn mức.
func TestTaoKeyKemGoiLamCaHaiViecMotLan(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u8','chu','REF8',?)`,
		now); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}

	// Sinh key cần khoá mã hoá 32 byte; newTestApp không đặt nó vì phần lớn
	// tuyến không cần.
	app.Secret = make([]byte, 32)

	status, body := call(t, app, "POST", "/keys", []byte(`{
		"user_id": "u8", "name": "key có gói",
		"attach": {"quota_mode": "lifetime",
		           "lines": [{"dimension": "token", "total_amount": 5000}]}}`))
	if status != 200 {
		t.Fatalf("tạo key kèm gói bị từ chối: %d %s", status, body)
	}
	var out struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
		Plaintext string `json:"plaintext"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc câu trả lời: %v (%s)", err, body)
	}
	if out.Key.ID == "" || out.Plaintext == "" {
		t.Fatalf("câu trả lời thiếu key hoặc chuỗi nguyên văn: %s", body)
	}
	var dòng int
	if err := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE key_id = ?`, out.Key.ID).Scan(&dòng); err != nil {
		t.Fatalf("đếm dòng hạn mức: %v", err)
	}
	if dòng != 1 {
		t.Fatalf("key mới có %d dòng hạn mức, muốn 1", dòng)
	}
	// BẤT BIẾN: không key nào không có dòng hạn mức.
	var mồCôi int
	if err := app.DB.SQL().QueryRow(`
		SELECT COUNT(*) FROM keys k
		 WHERE NOT EXISTS (SELECT 1 FROM key_packages WHERE key_id = k.id)`).Scan(&mồCôi); err != nil {
		t.Fatalf("đếm key mồ côi: %v", err)
	}
	if mồCôi != 0 {
		t.Fatalf("còn %d key không có dòng hạn mức nào", mồCôi)
	}
}

// TestCredentialBienMatSauKhiBanThiHienCanhBao là quyết định "không tự hoàn
// tiền" biến thành một phép kiểm.
//
// Phép canh lúc ghi chỉ chặn gói MỚI. Một credential bị gỡ khỏi máy chủ SAU khi
// gói đã bán thì không đường nào nói ra: mọi lượt gọi của key đã mua sẽ bị lớp
// gói từ chối, mà chỗ bán vẫn mời mua. Nên hàng gói phải mang con số ấy ra màn
// hình cho người vận hành tự quyết hoàn tiền.
func TestCredentialBienMatSauKhiBanThiHienCanhBao(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, mãAPIKey, "claude")
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"`+mụcAPIKey+`","cap_dimension":"token","cap_amount":5000,"cap_window_hours":24}]`))
	if status != 200 {
		t.Fatalf("gói hợp lệ mà bị từ chối: %d %s", status, body)
	}

	// Trước khi credential mất: không cảnh báo nào.
	if dead := đọcCredDead(t, app); len(dead) != 0 {
		t.Fatalf("credential còn sống mà đã báo mất: %v", dead)
	}

	// Credential bị gỡ khỏi máy chủ. Gói KHÔNG đổi một chữ.
	//
	// Gỡ ĐÚNG như máy thật làm: lượt quét danh mục không xoá hàng mà đặt
	// status='gone' và sources=0. Bản trước của phép kiểm này xoá hẳn hàng, nên
	// nó xanh trong khi trên máy thật cảnh báo không bao giờ bắn, vì phép tra
	// credential còn sống không nhìn trạng thái.
	if _, err := app.DB.SQL().Exec(
		`UPDATE upstream_accounts SET status = 'gone', sources = 0 WHERE id = ?`, mãAPIKey); err != nil {
		t.Fatalf("gỡ credential khỏi danh mục: %v", err)
	}

	dead := đọcCredDead(t, app)
	if len(dead) != 1 || dead[0] != mụcAPIKey {
		t.Fatalf("gói ghim một credential đã mất mà đường đọc khai %v", dead)
	}
}

func đọcCredDead(t *testing.T, app *App) []string {
	t.Helper()
	status, body := call(t, app, "GET", "/packages", nil)
	if status != 200 {
		t.Fatalf("đọc danh mục gói: %d %s", status, body)
	}
	var out struct {
		Packages []struct {
			CredDead []string `json:"cred_dead"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc câu trả lời: %v (%s)", err, body)
	}
	if len(out.Packages) != 1 {
		t.Fatalf("đọc được %d gói, muốn 1: %s", len(out.Packages), body)
	}
	return out.Packages[0].CredDead
}
