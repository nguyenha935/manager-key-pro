package keys

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func newDB(t *testing.T) (*store.DB, string) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})
	user, err := account.Create(db, account.CreateUserInput{
		Username: "chu-key", PasswordHash: "x", Role: "user", Status: "active",
	})
	if err != nil {
		t.Fatalf("tạo người dùng: %v", err)
	}
	return db, user.ID
}

// TestChuoiKeyKhongBaoGioNamNguyenVanTrongBang canh luật lưu trữ.
//
// Bảng giữ BĂM để tra và BẢN MÃ để lộ lại. Ai đọc được bảng mà không có khoá
// giải mã thì không gọi được gì.
func TestChuoiKeyKhongBaoGioNamNguyenVanTrongBang(t *testing.T) {
	db, userID := newDB(t)
	key, plaintext, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID})
	if err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	if plaintext == "" {
		t.Fatal("không trả về chuỗi nguyên văn")
	}

	var hash string
	var cipher []byte
	if err := db.SQL().QueryRow(
		`SELECT key_hash, key_cipher FROM keys WHERE id = ?`, key.ID).
		Scan(&hash, &cipher); err != nil {
		t.Fatalf("đọc hàng key: %v", err)
	}
	if hash == plaintext {
		t.Fatal("cột băm lại chứa đúng chuỗi nguyên văn")
	}
	if strings.Contains(string(cipher), plaintext) {
		t.Fatal("bản mã chứa chuỗi nguyên văn")
	}
	if hash != crypto.HashKey(plaintext) {
		t.Fatal("băm lưu trong bảng không khớp băm của chuỗi")
	}
}

func TestTraKeyTheoBamVaLoLaiDungChuoiCu(t *testing.T) {
	db, userID := newDB(t)
	_, plaintext, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID})
	if err != nil {
		t.Fatalf("sinh key: %v", err)
	}

	found, err := ByHash(db, crypto.HashKey(plaintext))
	if err != nil {
		t.Fatalf("tra theo băm: %v", err)
	}
	if found.ID != "k1" {
		t.Fatalf("tra ra key %q, muốn k1", found.ID)
	}

	revealed, err := Reveal(db, secret, "k1")
	if err != nil {
		t.Fatalf("lộ lại key: %v", err)
	}
	if revealed != plaintext {
		t.Fatal("chuỗi lộ lại khác chuỗi lúc sinh")
	}
}

func TestKhoaSaiThiKhongGiaiDuoc(t *testing.T) {
	db, userID := newDB(t)
	if _, _, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID}); err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	other := []byte("ffffffffffffffffffffffffffffffff")
	if _, err := Reveal(db, other, "k1"); err == nil {
		t.Fatal("khoá sai mà vẫn giải mã được")
	}
}

// TestKhongHetHanLaMotGiaTriRieng canh quy ước -1.
//
// Trước đây 0 vừa có nghĩa "không đặt hạn" vừa có nghĩa "hết hạn từ mốc Unix",
// nên một hàng thiếu giá trị bị đọc thành hết hạn.
func TestKhongHetHanLaMotGiaTriRieng(t *testing.T) {
	db, userID := newDB(t)
	key, _, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID})
	if err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	if key.ExpiresAt != NeverExpires {
		t.Fatalf("mốc hết hạn mặc định = %d, muốn %d", key.ExpiresAt, NeverExpires)
	}
	if key.Expired(store.Now()) {
		t.Fatal("key không hết hạn lại bị coi là đã hết hạn")
	}

	past := store.Now() - 1000
	if err := Update(db, "k1", CreateInput{ExpiresAt: past}); err != nil {
		t.Fatalf("đặt mốc hết hạn: %v", err)
	}
	again, err := ByID(db, "k1")
	if err != nil {
		t.Fatalf("đọc lại key: %v", err)
	}
	if !again.Expired(store.Now()) {
		t.Fatal("key quá hạn mà không bị coi là hết hạn")
	}
}

func TestDanhSachLuuDuoiDangJSONVaDocLaiDungThuTu(t *testing.T) {
	db, userID := newDB(t)
	in := CreateInput{
		ID: "k1", UserID: userID,
		AllowedModels:    []string{"claude-opus-5", "gemini-*"},
		AllowedProviders: []string{"claude", "gemini:oauth:abc:def"},
		IPAllowlist:      []string{"10.0.0.1", "192.168.*"},
	}
	if _, _, err := Create(db, secret, in); err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	got, err := ByID(db, "k1")
	if err != nil {
		t.Fatalf("đọc key: %v", err)
	}
	for _, pair := range [][2][]string{
		{in.AllowedModels, got.AllowedModels},
		{in.AllowedProviders, got.AllowedProviders},
		{in.IPAllowlist, got.IPAllowlist},
	} {
		if strings.Join(pair[0], "|") != strings.Join(pair[1], "|") {
			t.Fatalf("danh sách đọc lại = %v, muốn %v", pair[1], pair[0])
		}
	}
}

func TestTrangThaiLaMotDanhSachDong(t *testing.T) {
	db, userID := newDB(t)
	if _, _, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID}); err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	for _, status := range []string{StatusDisabled, StatusBanned, StatusExpired, StatusActive} {
		if err := SetStatus(db, "k1", status); err != nil {
			t.Fatalf("đặt trạng thái %q: %v", status, err)
		}
	}
	if err := SetStatus(db, "k1", "trang-thai-bia"); err == nil {
		t.Fatal("trạng thái lạ lại được nhận")
	}
	if err := SetStatus(db, "khong-co", StatusDisabled); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("đổi trạng thái key không có thật trả %v, muốn không tìm thấy", err)
	}
}

func TestXoaKeyKhongCoThatBaoKhongTimThay(t *testing.T) {
	db, _ := newDB(t)
	if err := Delete(db, "khong-co"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("xoá key không có thật trả %v, muốn không tìm thấy", err)
	}
}

func TestMaskKhongLoPhanGiua(t *testing.T) {
	db, userID := newDB(t)
	key, plaintext, err := Create(db, secret, CreateInput{ID: "k1", UserID: userID})
	if err != nil {
		t.Fatalf("sinh key: %v", err)
	}
	masked := key.Masked()
	if strings.Contains(masked, plaintext) {
		t.Fatal("dạng che lại chứa nguyên chuỗi key")
	}
	if !strings.HasSuffix(masked, key.Last4) {
		t.Fatalf("dạng che %q không kết thúc bằng bốn ký tự cuối %q", masked, key.Last4)
	}
}

// TestTuChoiKeyKhongCoMa canh phép chốt mã rỗng.
//
// Một key không có mã thì không đường nào trỏ tới nó: trang chi tiết, khối gán
// credential, hệ số riêng đều tra theo mã, và hàng ấy còn đứng đầu danh sách vì
// nó mới nhất, nên nó làm vỡ luôn trang của key khác. Đã xảy ra thật: mkpdev
// gọi Create mà quên truyền mã, và trang chi tiết key không dựng được.
func TestTuChoiKeyKhongCoMa(t *testing.T) {
	db, userID := newDB(t)
	for _, ma := range []string{"", "   "} {
		if _, _, err := Create(db, secret, CreateInput{ID: ma, UserID: userID}); err == nil {
			t.Fatalf("mã %q phải bị từ chối", ma)
		}
	}
	var dem int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM keys`).Scan(&dem); err != nil {
		t.Fatal(err)
	}
	if dem != 0 {
		t.Fatalf("bảng keys phải rỗng, có %d hàng", dem)
	}
}
