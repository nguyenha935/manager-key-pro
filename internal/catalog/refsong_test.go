package catalog

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ProviderRefLive tra một mục DANH SÁCH CHO PHÉP, khác RefKnown tra một mã
// credential trần. Hai hình dạng dưới đây đo được trên máy đang chạy ngày
// 2026-09-20: 26 hàng có mã tự chứa hai dấu hai chấm, 167 hàng có mã là tên
// tệp đăng nhập.
const (
	mãAPIKey = "claude:apikey:fd74e9378020"
	mãOAuth  = "codex-1566d7b8-a@gmail.com-free.json"
)

func gieoHàngDanhMục(t *testing.T, db *store.DB, id, provider string) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, provider, status, sources, first_seen, last_seen)
		VALUES (?, ?, 'active', 1, ?, ?)`, id, provider, store.Now(), store.Now()); err != nil {
		t.Fatalf("gieo hàng danh mục %s: %v", id, err)
	}
}

func TestProviderRefLiveTheoHinhDangThat(t *testing.T) {
	db := openTestDB(t)
	gieoHàngDanhMục(t, db, mãAPIKey, "claude")
	gieoHàngDanhMục(t, db, mãOAuth, "codex")

	ca := []struct {
		tên, mục string
		muốn     bool
	}{
		{"api-key, mục bốn đoạn", "claude:" + mãAPIKey, true},
		{"OAuth, mục hai đoạn", "codex:" + mãOAuth, true},
		{"cả nhà cung cấp có hàng", "claude", true},
		{"cả nhà cung cấp không có hàng", "gemini", false},
		{"mã có thật nhưng sai nhà cung cấp", "codex:" + mãAPIKey, false},
		{"mã không có thật", "claude:claude:apikey:khong-co", false},
		{"mã trần không có tên nhà cung cấp", mãOAuth, false},
		{"rỗng", "", false},
	}
	for _, c := range ca {
		t.Run(c.tên, func(t *testing.T) {
			có, err := ProviderRefLive(db, c.mục)
			if err != nil {
				t.Fatalf("ProviderRefLive(%q): %v", c.mục, err)
			}
			if có != c.muốn {
				t.Errorf("ProviderRefLive(%q) = %v, muốn %v", c.mục, có, c.muốn)
			}
		})
	}
}

// TestRefKnownKhongTraDuocMucDanhSachChoPhep là lý do ProviderRefLive tồn tại,
// viết thành phép kiểm để không ai gộp hai hàm lại.
func TestRefKnownKhongTraDuocMucDanhSachChoPhep(t *testing.T) {
	db := openTestDB(t)
	gieoHàngDanhMục(t, db, mãAPIKey, "claude")
	gieoHàngDanhMục(t, db, mãOAuth, "codex")

	for _, mục := range []string{"claude:" + mãAPIKey, "codex:" + mãOAuth, "claude"} {
		có, err := RefKnown(db, mục)
		if err != nil {
			t.Fatalf("RefKnown(%q): %v", mục, err)
		}
		if có {
			t.Errorf("RefKnown(%q) = true: nếu nó tra được rồi thì ProviderRefLive là mã dư", mục)
		}
	}
	// Và RefKnown vẫn phải tra được thứ nó sinh ra để tra: mã trần.
	for _, mã := range []string{mãAPIKey, mãOAuth} {
		có, err := RefKnown(db, mã)
		if err != nil {
			t.Fatalf("RefKnown(%q): %v", mã, err)
		}
		if !có {
			t.Errorf("RefKnown(%q) = false: mã trần phải tra được", mã)
		}
	}
}

// TestCredentialDaGoKhongConSong canh định nghĩa duy nhất của "đang có trên
// CPA". Lượt quét danh mục không xoá hàng mà đặt status='gone', và bản trước
// ba phép tra dưới đây không nhìn trạng thái, nên gán, ghim hay bán gói với
// một credential đã gỡ vẫn qua.
func TestCredentialDaGoKhongConSong(t *testing.T) {
	db := openTestDB(t)
	gieoHàngDanhMục(t, db, mãAPIKey, "claude")
	gieoHàngDanhMục(t, db, mãOAuth, "codex")
	if _, err := db.SQL().Exec(
		`UPDATE upstream_accounts SET status = ?, sources = 0 WHERE provider = 'codex'`, StatusGone); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		tên  string
		hàm  func() (bool, error)
		muốn bool
	}{
		{"RefKnown credential còn", func() (bool, error) { return RefKnown(db, mãAPIKey) }, true},
		{"RefKnown credential đã gỡ", func() (bool, error) { return RefKnown(db, mãOAuth) }, false},
		{"ProviderRefLive credential đã gỡ", func() (bool, error) { return ProviderRefLive(db, "codex:"+mãOAuth) }, false},
		{"ProviderRefLive nhà cung cấp chỉ còn hàng đã gỡ", func() (bool, error) { return ProviderRefLive(db, "codex") }, false},
		{"ProviderRefLive nhà cung cấp còn", func() (bool, error) { return ProviderRefLive(db, "claude") }, true},
	} {
		có, err := c.hàm()
		if err != nil {
			t.Fatalf("%s: %v", c.tên, err)
		}
		if có != c.muốn {
			t.Errorf("%s = %v, muốn %v", c.tên, có, c.muốn)
		}
	}
}

// TestOwnedByCuaKhoiOpenAICompatVeDungTenNhaCungCap canh cột nhà cung cấp của
// bảng giá: máy chủ báo owned_by là tên khối trong config ("HermesgGate"), còn
// hệ số và dòng chốt gọi nó là "openai-compatible-hermesggate".
func TestOwnedByCuaKhoiOpenAICompatVeDungTenNhaCungCap(t *testing.T) {
	known := map[string]bool{"openai-compatible-hermesggate": true, "claude": true}
	if got := ownedByToProvider("HermesgGate", known); got != "openai-compatible-hermesggate" {
		t.Errorf("HermesgGate → %q, muốn openai-compatible-hermesggate", got)
	}
	if got := ownedByToProvider("anthropic", known); got != "claude" {
		t.Errorf("anthropic → %q, muốn claude", got)
	}
	// Không có khối nào mang tên ấy thì giữ nguyên owned_by, không bịa tên.
	if got := ownedByToProvider("model-router", known); got != "model-router" {
		t.Errorf("model-router → %q, muốn giữ nguyên", got)
	}
}
