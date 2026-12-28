package core

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/nguyenha935/manager-key-pro/"

// layers xếp các gói thành bậc. Một gói chỉ được nhập gói ở bậc THẤP HƠN hoặc
// gói cùng bậc đã nêu tên ở đây.
//
// Vì sao cần canh bằng máy: bốn mươi bốn bậc nâng cấp lược đồ của bản trước
// không sinh ra từ một quyết định nào cả. Chúng sinh ra vì một gói tính tiền
// bắt đầu đọc bảng log, rồi một gói log bắt đầu tính tiền, và tới lúc ai đó
// nhận ra thì không còn gỡ được nữa. Cạnh phụ thuộc đi ngược bậc là dấu hiệu
// sớm nhất của việc đó, và nó chỉ nhìn thấy được khi có người đi đếm.
var layers = map[string]int{
	// Bậc 0: thuần, không nhập gói nào của dự án.
	"internal/tokens":  0,
	"internal/outcome": 0,
	"internal/crypto":  0,
	"internal/brand":   0,
	"internal/scrub":   0,
	// Bộ gọi HTTP tới nhà cung cấp: chỉ thư viện chuẩn.
	"internal/upstreamhttp": 0,
	// Hỏi hệ điều hành ổ đĩa còn bao nhiêu chỗ.
	"internal/dia": 0,
	// Đọc config.yaml của máy chủ theo một khuôn: chỉ nhập thư viện YAML.
	"internal/hostcfg": 0,
	// Lớp hàm JavaScript dùng chung của hai trang: tài sản tĩnh, chỉ cần bảng
	// dịch mã lỗi ở cùng bậc.
	"internal/webshared": 0,
	// Từ điển và phép đổi thứ tiếng: chỉ thư viện chuẩn.
	"internal/ngonngu": 0,
	// Bậc 1: kho dữ liệu.
	"internal/store": 1,
	// Tìm config.yaml của máy chủ theo đúng quy tắc của CPA. Nhập hostcfg và
	// đọc MỘT hàng cài đặt qua *sql.DB chuẩn, không nhập store.
	"internal/hostpath": 1,
	// Bậc 2: nghiệp vụ trên kho dữ liệu.
	"internal/keys":    2,
	"internal/account": 2,
	"internal/plans":   2,
	"internal/pricing": 2,
	// Hạn mức nhà cung cấp công bố: đọc ghi một bảng, gọi máy chủ qua một
	// giao diện hẹp mà phần nối dây cài, nên nó KHÔNG nhập internal/plugin.
	"internal/quota":  2,
	"internal/policy": 2,
	// Combo: kho, định tuyến và chạy. CPA đứng sau một giao diện hẹp nên nó không nhập
	// internal/plugin.
	"internal/combo":  2,
	"internal/config": 2,
	// Ảnh nền và bộ nền dựng sẵn: đọc ghi một bảng, không biết gì về tuyến.
	"internal/ui": 2,
	// Bậc 3: tiền, và những gói nói chuyện với máy chủ.
	// internal/usage dựng khối Hạn mức đã dùng cho CẢ trang quản trị và cổng
	// người dùng. Bậc 3 vì cổng người dùng ở bậc 3 và phải nhập được nó.
	"internal/usage":     3,
	"internal/history":   3,
	"internal/money":     3,
	"internal/scheduler": 3,
	"internal/catalog":   3,
	"internal/extraprov": 3,
	"internal/portal":    3,
	// Bậc 4: máy trạng thái request, và ba đường plugin tự phục vụ
	// (embeddings, Gemini Live, System One): chúng nhập request (cùng bậc) để
	// đi qua đúng cổng nhận và hàm chốt. Cổng người dùng ở bậc 3 nên KHÔNG nhập chúng: nó
	// nhận http.Handler và danh sách đường từ lớp nối dây.
	"internal/request":   4,
	"internal/embed":     4,
	"internal/live":      4,
	"internal/systemone": 4,
	"internal/rerank":    4,
	// Bậc 5: cổng ABI và tuyến quản trị.
	"internal/plugin": 5,
	"internal/api":    5,
	"internal/web":    5,
	// Bậc 6: nối dây.
	"internal/core": 6,
}

// TestPhuThuocChiDiMotChieu đếm mọi cạnh nhập giữa các gói của dự án và báo
// cạnh nào đi ngược bậc.
func TestPhuThuocChiDiMotChieu(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("tìm gốc cây mã: %v", err)
	}

	for pkg, level := range layers {
		dir := filepath.Join(root, pkg)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			// Gói chưa viết tới. Không phải lỗi ở bậc này.
			continue
		}
		for _, imported := range importsOf(t, dir) {
			other, known := layers[imported]
			if !known {
				t.Errorf("%s nhập %s, mà gói đó chưa được xếp bậc trong phép kiểm này",
					pkg, imported)
				continue
			}
			if other > level {
				t.Errorf("%s (bậc %d) nhập %s (bậc %d): phụ thuộc đi ngược",
					pkg, level, imported, other)
			}
		}
	}
}

// TestGoiThuanKhongNhapGiCuaDuAn canh hai gói mang toàn bộ phần khó nhất:
// cách đọc số token và cách quy một lần hỏng về một mã lỗi.
//
// Chúng phải kiểm thử được mà không cần cơ sở dữ liệu, không cần máy chủ,
// không cần gì cả. Đó là điều duy nhất cho phép chạy chúng trên 64 mẫu khung
// thật lấy từ lưu lượng thật.
func TestGoiThuanKhongNhapGiCuaDuAn(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("tìm gốc cây mã: %v", err)
	}
	for _, pkg := range []string{"internal/tokens", "internal/outcome"} {
		if got := importsOf(t, filepath.Join(root, pkg)); len(got) > 0 {
			sort.Strings(got)
			t.Errorf("%s nhập %v; hai gói này phải thuần", pkg, got)
		}
	}
}

// TestImportsOfDocDuocTep canh chính phép đọc: importsOf không đọc được tệp
// nào thì mọi phép kiểm bậc ở trên đều xanh suông, vì một gói không nhập gì
// thì không phạm luật nào.
func TestImportsOfDocDuocTep(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("tìm gốc cây mã: %v", err)
	}
	got := importsOf(t, filepath.Join(root, "internal/core"))
	for _, want := range []string{"internal/request", "internal/store"} {
		found := false
		for _, g := range got {
			if g == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("importsOf(internal/core) = %v, thiếu %s", got, want)
		}
	}
}

// importsOf trả các gói của dự án mà một thư mục nhập, bỏ qua tệp kiểm thử.
//
// Đọc từng tệp .go thay cho parser.ParseDir: hàm ấy đã bị đánh dấu bỏ từ Go
// 1.25, và ở đây chỉ cần phần nhập của mỗi tệp.
func importsOf(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("đọc thư mục %s: %v", dir, err)
	}

	fset := token.NewFileSet()
	seen := map[string]bool{}
	var out []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, errParse := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
		if errParse != nil {
			t.Fatalf("đọc tệp %s: %v", name, errParse)
		}
		for _, imp := range file.Imports {
			path, errQuote := strconv.Unquote(imp.Path.Value)
			if errQuote != nil {
				t.Fatalf("đọc đường dẫn nhập %s: %v", imp.Path.Value, errQuote)
			}
			if !strings.HasPrefix(path, modulePath) {
				continue
			}
			rel := strings.TrimPrefix(path, modulePath)
			if !seen[rel] {
				seen[rel] = true
				out = append(out, rel)
			}
		}
	}
	return out
}
