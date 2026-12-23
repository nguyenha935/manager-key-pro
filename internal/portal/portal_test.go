package portal

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// testSecret là khoá AES-256 của các phép kiểm. Đúng 32 byte, vì crypto từ
// chối mọi độ dài khác.
var testSecret = []byte("0123456789abcdef0123456789abcdef")

// harness là một cổng người dùng đang chạy trên một tệp dữ liệu tạm.
//
// Cổng dựng qua httptest chứ không qua StartWith: phép kiểm không cần một
// listener thật, và tránh luôn biến gói `current` mà StartWith ghi vào, thứ sẽ
// biến các phép kiểm chạy song song thành một cuộc giành nhau.
type harness struct {
	t      *testing.T
	db     *store.DB
	server *Server
	url    string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})
	s := &Server{db: db, secret: testSecret, startedAt: store.Now()}
	s.mux = s.routes()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	s.addr = strings.TrimPrefix(ts.URL, "http://")
	return &harness{t: t, db: db, server: s, url: ts.URL}
}

// client là một trình duyệt riêng, có hũ cookie riêng. Hai người dùng khác
// nhau phải là hai client khác nhau, nếu không thì phép kiểm cách ly chỉ đang
// kiểm chính nó.
func (h *harness) client() *http.Client {
	h.t.Helper()
	jar, errJar := cookiejar.New(nil)
	if errJar != nil {
		h.t.Fatalf("dựng hũ cookie: %v", errJar)
	}
	return &http.Client{Jar: jar}
}

func (h *harness) set(key, value string) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
		h.t.Fatalf("ghi cài đặt %s: %v", key, err)
	}
}

// call gửi một yêu cầu và trả về mã trạng thái cùng thân đã giải mã.
func (h *harness) call(c *http.Client, method, path string, body any,
	headers map[string]string) (int, map[string]any) {
	h.t.Helper()
	status, raw := h.callRaw(c, method, path, body, headers)
	out := map[string]any{}
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) > 0 && bytes.HasPrefix(trimmed, []byte("{")) {
		if err := json.Unmarshal(trimmed, &out); err != nil {
			h.t.Fatalf("đọc JSON của %s %s: %v (%s)", method, path, err, raw)
		}
	}
	return status, out
}

// callRaw trả THÂN THÔ, không qua bộ đọc JSON.
//
// Cần cho phép kiểm chống rò dữ liệu: một chuỗi bị rò nằm được ở bất kỳ đâu
// trong thân, kể cả trong một trường mà bộ đọc bỏ qua hoặc một trường lồng sâu
// mà phép kiểm không nghĩ tới. Soi nguyên văn là phép duy nhất không có góc
// mù.
func (h *harness) callRaw(c *http.Client, method, path string, body any,
	headers map[string]string) (int, string) {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, errMarshal := json.Marshal(body)
		if errMarshal != nil {
			h.t.Fatalf("đóng gói thân yêu cầu: %v", errMarshal)
		}
		reader = bytes.NewReader(raw)
	}
	req, errReq := http.NewRequest(method, h.url+path, reader)
	if errReq != nil {
		h.t.Fatalf("dựng yêu cầu %s %s: %v", method, path, errReq)
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, errDo := c.Do(req)
	if errDo != nil {
		h.t.Fatalf("gọi %s %s: %v", method, path, errDo)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			h.t.Errorf("đóng thân trả lời: %v", err)
		}
	}()
	raw, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		h.t.Fatalf("đọc thân trả lời: %v", errRead)
	}
	return resp.StatusCode, string(raw)
}

// register tạo một tài khoản qua chính tuyến công khai, và trả về client đã
// mang cookie phiên.
func (h *harness) register(username, password string) *http.Client {
	h.t.Helper()
	c := h.client()
	status, body := h.call(c, "POST", "/auth/register",
		map[string]string{"username": username, "password": password}, nil)
	if status != http.StatusOK {
		h.t.Fatalf("đăng ký %s trả %d: %v", username, status, body)
	}
	return c
}

// makeKey gắn một key vào một tài khoản, đi thẳng qua gói keys vì đường mua
// gói cần một danh mục mà phép kiểm này không quan tâm tới.
func (h *harness) makeKey(userID, name string) keys.Key {
	h.t.Helper()
	key, _, errCreate := keys.Create(h.db, testSecret, keys.CreateInput{
		ID: newKeyID(), UserID: userID, Name: name, ExpiresAt: keys.NeverExpires,
	})
	if errCreate != nil {
		h.t.Fatalf("tạo key cho %s: %v", userID, errCreate)
	}
	return key
}

// makePackage bày một gói lên quầy, kèm đúng một dòng hạn mức token trọn đời.
func (h *harness) makePackage(name string, price int64) plans.Package {
	h.t.Helper()
	pkg, errCreate := plans.CreatePackage(h.db, plans.Package{
		ID: newID("pkg"), Name: name, PriceCredit: price, Visible: true,
	})
	if errCreate != nil {
		h.t.Fatalf("tạo gói %s: %v", name, errCreate)
	}
	total := int64(100000)
	if errWindows := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{{
		PackageID: pkg.ID, Dimension: plans.DimensionToken, TotalAmount: &total,
	}}); errWindows != nil {
		h.t.Fatalf("khai dòng hạn mức cho %s: %v", name, errWindows)
	}
	return pkg
}

func (h *harness) userID(c *http.Client) string {
	h.t.Helper()
	status, body := h.call(c, "GET", "/me", nil, nil)
	if status != http.StatusOK {
		h.t.Fatalf("đọc hồ sơ trả %d: %v", status, body)
	}
	user, ok := body["user"].(map[string]any)
	if !ok {
		h.t.Fatalf("hồ sơ không có khối user: %v", body)
	}
	return user["id"].(string)
}

// ------------------------------------------------------------------- kiểm

func TestMocSongTraHaiTramVaTatCongLaLuaChonHopLe(t *testing.T) {
	h := newHarness(t)
	status, body := h.call(h.client(), "GET", "/health", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("mốc sống trả %d, muốn 200; quy trình triển khai chờ đúng con số này", status)
	}
	if body["status"] != "ok" {
		t.Fatalf("mốc sống báo trạng thái %v, muốn ok", body["status"])
	}

	s, errStart := Start(nil, "")
	if errStart != nil {
		t.Fatalf("địa chỉ rỗng phải là tắt cổng, không phải lỗi: %v", errStart)
	}
	if s != nil {
		t.Fatal("địa chỉ rỗng mà vẫn dựng cổng")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("đóng cổng đã tắt: %v", err)
	}
	if s.Addr() != "" {
		t.Fatalf("cổng đã tắt trả địa chỉ %q", s.Addr())
	}
}

func TestCongThatMoDuocVaDongDuoc(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	}()
	// Cổng 0 để hệ tự chọn số cổng còn trống.
	s, errStart := StartWith(db, Config{Listen: "127.0.0.1:0", Secret: testSecret})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	if s.Addr() == "" {
		t.Fatal("cổng đang chạy mà không nói được địa chỉ")
	}
	if Current() != s {
		t.Fatal("cổng đang chạy mà Current không thấy nó, tuyến quản trị sẽ báo cổng tắt")
	}
	resp, errGet := http.Get("http://" + s.Addr() + "/health")
	if errGet != nil {
		t.Fatalf("gọi mốc sống: %v", errGet)
	}
	if err := resp.Body.Close(); err != nil {
		t.Errorf("đóng thân trả lời: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mốc sống trả %d, muốn 200", resp.StatusCode)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("đóng cổng: %v", err)
	}
	if Current() != nil {
		t.Fatal("cổng đã đóng mà Current vẫn giữ con trỏ cũ")
	}
}

func TestTienToDuongDanRutGon(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""}, {"/", ""}, {"user", "/user"}, {"/user/", "/user"}, {"/a/b/", "/a/b"},
	} {
		if got := MountPath(c.in); got != c.want {
			t.Fatalf("MountPath(%q) = %q, muốn %q", c.in, got, c.want)
		}
	}
}

func TestTrangTraLoiDuoiCaHaiDangDuongDan(t *testing.T) {
	h := newHarness(t)
	h.set(settingPortalPath, "/user")
	// Cùng một tuyến phải tới được cả khi proxy giữ nguyên tiền tố lẫn khi nó
	// đã cắt đi: thiếu một trong hai thì trang tải được mà mọi lời gọi 404.
	for _, path := range []string{"/health", "/user/health"} {
		if status, _ := h.call(h.client(), "GET", path, nil, nil); status != http.StatusOK {
			t.Fatalf("GET %s trả %d, muốn 200", path, status)
		}
	}
	if status, _ := h.call(h.client(), "GET", "/user/", nil, nil); status != http.StatusOK {
		t.Fatalf("trang ở /user/ trả %d, muốn 200", status)
	}
}

func TestDangKyRoiDangNhapDiHetMotVong(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")

	c := h.register("nguoidung", "matkhaurat-dai")
	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Fatalf("vừa đăng ký xong mà /me trả %d", status)
	}

	if status, _ := h.call(c, "POST", "/auth/logout", nil, nil); status != http.StatusOK {
		t.Fatalf("đăng xuất trả %d", status)
	}
	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("sau khi đăng xuất /me trả %d, muốn 401", status)
	}

	status, body := h.call(c, "POST", "/auth/login",
		map[string]string{"username": "nguoidung", "password": "matkhaurat-dai"}, nil)
	if status != http.StatusOK {
		t.Fatalf("đăng nhập lại trả %d: %v", status, body)
	}
	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Fatalf("đăng nhập lại xong mà /me trả %d", status)
	}

	// Mật khẩu sai không được đi qua, và cũng không được nói cho người dò biết
	// tên đăng nhập nào có thật.
	wrong, _ := h.call(h.client(), "POST", "/auth/login",
		map[string]string{"username": "nguoidung", "password": "sai"}, nil)
	missing, _ := h.call(h.client(), "POST", "/auth/login",
		map[string]string{"username": "khongcoai", "password": "sai"}, nil)
	if wrong != http.StatusUnauthorized || missing != http.StatusUnauthorized {
		t.Fatalf("mật khẩu sai trả %d, tên không có trả %d, cả hai phải là 401", wrong, missing)
	}
}

func TestTatDangKyCoHieuLucNgayKhongCanKhoiDongLai(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	h.register("nguoithu1", "matkhaurat-dai")

	// Người vận hành đóng cửa đăng ký. Cổng vẫn đang chạy, không khởi động lại.
	h.set(settingRegistrationOpen, "0")

	status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "nguoithu2", "password": "matkhaurat-dai"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("đăng ký sau khi đóng cửa trả %d, muốn 403; cờ phải đọc ở mỗi request", status)
	}

	// Và mở lại cũng phải có hiệu lực ngay.
	h.set(settingRegistrationOpen, "1")
	if status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "nguoithu2", "password": "matkhaurat-dai"}, nil); status != http.StatusOK {
		t.Fatalf("mở lại cửa đăng ký mà vẫn trả %d", status)
	}
}

func TestCanDuyetThiChuaDuocVaoTrang(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	h.set(settingRequireApproval, "1")

	c := h.client()
	status, body := h.call(c, "POST", "/auth/register",
		map[string]string{"username": "chocho", "password": "matkhaurat-dai"}, nil)
	if status != http.StatusOK || body["status"] != account.StatusPending {
		t.Fatalf("đăng ký khi cần duyệt trả %d %v, muốn 200 kèm trạng thái chờ", status, body)
	}
	// Không có phiên nào được phát: phát rồi chặn ở mọi tuyến là hai lần nói
	// không với cùng một người.
	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("tài khoản chờ duyệt lại có phiên: /me trả %d", status)
	}
}

func TestMatKhauNganBiTuChoi(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	h.set(settingMinPasswordLen, "12")
	status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "nguoidung", "password": "ngan"}, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("mật khẩu ngắn hơn trần cấu hình trả %d, muốn 400", status)
	}
}

func TestDoiMatKhauDuoiMoiPhienCuKhoiHeThong(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	first := h.register("nguoidung", "matkhaurat-dai")

	second := h.client()
	if status, _ := h.call(second, "POST", "/auth/login",
		map[string]string{"username": "nguoidung", "password": "matkhaurat-dai"}, nil); status != http.StatusOK {
		t.Fatal("thiết bị thứ hai không đăng nhập được")
	}

	if status, body := h.call(first, "POST", "/me/set-password", map[string]string{
		"current_password": "matkhaurat-dai", "new_password": "matkhaumoi-dai",
	}, nil); status != http.StatusOK {
		t.Fatalf("đổi mật khẩu trả %d: %v", status, body)
	}
	// Thiết bị vừa đổi được cấp phiên mới ngay, thiết bị kia thì không.
	if status, _ := h.call(first, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Fatalf("thiết bị vừa đổi mật khẩu bị đá ra: /me trả %d", status)
	}
	if status, _ := h.call(second, "GET", "/me", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("phiên cũ vẫn sống sau khi đổi mật khẩu: /me trả %d", status)
	}
}

func TestLoLaiKeyChiChoChuCuaNo(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("chukey", "matkhaurat-dai")
	key := h.makeKey(h.userID(c), "key thử")

	status, body := h.call(c, "POST", "/me/keys/reveal", map[string]string{"id": key.ID}, nil)
	if status != http.StatusOK {
		t.Fatalf("chủ key lộ lại key của mình trả %d: %v", status, body)
	}
	plaintext, _ := body["plaintext"].(string)
	if !strings.HasPrefix(plaintext, "sk-") {
		t.Fatalf("chuỗi lộ lại không đúng dạng: %q", plaintext)
	}
	// Danh sách key KHÔNG được mang chuỗi nguyên văn, ở bất kỳ dạng nào.
	_, list := h.call(c, "GET", "/me/keys", nil, nil)
	raw, errMarshal := json.Marshal(list)
	if errMarshal != nil {
		t.Fatalf("đóng gói danh sách key: %v", errMarshal)
	}
	if bytes.Contains(raw, []byte(plaintext)) {
		t.Fatal("danh sách key mang cả chuỗi nguyên văn")
	}
}

// TestTrangNhungBangDichChuKhongVietLaiBangThuHai canh chỗ dành sẵn trong tệp
// trang được thay thật. Bỏ sót phép thay thì trang chạy nhưng mọi mã lỗi hiện
// ra dưới dạng chuỗi tiếng Anh thô, đúng kiểu hỏng của bản trước.
func TestTrangNhungBangDichChuKhongVietLaiBangThuHai(t *testing.T) {
	h := newHarness(t)
	h.set(settingPortalPath, "/user")
	h.set(settingTelegramBotUsername, "bot_cua_toi")

	resp, errGet := http.Get(h.url + "/user/")
	if errGet != nil {
		t.Fatalf("mở trang: %v", errGet)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("đóng thân trả lời: %v", err)
		}
	}()
	raw, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		t.Fatalf("đọc trang: %v", errRead)
	}
	page := string(raw)

	for _, placeholder := range []string{errCodesPlaceholder, basePlaceholder,
		sharedPlaceholder, sharedCSSPlaceholder} {
		if strings.Contains(page, placeholder) {
			t.Errorf("trang còn nguyên chỗ dành sẵn %s", placeholder)
		}
	}
	// Một mã lỗi bất kỳ của gói outcome phải có mặt trong bảng đã nhúng, và
	// bảng đó phải nằm ở vế phải một phép gán chứ không dính vào biểu thức
	// bên cạnh: một lần thay thế đặt sai chỗ cho ra JavaScript không chạy nổi,
	// và khi đó cả trang trắng chứ không chỉ hỏng mấy cái nhãn.
	// KHỐI CSS DÙNG CHUNG phải nằm trong trang. Một phép thay hụt không làm
	// trang lỗi cú pháp và không làm trang trắng - nó chỉ lấy đi toàn bộ giao
	// diện, nên không phép kiểm nào khác thấy được.
	if !strings.Contains(page, ".masthead h1{") || !strings.Contains(page, "--bg-primary:") {
		t.Error("khối CSS dùng chung không được nhúng vào trang")
	}
	// Và luật riêng của trang phải đứng SAU khối chung, nếu không nó không đè
	// được luật cùng bậc: .shell của trang này hẹp hơn bản chung.
	if chung, rieng := strings.Index(page, ".masthead h1{"), strings.LastIndex(page, ".shell{max-width:1040px}"); rieng < chung {
		t.Errorf("luật riêng của trang đứng TRƯỚC khối chung (%d < %d)", rieng, chung)
	}
	if !strings.Contains(page, `ERR_LABELS = {"`) {
		t.Error("bảng dịch không được gán thành một đối tượng hợp lệ")
	}
	if !strings.Contains(page, string(outcome.CodeQuotaExhausted)) {
		t.Error("bảng dịch mã lỗi không được nhúng vào trang")
	}
	if !strings.Contains(page, `const BASE = "/user"`) {
		t.Error("trang không biết tiền tố đường dẫn của chính nó")
	}
	// Đăng nhập Telegram là MỘT nút mở app, không còn Login Widget (người vận hành chốt
	// 2026-10-04): đặt tên bot rồi mà trang vẫn không được nạp script widget.
	if strings.Contains(page, "telegram-widget") || strings.Contains(page, "data-telegram-login") {
		t.Error("trang còn nạp Telegram Login Widget")
	}

	// Đường dẫn API gõ sai phải là 404 chứ không phải trang HTML.
	status, _ := h.call(h.client(), "GET", "/me/khong-co-tuyen-nay", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("đường dẫn lạ trả %d, muốn 404", status)
	}
}
