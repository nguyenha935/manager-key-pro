package ngonngu

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const gốc = "../.."

// câuSQL và các lời gọi ghi nhật ký tiến trình không tới tay người dùng nào.
var (
	câuSQL     = regexp.MustCompile(`SELECT |CREATE |UPDATE |INSERT |DELETE FROM`)
	lờiGọiKhác = map[string]bool{"logf": true, "Printf": true, "Println": true, "Fatalf": true, "Fatal": true,
		"Exec": true, "Query": true, "QueryRow": true, "MustCompile": true, "panic": true}
)

// gộpHằng tính một biểu thức chỉ gồm chuỗi cộng nhau.
func gộpHằng(x ast.Expr) (string, bool) {
	switch e := x.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return gộpHằng(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		a, ok1 := gộpHằng(e.X)
		b, ok2 := gộpHằng(e.Y)
		return a + b, ok1 && ok2
	}
	return "", false
}

// câuCủaMáyChủ gom mọi câu tiếng Việt trong mã Go mà người dùng có thể đọc thấy.
func câuCủaMáyChủ(t *testing.T) map[string]string {
	t.Helper()
	ra := map[string]string{}
	err := filepath.WalkDir(filepath.Join(gốc, "internal"), func(đường string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(đường, ".go") || strings.HasSuffix(đường, "_test.go") {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, đường, nil, 0)
		if err != nil {
			return err
		}
		var đi func(ast.Node) bool
		đi = func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				tên := ""
				switch h := c.Fun.(type) {
				case *ast.Ident:
					tên = h.Name
				case *ast.SelectorExpr:
					tên = h.Sel.Name
				}
				if lờiGọiKhác[tên] {
					return false
				}
			}
			x, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			if s, ok := gộpHằng(x); ok {
				if cóDấu(s) && !câuSQL.MatchString(s) {
					ra[s] = fset.Position(n.Pos()).String()
				}
				return false
			}
			return true
		}
		ast.Inspect(f, đi)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ra
}

// TestMoiCauCuaMayChuDeuCoBanDich: thêm một câu tiếng Việt vào mã Go mà quên bản tiếng Anh
// là đỏ ngay ở đây, kèm chỗ của câu ấy.
func TestMoiCauCuaMayChuDeuCoBanDich(t *testing.T) {
	tđ := nạp()
	định := regexp.MustCompile(`%(?:\[\d+\])?[-+ #0]*\d*(?:\.\d+)?[a-zA-Z]`)
	số := 0
	for câu, chỗ := range câuCủaMáyChủ(t) {
		số++
		en, có := tđ.Câu[câu]
		switch {
		case !có:
			t.Errorf("%s: chưa có bản tiếng Anh: %q", chỗ, câu)
		case cóDấu(en):
			t.Errorf("%s: bản tiếng Anh còn tiếng Việt: %q", chỗ, en)
		case len(định.FindAllString(câu, -1)) != len(định.FindAllString(en, -1)):
			t.Errorf("%s: lệch số chỗ điền: %q → %q", chỗ, câu, en)
		}
	}
	if số < 1000 {
		t.Fatalf("chỉ thấy %d câu: phép gom hỏng nên phép kiểm này xanh suông", số)
	}
}

// TestTrangTiengAnhKhongConTiengViet dựng bản tiếng Anh của hai trang rồi soi từng chuỗi.
func TestTrangTiengAnhKhongConTiengViet(t *testing.T) {
	đọc := func(tên string) string {
		b, err := os.ReadFile(filepath.Join(gốc, tên))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	chung := đọc("internal/webshared/shared.js")
	tất := ""
	for _, tên := range []string{"internal/web/admin.html", "internal/portal/portal.html"} {
		nguồn := strings.Replace(đọc(tên), "/*__SHARED__*/", chung, 1)
		tất += nguồn
		trang := Trang(nguồn)
		if !strings.Contains(trang, `<html lang="en"`) || !strings.Contains(trang, "var NGU = 'en'") {
			t.Errorf("%s: bản tiếng Anh không tự xưng là tiếng Anh", tên)
		}
		số := 0
		soi := func(mảnh string) {
			for _, m := range chỗNgắt.Split(mảnh, -1) {
				if m = strings.TrimSpace(m); cóDấu(m) {
					t.Errorf("%s: còn tiếng Việt: %q", tên, m)
				}
			}
		}
		cuối := 0
		for _, m := range khốiMã.FindAllStringSubmatchIndex(trang, -1) {
			soi(trang[cuối:m[0]])
			cuối = m[1]
			if trang[m[2]:m[3]] == "script" {
				mã := trang[m[4]:m[5]]
				for _, c := range chuỗiCủaMã(mã) {
					số++
					soi(mã[c[0]:c[1]])
				}
			}
		}
		soi(chúThích.ReplaceAllString(trang[cuối:], ""))
		if số < 1000 {
			t.Fatalf("%s: chỉ đọc được %d chuỗi: bộ tách hỏng nên phép kiểm này xanh suông", tên, số)
		}
	}
	// Mỗi đoạn viết lại phải còn chỗ để thay ĐÚNG lúc tới lượt nó: trang đã đổi, hay một đoạn
	// đứng trước đã thay mất chỗ ấy, thì đoạn này chết mà không ai biết.
	tđ := nạp()
	for _, đ := range tđ.Đoạn {
		if !strings.Contains(tất, đ[0]) {
			t.Errorf("đoạn viết lại không còn chỗ thay: %q", đ[0])
		}
		tất = strings.ReplaceAll(tất, đ[0], đ[1])
	}
}

func TestDichCauGhepLucChay(t *testing.T) {
	cũ := nạp
	t.Cleanup(func() { nạp = cũ; nhớ.Clear(); đangGiữ.Store(0) })
	tđ := từĐiển{Câu: map[string]string{
		"thiếu %s":                     "missing %s",
		"yêu cầu không hợp lệ: %w":     "invalid request: %w",
		"đọc %s của %s: %w":            "read %[2]s of %[1]s: %[3]w",
		"nạp %s, số dư %s":             "top-up %s, balance %s",
		"mật khẩu":                     "password",
		"còn 100%% hạn mức":            "100%% of the quota left",
		"Đang dùng":                    "Active",
		"%s: %w":                       "%s: %w",
		"credential đang nghỉ %d giây": "credential cools down for %d s",
	}}
	tđ.Nối = map[string]string{" qua ": " via "}
	tạm, _ := json.Marshal(tđ)
	giữ := enJSON
	enJSON = tạm
	t.Cleanup(func() { enJSON = giữ })
	nạp = nạpMới()
	for vào, muốn := range map[string]string{
		"yêu cầu không hợp lệ: thiếu mật khẩu":    "invalid request: missing password",
		"đọc a của b: thiếu mật khẩu":             "read b of a: missing password",
		"nạp $5, số dư $10":                       "top-up $5, balance $10",
		"credential đang nghỉ 30 giây; Đang dùng": "credential cools down for 30 s; Active",
		"còn 100% hạn mức":                        "100% of the quota left",
		"câu này không ai dịch":                   "câu này không ai dịch",
		"plain English":                           "plain English",
	} {
		if ra := Dịch(vào); ra != muốn {
			t.Errorf("Dịch(%q) = %q, muốn %q", vào, ra, muốn)
		}
	}
	// Chữ người dùng gõ không bị đụng tới, kể cả khi trùng một nhãn.
	ra := JSON([]byte(`{"username":"Đang dùng","state":"Đang dùng","name":"Đang dùng thử","n":12345678901234567}`))
	if string(ra) != `{"n":12345678901234567,"name":"Đang dùng thử","state":"Active","username":"Đang dùng"}` {
		t.Errorf("JSON: %s", ra)
	}
}

// TestDichCauThat giữ các câu ghép từng ra nửa Anh nửa Việt, dịch bằng từ điển thật.
func TestDichCauThat(t *testing.T) {
	for vào, muốn := range map[string]string{
		"POST /keys/status: trạng thái hết hạn → tạm ngưng":                   "POST /keys/status: status expired → suspended",
		"POST /keys/packages/update: chuyển sang đã tắt (dòng kpkg_11d3)":     "POST /keys/packages/update: switched to disabled (line kpkg_11d3)",
		"POST /keys/packages/group-priority: gói grp_11 xếp thứ tự 20":        "POST /keys/packages/group-priority: plan grp_11 moved to position 20",
		`yêu cầu không hợp lệ: gói "Gói thử" đã ngừng bán nên không sửa được`: `invalid request: plan "Gói thử" is off sale, so it cannot be edited`,
		`yêu cầu không hợp lệ: dòng hạn mức "kp-lạ" không thuộc key k1`:       `invalid request: limit "kp-lạ" does not belong to key k1`,
		"yêu cầu không hợp lệ: hạn mức token mỗi 1 giờ không được âm":         "invalid request: the token quota every 1 hour cannot be negative",
	} {
		if ra := Dịch(vào); ra != muốn {
			t.Errorf("Dịch(%q)\n  = %q\nmuốn %q", vào, ra, muốn)
		}
	}
	if ra := Dịch("Mã của bạn: 004321\n\nNhập mã này vào trang https://vi-du.test bạn vừa mở. Mã có hạn 5 phút." +
		"\n\nNếu bạn không tự mở trang ấy, có người đang tìm cách vào tài khoản của bạn: bỏ qua tin này và không đưa mã cho ai."); cóDấu(ra) {
		t.Errorf("tin của bot còn tiếng Việt: %q", ra)
	}
	ra := string(JSON([]byte(`{"detail":"hệ số 1,2 → 0,9; trần 1.234.567 → 20.000; IP 192.168.100.200"}`)))
	if !strings.Contains(ra, "1.2 → 0.9") || !strings.Contains(ra, "1,234,567 → 20,000") || !strings.Contains(ra, "192.168.100.200") {
		t.Errorf("số trong sổ thao tác: %s", ra)
	}
}

func BenchmarkDichCauLa(b *testing.B) {
	for i := range b.N {
		_ = dịch("POST /keys/update: tên khách lạ số "+strconv.Itoa(i)+" → đổi hạn mức nào đó chưa ai dịch", 0, true)
	}
}
