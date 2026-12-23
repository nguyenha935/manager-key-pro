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

func TestParseReadsEveryKey(t *testing.T) {
	cfg, err := Parse("db_path: /var/lib/mkp/mkp.db\nencryption_key: aabb\n" +
		"portal_listen: 127.0.0.1:9000\ncpa_config_path: /etc/cpa/config.yaml\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if want := (Config{DBPath: "/var/lib/mkp/mkp.db", EncryptionKey: "aabb",
		PortalListen: "127.0.0.1:9000", CPAConfigPath: "/etc/cpa/config.yaml"}); cfg != want {
		t.Errorf("Parse = %+v, muốn %+v", cfg, want)
	}
}

func TestParseDefaultsWhenKeysMissing(t *testing.T) {
	cfg, err := Parse("")
	if err != nil {
		t.Fatalf("Parse rỗng: %v", err)
	}
	// Hai đường dẫn để trống nghĩa là tự tìm; không được ghim một bố cục máy.
	if want := (Config{PortalListen: "127.0.0.1:8788"}); cfg != want {
		t.Errorf("mặc định = %+v, muốn %+v", cfg, want)
	}
}

// TestKhoaCuKhongConChanKhoiDong: config.yaml của các bản cài trước còn mang
// những khoá plugin chưa bao giờ đọc. Giá trị sai ở một khoá như vậy từng làm cả
// plugin không khởi động, tức mọi key của khách bị từ chối.
func TestKhoaCuKhongConChanKhoiDong(t *testing.T) {
	for _, dòng := range []string{
		"tunnel_mode: named", "tunnel_mode: Quick", "log_mode: full", "portal_path: /user",
		"registration_open: true", "require_approval: true", "min_password_len: 12", "session_ttl_days: chin",
	} {
		cfg, err := Parse(khóaThử + dòng + "\n")
		if err != nil || len(cfg.EncryptionKey) != 64 {
			t.Errorf("%q làm hỏng cấu hình: %v", dòng, err)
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
		khóaThử + "db_path: /tmp/x.db\nportal_listen: :9001\n"))
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse(base64): %v", err)
	}
	if cfg.DBPath != "/tmp/x.db" || cfg.PortalListen != ":9001" {
		t.Errorf("base64 không được giải: db=%q portal=%q", cfg.DBPath, cfg.PortalListen)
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

// TestRegistrationMetadataCoversEveryKey giữ bảng mô tả trường và struct dính
// vào nhau: một khoá mới mà panel không biết thì admin không sửa được, và một
// trường panel hiện mà plugin không đọc thì admin sửa xong không có tác dụng.
func TestRegistrationMetadataCoversEveryKey(t *testing.T) {
	declared := map[string]bool{"enabled": true, "priority": true}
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

// Biến môi trường khai trong encryption_key mà rỗng là chỗ vấp hay gặp nhất của bản cài mới: đặt
// biến ở cửa sổ dòng lệnh chứ không ở dịch vụ chạy CPA. Tên biến phải theo được tới câu báo lỗi.
func TestKhoaMaHoaTuBienMoiTruong(t *testing.T) {
	t.Setenv("MKP_THU_KHOA", "")
	cfg, err := Parse("encryption_key: env:MKP_THU_KHOA\n")
	if err != nil || cfg.EncryptionKey != "" || cfg.EncryptionKeyEnv != "MKP_THU_KHOA" {
		t.Errorf("biến rỗng: khoá %q, tên biến %q, lỗi %v", cfg.EncryptionKey, cfg.EncryptionKeyEnv, err)
	}
	t.Setenv("MKP_THU_KHOA", "gia-tri")
	if cfg, _ = Parse("encryption_key: env:MKP_THU_KHOA\n"); cfg.EncryptionKey != "gia-tri" {
		t.Errorf("biến có giá trị mà khoá = %q", cfg.EncryptionKey)
	}
}
