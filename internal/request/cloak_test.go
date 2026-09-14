package request

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/policy"
)

// cloak mã hoá y hệt máy chủ, để phép kiểm đi đúng vòng client thật đi.
func cloak(model string) string {
	if model == "" || strings.HasPrefix(model, "claude-") {
		return model
	}
	return claudeCloakPrefix + reverseRunes(model)
}

// TestGiaiTenNguyTrang canh phép giải trên đúng hai tên đã ĐO được trên máy chủ
// đang chạy, chứ không phải trên tên tự nghĩ ra.
func TestGiaiTenNguyTrang(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"claude-fable-5-dd-5.5-tpg", "gpt-5.5"},
		{"claude-fable-5-dd-orp-5.2-inimeg", "gemini-2.5-pro"},
	} {
		got, ok := Uncloak(tc.in)
		if !ok || got != tc.want {
			t.Errorf("Uncloak(%q) = %q,%v; muốn %q,true", tc.in, got, ok, tc.want)
		}
	}
}

// TestTenThatKhongBiDungToi là cái bẫy trung tâm của cả phần này.
//
// "claude-fable-5" và "claude-fable-5-1" là model THẬT, có giá thật, và chiếm
// quá nửa lưu lượng. Tiền tố nguỵ trang hơn chúng đúng một gạch nối cộng "dd-".
// Một phép thử tiền tố viết ẩu sẽ đảo ngược tên của hai model đông khách nhất
// và làm hỏng toàn bộ bảng giá lẫn danh sách cho phép của chúng.
func TestTenThatKhongBiDungToi(t *testing.T) {
	for _, model := range []string{
		"claude-fable-5",
		"claude-fable-5-1",
		"claude-opus-5",
		"claude-fable-5-dd",  // thiếu gạch nối cuối: chưa phải tiền tố
		"claude-fable-5-dd-", // tiền tố đủ nhưng phần mã hoá rỗng
		"gpt-5.5",
		"",
	} {
		got, ok := Uncloak(model)
		if ok || got != model {
			t.Errorf("Uncloak(%q) = %q,%v; tên này không phải tên nguỵ trang", model, got, ok)
		}
	}
}

// TestGiaiTenNguyTrangGiuHauToNgoac: máy chủ giữ nguyên hậu tố mức suy luận khi
// mã hoá, nên phép giải phải tách nó ra trước rồi nối lại sau.
func TestGiaiTenNguyTrangGiuHauToNgoac(t *testing.T) {
	got, ok := Uncloak(claudeCloakPrefix + reverseRunes("gpt-5.5") + "(high)")
	if !ok || got != "gpt-5.5(high)" {
		t.Fatalf("giải = %q,%v; muốn gpt-5.5(high),true", got, ok)
	}
}

// TestGiaiTenNguyTrangDiTronMotVong canh phép giải đúng là nghịch đảo của phép
// mã hoá, trên cả tên có ký tự nhiều byte.
//
// Máy chủ đảo THEO RUNE. Đảo theo byte sẽ cho ra một chuỗi UTF-8 hỏng, và lỗi
// đó chỉ lộ ra trên tên có dấu.
func TestGiaiTenNguyTrangDiTronMotVong(t *testing.T) {
	for _, model := range []string{
		"gpt-5.5", "gemini-2.5-pro", "qwen-image-3.0-pro", "bao-an", "mô-hình-việt",
	} {
		got, ok := Uncloak(cloak(model))
		if !ok || got != model {
			t.Errorf("đi trọn một vòng %q ra %q,%v", model, got, ok)
		}
	}
}

// TestGiaiTenNguyTrangLuyDang: giải một tên đã giải rồi không đổi gì nữa.
func TestGiaiTenNguyTrangLuyDang(t *testing.T) {
	once, _ := Uncloak(cloak("gemini-2.5-pro"))
	twice, ok := Uncloak(once)
	if ok || twice != once {
		t.Fatalf("giải lần hai đổi %q thành %q,%v", once, twice, ok)
	}
}

// TestTachHauToNgoac canh riêng phép tách, vì nó cắt ở dấu ngoặc mở CUỐI cùng
// và đòi tên kết thúc bằng ngoặc đóng.
func TestTachHauToNgoac(t *testing.T) {
	for _, tc := range []struct {
		in           string
		base, suffix string
		ok           bool
	}{
		{"gpt-5.5(high)", "gpt-5.5", "high", true},
		{"a(b)(c)", "a(b)", "c", true},
		{"gpt-5.5", "gpt-5.5", "", false},
		{"gpt-5.5(high", "gpt-5.5(high", "", false},
		{"gpt-5.5)high(", "gpt-5.5)high(", "", false},
	} {
		base, suffix, ok := splitParenSuffix(tc.in)
		if base != tc.base || suffix != tc.suffix || ok != tc.ok {
			t.Errorf("splitParenSuffix(%q) = %q,%q,%v; muốn %q,%q,%v",
				tc.in, base, suffix, ok, tc.base, tc.suffix, tc.ok)
		}
	}
}

// TestDanhSachChoPhepKhongBiLachQuaTenNguyTrang là phép kiểm CHÍNH SÁCH, và nó
// là lý do phép giải phải nằm trước mọi phép canh.
//
// Danh sách cho phép khớp wildcard hậu tố trên tên thô. Không giải mã thì một
// key khai ["claude-*"] gọi được MỌI model trên hệ, vì mọi tên nguỵ trang đều
// bắt đầu bằng "claude-".
func TestDanhSachChoPhepKhongBiLachQuaTenNguyTrang(t *testing.T) {
	key := policy.Key{AllowedModels: []string{"claude-*"}}
	hidden := cloak("gpt-5.5")

	// Trước khi giải: tên nguỵ trang lọt qua, đúng như lỗ lách.
	if ok, _, _, _ := policy.CheckModel(key, hidden, hidden); !ok {
		t.Fatal("tiền đề sai: tên nguỵ trang lẽ ra phải khớp claude-* trên tên thô")
	}

	// Sau khi giải: bị chặn.
	real, wasCloaked := Uncloak(hidden)
	if !wasCloaked {
		t.Fatal("không nhận ra tên nguỵ trang")
	}
	if ok, _, _, _ := policy.CheckModel(key, real, real); ok {
		t.Fatalf("key khai claude-* vẫn gọi được %q qua tên nguỵ trang", real)
	}

	// Và model claude thật vẫn gọi được, tức phép giải không chặn oan.
	if ok, _, _, _ := policy.CheckModel(key, "claude-fable-5", "claude-fable-5"); !ok {
		t.Fatal("phép giải chặn oan một model claude thật")
	}
}
