package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	dòngKhaiTest   = regexp.MustCompile(`(?m)^func (Test\w+)`)
	dòngChúThích   = regexp.MustCompile(`^// (Test\w+)`)
	dòngHàmTheoSau = regexp.MustCompile(`^func (Test\w+)`)
)

// gomTệpTest trả về mọi tệp _test.go của kho, tính từ gốc kho.
//
// Đi từ ../.. vì phép kiểm này nói về CẢ KHO chứ không về gói core; nó ở đây vì
// gói này đã có một phép kiểm quét mã nguồn (xem TestHaiHamCoNguoiGoi).
func gomTệpTest(t *testing.T) map[string]string {
	t.Helper()
	ra := map[string]string{}
	gốc := filepath.Join("..", "..")
	errWalk := filepath.WalkDir(gốc, func(đường string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, errRead := os.ReadFile(đường)
		if errRead != nil {
			return errRead
		}
		ra[đường] = string(raw)
		return nil
	})
	if errWalk != nil {
		t.Fatalf("quét kho: %v", errWalk)
	}
	if len(ra) < 20 {
		t.Fatalf("chỉ tìm thấy %d tệp _test.go, phép quét đang đi sai chỗ", len(ra))
	}
	return ra
}

// TestChuThichKhongNhacTenTestDaBienMat canh một lớp lỗi đã có thật sáu chỗ.
//
// Hình dạng: test bị đổi tên, mà TỪ ĐẦU của chú thích tài liệu vẫn là tên cũ.
// Đo ngày 2026-09-20: sáu chỗ như vậy, đến từ bốn commit của đợt viết lại. Một
// chú thích gọi tên một test không còn tồn tại thì người đọc đi tìm và không
// thấy gì, còn `grep` theo tên test thì trả về đúng chỗ sai.
//
// LUẬT PHÂN BIỆT HAI HÌNH DẠNG, và đó là điểm mấu chốt của phép kiểm này: một
// chú thích mở đầu bằng tên test hợp lệ khi tên ấy LÀ hàm ngay bên dưới (chú
// thích tài liệu), HOẶC là một test có thật ở chỗ khác (lời nhắc chéo có chủ
// đích - multiplier_key_test.go giải thích vì sao nó được tách khỏi
// TestBaTangHeSoDeuVaoTienThat, và câu ấy đúng). Chỉ khi không thoả cả hai thì
// tên đó mới là tên đã biến mất.
func TestChuThichKhongNhacTenTestDaBienMat(t *testing.T) {
	tệp := gomTệpTest(t)

	cóThật := map[string]bool{}
	for _, s := range tệp {
		for _, m := range dòngKhaiTest.FindAllStringSubmatch(s, -1) {
			cóThật[m[1]] = true
		}
	}
	if len(cóThật) < 100 {
		t.Fatalf("chỉ đọc ra %d tên test, phép quét đang hỏng", len(cóThật))
	}

	for đường, s := range tệp {
		dòng := strings.Split(s, "\n")
		for i, d := range dòng {
			m := dòngChúThích.FindStringSubmatch(d)
			if m == nil {
				continue
			}
			tên := m[1]
			if cóThật[tên] {
				continue
			}
			// Tên không tồn tại ở đâu cả. Nói luôn hàm nào đứng dưới, vì gần
			// như chắc chắn đó là tên đúng.
			gợiÝ := ""
			for j := i + 1; j < len(dòng); j++ {
				if strings.HasPrefix(dòng[j], "//") || strings.TrimSpace(dòng[j]) == "" {
					continue
				}
				if f := dòngHàmTheoSau.FindStringSubmatch(dòng[j]); f != nil {
					gợiÝ = f[1]
				}
				break
			}
			if gợiÝ != "" {
				t.Errorf("%s:%d nhắc %s, tên ấy không tồn tại; hàm ngay dưới là %s",
					đường, i+1, tên, gợiÝ)
			} else {
				t.Errorf("%s:%d nhắc %s, tên ấy không tồn tại ở đâu trong kho",
					đường, i+1, tên)
			}
		}
	}
}
