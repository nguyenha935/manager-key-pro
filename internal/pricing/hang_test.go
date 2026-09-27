package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestTuMapUuTienCungHang là ca thật ngày 2026-09-27: deepseek-v4.1-flash chung
// ba token đầu với deepseek-v4.1-pro, deepseek-v4-pro chỉ chung hai, nhưng chỉ
// deepseek-v4-pro cùng hạng.
func TestTuMapUuTienCungHang(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "deepseek-v4.1-flash", 230_000, 1_150_000)
	putBase(t, db, "models.dev", "deepseek-v4-pro", 1_740_000, 3_480_000)

	match, ok := mustMatch(t, db, "deepseek-v4.1-pro")
	if !ok || match.Target != "deepseek-v4-pro" {
		t.Fatalf("đích = %q (map được %v), muốn deepseek-v4-pro cùng hạng", match.Target, ok)
	}
}

// TestTuMapLechHangVanHonMienPhi: không ứng viên cùng hạng nào thì vẫn map về
// ứng viên lệch hạng như trước, vì lựa chọn còn lại là phục vụ không công.
func TestTuMapLechHangVanHonMienPhi(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "deepseek-v4.1-flash", 230_000, 1_150_000)

	match, ok := mustMatch(t, db, "deepseek-v4.1-pro")
	if !ok || match.Target != "deepseek-v4.1-flash" {
		t.Fatalf("đích = %q (map được %v), muốn lùi về deepseek-v4.1-flash thay vì miễn phí", match.Target, ok)
	}
}

// TestQuetThayHangTuMapLechHang chép đúng dữ liệu thật: hàng tự map về bản flash
// đã nằm sẵn khi bản pro cùng hạng có giá, và máy chủ hiện KHÔNG phục vụ bản pro
// nên nó không có trong danh sách cần map. Model giải được giá qua hàng đó nên
// cũng không bao giờ vào lại danh sách ấy; lượt quét phải tự sửa đích tại chỗ,
// vì xoá đi là để lượt gọi đầu tiên tới nó được phục vụ không công.
func TestQuetThayHangTuMapLechHang(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "deepseek-v4.1-flash", 230_000, 1_150_000)
	putBase(t, db, "models.dev", "deepseek-v4-pro", 1_740_000, 3_480_000)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing_alias (alias, target, note, origin, auto_reason, updated_at)
		VALUES ('deepseek-v4.1-pro', 'deepseek-v4.1-flash', '', ?, '{}', ?)`,
		AliasAuto, store.Now()); err != nil {
		t.Fatal(err)
	}

	report, err := SweepAutoAlias(db)
	if err != nil {
		t.Fatalf("quét: %v", err)
	}
	if len(report.Added) != 1 || report.Added[0].Target != "deepseek-v4-pro" {
		t.Fatalf("lượt quét ghi %+v, muốn đúng một phép map về deepseek-v4-pro", report.Added)
	}
	target, origin, found := aliasOf(t, db, "deepseek-v4.1-pro")
	if !found || target != "deepseek-v4-pro" || origin != AliasAuto {
		t.Fatalf("hàng sau quét = %q/%q (thấy %v), muốn deepseek-v4-pro và %q", target, origin, found, AliasAuto)
	}

	// Lượt quét kế trên cùng dữ liệu không được đụng vào hàng đúng.
	again, err := SweepAutoAlias(db)
	if err != nil {
		t.Fatalf("quét lần hai: %v", err)
	}
	if len(again.Cleared) != 0 || len(again.Added) != 0 {
		t.Fatalf("lượt quét thứ hai dọn %v và ghi %v, muốn không đổi gì", again.Cleared, again.Added)
	}
}

// TestLechHangChiKhiCaHaiCoHang ghim nghĩa của lệch hạng: cả hai tên đều mang từ
// hạng và từ hạng khác nhau. Tên không mang hạng nào là bản gốc, không lệch với ai.
func TestLechHangChiKhiCaHaiCoHang(t *testing.T) {
	for _, ca := range []struct {
		a, b string
		muon bool
	}{
		{"deepseek-v4.1-pro", "deepseek-v4.1-flash", true},
		{"claude-opus-4.8", "claude-sonnet-4.8", true},
		{"qwen-image-3.0-pro", "qwen-image", false},
		{"gemini-pro-agent", "gemini-pro-latest", false},
		{"gpt-image-2.5", "gpt-image-2.5-flare", false},
	} {
		if got := classConflict(matchTokens(ca.a), matchTokens(ca.b)); got != ca.muon {
			t.Errorf("%s ~ %s: lệch hạng = %v, muốn %v", ca.a, ca.b, got, ca.muon)
		}
	}
}
