package money

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestChiMotChoDuocGhiBangChotTien đi khắp cây mã và khẳng định chỉ gói này
// chèn được dòng vào bảng chốt tiền, và chỉ gói này đóng được phần giữ chỗ.
//
// Đây là phép canh kiến trúc, không phải phép canh hành vi. Toàn bộ tính đúng
// của đường tiền dựa trên một điều: mọi đường chốt đều đi qua cùng một cửa, nên
// khoá chính của bảng chốt tiền chặn được đường thứ hai. Một câu lệnh chèn mọc
// ở gói khác sẽ lặng lẽ vô hiệu hoá phép chặn đó, và không phép kiểm hành vi
// nào bắt được, vì mỗi đường chạy riêng thì đều đúng.
//
// Bản trước có ba đường cùng chốt được một request, và đó là gốc của phần lớn
// những con số lệch nhau mà bản này sinh ra để chấm dứt.
func TestChiMotChoDuocGhiBangChotTien(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("tìm gốc cây mã: %v", err)
	}

	// Các câu lệnh chỉ được phép xuất hiện trong chính gói này. Tệp lược đồ
	// đương nhiên được miễn, và các phép kiểm thì chỉ đọc lại.
	guarded := map[string][]string{
		"INSERT INTO settlements": {"internal/money"},
		"UPDATE settlements":      {"internal/money"},
		"UPDATE holds":            {"internal/money"},
		"INSERT INTO holds":       {"internal/money"},
	}

	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, errRel := filepath.Rel(root, path)
		if errRel != nil {
			return errRel
		}
		raw, errRead := os.ReadFile(path)
		if errRead != nil {
			return errRead
		}
		body := string(raw)
		for statement, allowed := range guarded {
			if !strings.Contains(body, statement) {
				continue
			}
			if !underAny(rel, allowed) {
				t.Errorf("%s chứa %q; câu lệnh đó chỉ được nằm trong %v",
					rel, statement, allowed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("duyệt cây mã: %v", err)
	}
}

func underAny(rel string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(filepath.ToSlash(rel), p+"/") {
			return true
		}
	}
	return false
}

// TestQuyDoiDungDonViCuaTungDong canh phép quy số liệu về đơn vị của một dòng
// hạn mức.
//
// Bản trước gán MỘT đơn vị cho cả nhóm rồi trừ mọi dòng bằng con số đó, nên
// một dòng đo bằng token lãnh nguyên con số tiền và ngược lại. Ba khẳng định
// dưới đây là toàn bộ phép chống điều đó.
func TestQuyDoiDungDonViCuaTungDong(t *testing.T) {
	shape := shapeFor(1000, 200)
	const cost int64 = 3000

	if got := UnitSpend(DimensionCredit, shape, cost); got != cost {
		t.Errorf("dòng đo bằng tiền nhận %d, muốn %d", got, cost)
	}
	if got := UnitSpend(DimensionToken, shape, cost); got != 1200 {
		t.Errorf("dòng đo bằng token nhận %d, muốn 1200", got)
	}
	if got := UnitSpend(DimensionRequest, shape, cost); got != 1 {
		t.Errorf("dòng đo bằng lượt gọi nhận %d, muốn 1", got)
	}
}

// TestChuaPhucVuGiThiDongLuotGoiKhongTinhMotDonVi canh phép trừ chênh lúc chốt:
// một request chưa trả được gì phải ra 0 đơn vị, không phải 1.
func TestChuaPhucVuGiThiDongLuotGoiKhongTinhMotDonVi(t *testing.T) {
	if got := UnitSpend(DimensionRequest, shapeFor(0, 0), 0); got != 0 {
		t.Errorf("request chưa phục vụ nhận %d đơn vị, muốn 0", got)
	}
}
