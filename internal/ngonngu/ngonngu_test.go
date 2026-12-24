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

// câuSQL và các lời gọi dưới đây không tới mắt người nào.
var (
	câuSQL     = regexp.MustCompile(`SELECT |CREATE |UPDATE |INSERT |DELETE FROM`)
	lờiGọiKhác = map[string]bool{"Exec": true, "Query": true, "QueryRow": true, "MustCompile": true, "panic": true}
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

// câuCủaMáyChủ gom mọi câu tiếng Việt trong mã Go mà người dùng hay người vận hành đọc thấy.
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
					ra[strings.TrimPrefix(s, dấuNhậtKý)] = fset.Position(n.Pos()).String()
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

// TestMoiCauCuaMayChuDeuCoBanDich: thêm một câu tiếng Việt vào mã Go mà quên bản dịch ở bất
// kỳ thứ tiếng nào là đỏ ngay ở đây, kèm chỗ của câu ấy.
func TestMoiCauCuaMayChuDeuCoBanDich(t *testing.T) {
	sốÔ := func(s string) int { _, ô := táchKhuôn(s); return len(ô) }
	tất := câuCủaMáyChủ(t)
	if len(tất) < 1000 {
		t.Fatalf("chỉ thấy %d câu: phép gom hỏng nên phép kiểm này xanh suông", len(tất))
	}
	for _, ngữ := range ThứTiếng[1:] {
		t.Run(ngữ, func(t *testing.T) {
			tđ := nạp(ngữ)
			for câu, chỗ := range tất {
				ra, có := tđ.Câu[câu]
				switch {
				case !có:
					t.Errorf("%s: chưa có bản dịch: %q", chỗ, câu)
				case cóDấu(ra):
					t.Errorf("%s: bản dịch còn tiếng Việt: %q", chỗ, ra)
				case sốÔ(câu) != sốÔ(ra):
					t.Errorf("%s: lệch số chỗ điền: %q → %q", chỗ, câu, ra)
				}
			}
		})
	}
}

// TestCacTuDienCungMotBoCau: ba từ điển phải có cùng một bộ câu, và không từ điển chữ Hán nào
// còn nguyên một câu tiếng Anh chép sang.
func TestCacTuDienCungMotBoCau(t *testing.T) {
	anh := nạp(Anh).Câu
	for _, ngữ := range ThứTiếng[2:] {
		tđ := nạp(ngữ).Câu
		for câu, dịchAnh := range anh {
			ra, có := tđ[câu]
			if !có {
				t.Errorf("%s: thiếu %q", ngữ, câu)
			} else if ra == dịchAnh && strings.Count(ra, " ") > 2 {
				t.Errorf("%s: còn tiếng Anh: %q", ngữ, ra)
			}
		}
		for câu := range tđ {
			if _, có := anh[câu]; !có {
				t.Errorf("%s: thừa %q", ngữ, câu)
			}
		}
	}
}

// TestTrangDichKhongConTiengViet dựng mỗi thứ tiếng của hai trang rồi soi từng chuỗi.
func TestTrangDichKhongConTiengViet(t *testing.T) {
	đọc := func(tên string) string {
		b, err := os.ReadFile(filepath.Join(gốc, tên))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	chung := đọc("internal/webshared/shared.js")
	tệpTrang := []string{"internal/web/admin.html", "internal/portal/portal.html"}
	nguồn := map[string]string{}
	for _, tên := range tệpTrang {
		nguồn[tên] = strings.Replace(đọc(tên), "/*__SHARED__*/", chung, 1)
	}
	for _, ngữ := range ThứTiếng[1:] {
		t.Run(ngữ, func(t *testing.T) {
			for _, tên := range tệpTrang {
				soiTrang(t, tên, ngữ, Trang(ngữ, nguồn[tên]))
			}
			// Mỗi đoạn viết lại phải còn chỗ để thay ĐÚNG lúc tới lượt nó: trang đã đổi, hay một
			// đoạn đứng trước đã thay mất chỗ ấy, thì đoạn này chết mà không ai biết.
			tất := nguồn[tệpTrang[0]] + nguồn[tệpTrang[1]]
			for _, đ := range nạp(ngữ).Đoạn {
				if !strings.Contains(tất, đ[0]) {
					t.Errorf("đoạn viết lại không còn chỗ thay: %q", đ[0])
				}
				tất = strings.ReplaceAll(tất, đ[0], đ[1])
			}
		})
	}
}

func soiTrang(t *testing.T, tên, ngữ, trang string) {
	t.Helper()
	if !strings.Contains(trang, `<html lang="`+ngữ+`"`) || !strings.Contains(trang, "var NGU = '"+ngữ+"'") {
		t.Errorf("%s: bản %s không tự xưng đúng thứ tiếng", tên, ngữ)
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
	nạp = nạpTừ(func(string) []byte { return tạm })
	for vào, muốn := range map[string]string{
		"yêu cầu không hợp lệ: thiếu mật khẩu":    "invalid request: missing password",
		"đọc a của b: thiếu mật khẩu":             "read b of a: missing password",
		"nạp $5, số dư $10":                       "top-up $5, balance $10",
		"credential đang nghỉ 30 giây; Đang dùng": "credential cools down for 30 s; Active",
		"còn 100% hạn mức":                        "100% of the quota left",
		"câu này không ai dịch":                   "câu này không ai dịch",
		"plain English":                           "plain English",
	} {
		if ra := Dịch(Anh, vào); ra != muốn {
			t.Errorf("Dịch(%q) = %q, muốn %q", vào, ra, muốn)
		}
	}
	// Chữ người dùng gõ không bị đụng tới, kể cả khi trùng một nhãn.
	ra := JSON(Anh, []byte(`{"username":"Đang dùng","state":"Đang dùng","name":"Đang dùng thử","n":12345678901234567}`))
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
		if ra := Dịch(Anh, vào); ra != muốn {
			t.Errorf("Dịch(%q)\n  = %q\nmuốn %q", vào, ra, muốn)
		}
	}
	if ra := Dịch(Anh, "Mã của bạn: 004321\n\nNhập mã này vào trang https://vi-du.test bạn vừa mở. Mã có hạn 5 phút."+
		"\n\nNếu bạn không tự mở trang ấy, có người đang tìm cách vào tài khoản của bạn: bỏ qua tin này và không đưa mã cho ai."); cóDấu(ra) {
		t.Errorf("tin của bot còn tiếng Việt: %q", ra)
	}
	ra := string(JSON(Anh, []byte(`{"detail":"hệ số 1,2 → 0,9; trần 1.234.567 → 20.000; IP 192.168.100.200"}`)))
	if !strings.Contains(ra, "1.2 → 0.9") || !strings.Contains(ra, "1,234,567 → 20,000") || !strings.Contains(ra, "192.168.100.200") {
		t.Errorf("số trong sổ thao tác: %s", ra)
	}
}

func BenchmarkDichCauLa(b *testing.B) {
	for i := range b.N {
		_ = nạp(Anh).dịch("POST /keys/update: tên khách lạ số "+strconv.Itoa(i)+" → đổi hạn mức nào đó chưa ai dịch", 0, true)
	}
}

// TestNhanMaNgonNgu: gộp vùng giống panel CPA, và thứ tiếng lạ thì nói là không có.
func TestNhanMaNgonNgu(t *testing.T) {
	for vào, muốn := range map[string]string{
		"vi": Việt, "vi-VN": Việt, "en-GB": Anh, "zh": TrungGiản, "zh-CN": TrungGiản, "zh-SG": TrungGiản,
		"zh-TW": TrungPhồn, "zh-HK": TrungPhồn, "zh-Hant-MO": TrungPhồn, " ZH-tw ": TrungPhồn,
		"ru": "", "vim": "", "": "",
	} {
		if ra, có := Nhận(vào); ra != muốn || có != (muốn != "") {
			t.Errorf("Nhận(%q) = %q, %v; muốn %q", vào, ra, có, muốn)
		}
	}
}

// TestNhatKyTheoThuTiengChung: dòng của MKP ra thứ tiếng chung, giờ và dấu hiệu giữ nguyên,
// dòng của chương trình khác không bị đụng tới.
func TestNhatKyTheoThuTiengChung(t *testing.T) {
	cũ := Chung()
	t.Cleanup(func() { Đặt(cũ) })
	ghi := func(dòng string) string {
		var b strings.Builder
		n, err := GhiNhậtKý{Ra: &b}.Write([]byte(dòng))
		if err != nil || n != len(dòng) {
			t.Fatalf("Write trả %d, %v; muốn %d", n, err, len(dòng))
		}
		return b.String()
	}
	const dòng = "2026/12/24 08:57:26 [mkp] khởi động xong\n"
	Đặt(Việt)
	if ra := ghi(dòng); ra != dòng {
		t.Errorf("tiếng Việt: %q", ra)
	}
	for _, ngữ := range ThứTiếng[1:] {
		Đặt(ngữ)
		ra := ghi(dòng)
		if cóDấu(ra) || !strings.HasPrefix(ra, "2026/12/24 08:57:26 [mkp] ") || !strings.HasSuffix(ra, "\n") {
			t.Errorf("%s: %q", ngữ, ra)
		}
		if ra := ghi("live: tiếng của chương trình khác\n"); ra != "live: tiếng của chương trình khác\n" {
			t.Errorf("%s: đụng tới dòng không phải của MKP: %q", ngữ, ra)
		}
	}
}

// TestDichCauThatSangChuHan: câu ghép lúc chạy ra trọn chữ Hán, không khoảng trắng thừa giữa
// hai chữ, và tên người dùng đặt thì giữ nguyên.
func TestDichCauThatSangChuHan(t *testing.T) {
	for _, ngữ := range []string{TrungGiản, TrungPhồn} {
		for _, câu := range []string{
			"POST /keys/status: trạng thái hết hạn → tạm ngưng",
			"POST /keys/packages/update: chuyển sang đã tắt (dòng kpkg_11d3)",
			"POST /keys: trial, gói pkg_7081ad04",
			"yêu cầu không hợp lệ: hạn mức token mỗi 1 giờ không được âm",
			"chốt request r1: đọc ví: hệ đang bận, thử lại sau ít giây",
		} {
			ra := Dịch(ngữ, câu)
			if cóDấu(ra) || giữaHánTự.MatchString(ra) {
				t.Errorf("%s: Dịch(%q) = %q", ngữ, câu, ra)
			}
			t.Log(ra)
		}
		if ra := Dịch(ngữ, `yêu cầu không hợp lệ: gói "Gói thử" đã ngừng bán nên không sửa được`); !strings.Contains(ra, `"Gói thử"`) || đếmDấu(ra) != đếmDấu("Gói thử") {
			t.Errorf("%s: %q", ngữ, ra)
		}
	}
}
