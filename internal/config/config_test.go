package config

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

// khóaThử là một khoá hex hợp lệ để các phép kiểm KHÔNG nói về khoá vẫn qua
// được phép canh "thiếu encryption_key thì từ chối khởi động".
const khóaThử = "encryption_key: \"abababababababababababababababababababababababababababababababab\"\n"

// fullYAML liệt kê ĐỦ mọi khoá mà plugin đọc. Nó đứng đây làm bản hợp đồng với
// config.yaml đang chạy trên máy thật: đổi tên một khoá là test này đỏ.
const fullYAML = `
enabled: true
priority: 7
db_path: /var/lib/mkp/mkp.db
encryption_key: aabb
log_mode: full
portal_listen: 127.0.0.1:9000
portal_base_url: https://legacy.example.com
portal_public_url: https://api.example.com
portal_path: /cong/
tunnel_mode: named
tunnel_binary: /usr/local/bin/cloudflared
telegram_bot_token: bot-token
telegram_webhook_secret: hook-secret
registration_open: true
require_approval: true
min_password_len: 12
login_lock_after: 3
session_ttl_days: 30
cpa_config_path: /etc/cpa/config.yaml
`

func TestParseReadsEveryKey(t *testing.T) {
	cfg, err := Parse(fullYAML)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"enabled", cfg.Enabled, true},
		{"priority", cfg.Priority, 7},
		{"db_path", cfg.DBPath, "/var/lib/mkp/mkp.db"},
		{"encryption_key", cfg.EncryptionKey, "aabb"},
		{"log_mode", cfg.LogMode, "full"},
		{"portal_listen", cfg.PortalListen, "127.0.0.1:9000"},
		{"portal_base_url", cfg.PortalBaseURL, "https://legacy.example.com"},
		{"portal_public_url", cfg.PortalPublicURL, "https://api.example.com"},
		// Dấu gạch chéo cuối bị cắt: đường dẫn được chuẩn hoá, không bị bỏ qua.
		{"portal_path", cfg.PortalPath, "/cong"},
		{"tunnel_mode", cfg.TunnelMode, TunnelNamed},
		{"tunnel_binary", cfg.TunnelBinary, "/usr/local/bin/cloudflared"},
		{"telegram_bot_token", cfg.TelegramBotToken, "bot-token"},
		{"telegram_webhook_secret", cfg.TelegramWebhookSecret, "hook-secret"},
		{"registration_open", cfg.RegistrationOpen, true},
		{"require_approval", cfg.RequireApproval, true},
		{"min_password_len", cfg.MinPasswordLen, 12},
		{"login_lock_after", cfg.LoginLockAfter, 3},
		{"session_ttl_days", cfg.SessionTTLDays, 30},
		{"cpa_config_path", cfg.CPAConfigPath, "/etc/cpa/config.yaml"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestParseDefaultsWhenKeysMissing(t *testing.T) {
	cfg, err := Parse(khóaThử)
	if err != nil {
		t.Fatalf("Parse(chỉ có khoá): %v", err)
	}
	checks := []struct {
		name string
		got  string
		want string
	}{
		// Hai đường dẫn để trống nghĩa là tự tìm; không được ghim một bố cục máy.
		{"db_path", cfg.DBPath, ""},
		{"log_mode", cfg.LogMode, "standard"},
		{"portal_listen", cfg.PortalListen, "127.0.0.1:8788"},
		{"portal_path", cfg.PortalPath, "/user"},
		{"tunnel_mode", cfg.TunnelMode, TunnelOff},
		{"tunnel_binary", cfg.TunnelBinary, "cloudflared"},
		{"cpa_config_path", cfg.CPAConfigPath, ""},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("mặc định %s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

// TestThieuKhoaMaHoaKhongHoiSinhKhoaDuPhong canh ĐÚNG bất biến bảo mật.
//
// Bản trước rơi về một khoá 64 hex ghi cứng trong internal/config/config.go, và
// bản chạy thật dùng đúng giá trị ấy - tức khoá bọc mọi key khách nằm trong kho
// mã. Test cũ còn GHIM sự tồn tại của khoá đó thành hợp đồng.
//
// Điều phải canh là "thiếu khoá thì khoá RỖNG", không phải "thiếu khoá thì từ
// chối khởi động". Phép từ chối ấy đã bỏ: Parse trả lỗi làm Register thất bại
// và mọi lượt gọi của khách nhận 503, trong khi một khoá SAI chỉ làm hỏng hai
// tuyến - hậu quả lớn hơn giáng lên cái sai dễ mắc hơn. Khoá không dùng được
// nay đi ra /health thành secret_fault.
func TestThieuKhoaMaHoaKhongHoiSinhKhoaDuPhong(t *testing.T) {
	for tên, raw := range map[string]string{
		"cấu hình rỗng":          "",
		"khoá toàn khoảng trắng": "encryption_key: \"   \"\n",
	} {
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("%s: Parse trả lỗi, nay phải chịu đựng: %v", tên, err)
		}
		if strings.TrimSpace(cfg.EncryptionKey) != "" {
			t.Errorf("%s: khoá đọc ra dài %d ký tự, phải RỖNG -"+
				" một giá trị dự phòng đã sống lại", tên, len(cfg.EncryptionKey))
		}
	}
	hợpLệ := "encryption_key: \"" + strings.Repeat("ab", 32) + "\"\n"
	cfg, err := Parse(hợpLệ)
	if err != nil {
		t.Fatalf("cấu hình có khoá hợp lệ vẫn lỗi: %v", err)
	}
	if len(cfg.EncryptionKey) != 64 {
		t.Errorf("khoá đọc vào dài %d, want 64", len(cfg.EncryptionKey))
	}
}

func TestParseEncryptionKeyFromEnv(t *testing.T) {
	t.Setenv("MKP_TEST_KEY", "deadbeef")
	cfg, err := Parse("encryption_key: env:MKP_TEST_KEY\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.EncryptionKey != "deadbeef" {
		t.Errorf("encryption_key = %q, want giá trị của MKP_TEST_KEY", cfg.EncryptionKey)
	}
}

func TestParseEncryptionKeyEnvEmptyDeLaiKhoaRong(t *testing.T) {
	// Biến rỗng đi cùng đường với khoá thiếu: khoá RỖNG, không lỗi, và tuyệt
	// đối không rơi về một giá trị nào. Chuỗi "env:TÊN" cũng không được giữ lại
	// làm khoá - nó sẽ bị đọc như một khoá thô và cho ra một thông điệp lỗi nói
	// sai chỗ.
	t.Setenv("MKP_TEST_KEY_EMPTY", "")
	cfg, err := Parse("encryption_key: env:MKP_TEST_KEY_EMPTY\n")
	if err != nil {
		t.Fatalf("Parse trả lỗi, nay phải chịu đựng: %v", err)
	}
	if cfg.EncryptionKey != "" {
		t.Errorf("khoá đọc ra %d ký tự, phải RỖNG", len(cfg.EncryptionKey))
	}
}

func TestParseBrokenYAMLFails(t *testing.T) {
	if _, err := Parse("db_path: [chua dong ngoac\n  con: :\n"); err == nil {
		t.Fatal("YAML hỏng lại được chấp nhận")
	}
}

func TestParseAcceptsBase64(t *testing.T) {
	// CPA gửi YAML đã mã hoá base64; đó là đường duy nhất bản chạy thật đi qua.
	raw := base64.StdEncoding.EncodeToString([]byte(
		khóaThử + "db_path: /tmp/x.db\nlog_mode: error_only\n"))
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse(base64): %v", err)
	}
	if cfg.DBPath != "/tmp/x.db" || cfg.LogMode != "error_only" {
		t.Errorf("base64 không được giải: db=%q log=%q", cfg.DBPath, cfg.LogMode)
	}
}

// TestParseErrorNeverCarriesConfigContent: lỗi của Parse được bên gọi log ra
// journal systemd, mà journal nằm trên đĩa. Một khối cấu hình có encryption_key
// ở đầu mà lọt vào chuỗi lỗi là rò khoá giải mã mọi key khách hàng.
func TestParseErrorNeverCarriesConfigContent(t *testing.T) {
	const secret = "SUPERSECRETKEYVALUE"
	_, err := Parse("encryption_key: " + secret + "\ndb_path: [chua dong ngoac\n  con: :\n")
	if err == nil {
		t.Fatal("YAML hỏng lại được chấp nhận")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("lỗi mang nội dung cấu hình: %v", err)
	}
}

func TestParseTunnelModeNamedRequiresPublicURL(t *testing.T) {
	// Trước khi có kiểm tra này, named mà không có URL rơi về địa chỉ listener,
	// tức http://localhost:8788/user — một link trông như đã cấu hình, nằm trong
	// mọi link giới thiệu plugin gửi đi, và không ai vào được.
	_, err := Parse(khóaThử + "tunnel_mode: named\n")
	if err == nil {
		t.Fatal("tunnel_mode: named không có portal_public_url lại được chấp nhận")
	}
	for _, want := range []string{"tunnel_mode", "named", "portal_public_url"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lỗi %q không nhắc tới %q", err, want)
		}
	}
	// Khoảng trắng không phải cấu hình.
	if _, errBlank := Parse(khóaThử + "tunnel_mode: named\nportal_public_url: \"   \"\n"); errBlank == nil {
		t.Error("portal_public_url toàn khoảng trắng lại được chấp nhận cho tunnel_mode: named")
	}
	// portal_base_url là tên cũ của cùng trường, cấu hình cũ vẫn mang nó nên nó
	// cũng thoả yêu cầu.
	if _, errLegacy := Parse(khóaThử + "tunnel_mode: named\nportal_base_url: https://legacy.example.com\n"); errLegacy != nil {
		t.Errorf("named chỉ có portal_base_url lại bị từ chối: %v", errLegacy)
	}
}

func TestParseTunnelModeOffAndQuickNeedNoURL(t *testing.T) {
	// Hai mode này phải dùng được khi chưa có URL nào: đó chính là điểm để một
	// bản cài mới chạy được trước khi ai đó có tên miền.
	for _, mode := range []string{TunnelOff, TunnelQuick, ""} {
		cfg, err := Parse(khóaThử + "tunnel_mode: " + mode + "\n")
		if err != nil {
			t.Fatalf("tunnel_mode %q bị từ chối: %v", mode, err)
		}
		want := mode
		if want == "" {
			want = TunnelOff
		}
		if cfg.TunnelMode != want {
			t.Errorf("tunnel_mode %q thành %q, want %q", mode, cfg.TunnelMode, want)
		}
	}
}

func TestParseTunnelModeUnknownRejected(t *testing.T) {
	if _, err := Parse(khóaThử + "tunnel_mode: cloudflare\n"); err == nil {
		t.Fatal("tunnel_mode lạ lại được chấp nhận")
	}
}

func TestParseNamedValidationAppliesToBase64(t *testing.T) {
	raw := base64.StdEncoding.EncodeToString([]byte("tunnel_mode: named\n"))
	if _, err := Parse(raw); err == nil {
		t.Fatal("cấu hình base64 với named và không URL lại được chấp nhận")
	}
}

func TestNormalizePortalPath(t *testing.T) {
	cases := map[string]string{
		"":          "/user",
		"   ":       "/user",
		"user":      "/user",
		"/user/":    "/user",
		"/":         "/",
		"/a/b///":   "/a/b",
		" /portal ": "/portal",
	}
	for in, want := range cases {
		if got := normalizePortalPath(in); got != want {
			t.Errorf("normalizePortalPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRegistrationMetadataCoversEveryKey giữ bảng mô tả trường và struct dính
// vào nhau: một khoá mới mà panel không biết thì admin không sửa được, và một
// trường panel hiện mà plugin không đọc thì admin sửa xong không có tác dụng.
func TestRegistrationMetadataCoversEveryKey(t *testing.T) {
	declared := map[string]bool{}
	typ := reflect.TypeOf(Config{})
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}
		declared[strings.Split(tag, ",")[0]] = true
	}

	meta := RegistrationMetadata()
	fields, ok := meta["ConfigFields"].([]map[string]any)
	if !ok {
		t.Fatal("ConfigFields không phải []map[string]any")
	}
	described := map[string]bool{}
	for _, f := range fields {
		name, _ := f["Name"].(string)
		if name == "" {
			t.Errorf("một ConfigField không có Name: %v", f)
			continue
		}
		if described[name] {
			t.Errorf("ConfigField %q khai hai lần", name)
		}
		described[name] = true
		if !declared[name] {
			t.Errorf("panel hiện %q nhưng Config không có khoá đó", name)
		}
	}
	for name := range declared {
		if !described[name] {
			t.Errorf("Config đọc %q nhưng panel không mô tả nó", name)
		}
	}
}
