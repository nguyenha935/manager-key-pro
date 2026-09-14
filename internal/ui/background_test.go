package ui

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/ui.db")
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// pngBytes là một tệp PNG nhỏ nhất hợp lệ về phần mở đầu, đủ cho phép nhận kiểu.
func pngBytes() []byte { return append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...) }

// TestNhanKieuTheoNoiDungChuKhongTheoLoiKhai canh điều quan trọng nhất của phép
// nhận kiểu: lời khai của client không phải bằng chứng.
func TestNhanKieuTheoNoiDungChuKhongTheoLoiKhai(t *testing.T) {
	db := newDB(t)

	if _, err := SaveBackground(db, []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")); err == nil {
		t.Fatal("nhận một tệp không phải ảnh png, jpeg hay webp")
	}
	if _, err := SaveBackground(db, []byte("GIF89a....")); err == nil {
		t.Fatal("nhận một tệp gif")
	}
	for name, data := range map[string][]byte{
		"png":  pngBytes(),
		"jpeg": append([]byte("\xff\xd8\xff\xe0"), make([]byte, 64)...),
		"webp": append([]byte("RIFF\x00\x00\x00\x00WEBP"), make([]byte, 64)...),
	} {
		if _, err := SaveBackground(db, data); err != nil {
			t.Errorf("từ chối một tệp %s hợp lệ: %v", name, err)
		}
	}
}

// TestTranKichThuocAnhNen: ảnh nền đi kèm MỌI lần mở trang, nên trần là chuyện
// thời gian tải trang chứ không phải chuyện dung lượng đĩa.
func TestTranKichThuocAnhNen(t *testing.T) {
	db := newDB(t)
	big := append(pngBytes(), make([]byte, MaxBytes)...)
	if _, err := SaveBackground(db, big); err == nil {
		t.Fatal("nhận một ảnh vượt trần")
	}
	if _, err := SaveBackground(db, []byte{}); err == nil {
		t.Fatal("nhận một ảnh rỗng")
	}
}

// TestLuuVaDocLaiAnhNen canh vòng lưu, đọc, bỏ.
func TestLuuVaDocLaiAnhNen(t *testing.T) {
	db := newDB(t)
	if _, found, err := LoadBackground(db); err != nil || found {
		t.Fatalf("chưa tải gì mà đã có ảnh: found=%v err=%v", found, err)
	}
	if v := BackgroundVersion(db); v != 0 {
		t.Fatalf("số hiệu bản = %d khi chưa có ảnh, muốn 0", v)
	}

	data := pngBytes()
	saved, err := SaveBackground(db, data)
	if err != nil {
		t.Fatalf("lưu ảnh nền: %v", err)
	}
	if saved.ContentType != "image/png" {
		t.Fatalf("kiểu nhận ra = %q, muốn image/png", saved.ContentType)
	}
	got, found, errLoad := LoadBackground(db)
	if errLoad != nil || !found {
		t.Fatalf("đọc lại ảnh nền: found=%v err=%v", found, errLoad)
	}
	if string(got.Bytes) != string(data) || got.ContentType != "image/png" {
		t.Fatal("ảnh đọc lại khác ảnh đã lưu")
	}
	if BackgroundVersion(db) != saved.UploadedAt {
		t.Fatal("số hiệu bản không bằng mốc tải lên")
	}

	// Tải ảnh thứ hai THAY ảnh cũ, không thêm hàng: mỗi lúc chỉ có một ảnh nền.
	if _, err := SaveBackground(db, append([]byte("RIFF\x00\x00\x00\x00WEBP"), make([]byte, 8)...)); err != nil {
		t.Fatalf("lưu ảnh thứ hai: %v", err)
	}
	var rows int
	if err := db.SQL().QueryRow(`SELECT count(*) FROM ui_assets`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("bảng có %d hàng (%v), muốn đúng 1", rows, err)
	}

	removed, errDel := DeleteBackground(db)
	if errDel != nil || !removed {
		t.Fatalf("bỏ ảnh nền: removed=%v err=%v", removed, errDel)
	}
	if removed, _ := DeleteBackground(db); removed {
		t.Fatal("bỏ lần hai vẫn báo có gì để bỏ")
	}
}

// TestKhoiCSSCuaTungBoNen canh phần thay vào trang.
//
// Ba điều: mỗi bộ dựng sẵn ra đúng CSS của nó, tên lạ rơi về bộ mặc định chứ
// không ra khối rỗng, và địa chỉ ảnh là địa chỉ TUYỆT ĐỐI kèm số hiệu bản.
func TestKhoiCSSCuaTungBoNen(t *testing.T) {
	for _, p := range Presets() {
		got := StyleFor(p.Name, "/plugins/manager-key-pro", 0)
		if !strings.Contains(got, p.CSS) {
			t.Errorf("bộ %q ra %q, không chứa CSS của nó", p.Name, got)
		}
	}

	fallback := StyleFor("khong-co-bo-nen-nay", "/plugins/manager-key-pro", 0)
	if !strings.Contains(fallback, Presets()[0].CSS) {
		t.Fatalf("tên lạ ra %q, muốn rơi về bộ mặc định", fallback)
	}

	// Chọn ảnh tải lên mà chưa có ảnh nào thì cũng phải rơi về bộ mặc định:
	// một khối trỏ vào ảnh không tồn tại làm trang mất nền.
	if got := StyleFor(BackgroundUpload, "/plugins/manager-key-pro", 0); !strings.Contains(got, Presets()[0].CSS) {
		t.Fatalf("chọn ảnh tải lên khi chưa có ảnh ra %q", got)
	}

	up := StyleFor(BackgroundUpload, "/user", 1735000000000)
	if !strings.Contains(up, "/user/ui/background/file?v=1735000000000") {
		t.Fatalf("địa chỉ ảnh = %q, muốn đường dẫn tuyệt đối kèm số hiệu bản", up)
	}
	// Tiền tố có gạch chéo cuối không được sinh ra hai gạch chéo.
	if got := StyleFor(BackgroundUpload, "/user/", 7); strings.Contains(got, "//ui/") {
		t.Fatalf("địa chỉ ảnh có hai gạch chéo: %q", got)
	}
}

// TestKnownNhanDungTapTen chặn một tên bừa đi thẳng vào bảng cài đặt.
func TestKnownNhanDungTapTen(t *testing.T) {
	for _, name := range []string{BackgroundGrid, BackgroundDots, BackgroundPlain,
		BackgroundAurora, BackgroundPaper, BackgroundUpload} {
		if !Known(name) {
			t.Errorf("Known(%q) = false", name)
		}
	}
	for _, name := range []string{"", "GRID", "url(javascript:1)", "upload "} {
		if Known(name) {
			t.Errorf("Known(%q) = true", name)
		}
	}
}
