package money

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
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
		// Bậc nâng lược đồ v17 điền lại hai cột của lần tính cho hàng cũ,
		// đúng một lần lúc mở tệp. Miễn đúng tệp ấy, không miễn cả gói store.
		"UPDATE settlements": {"internal/money", "internal/store/upgrade.go"},
		"UPDATE holds":       {"internal/money"},
		"INSERT INTO holds":  {"internal/money"},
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
		if r := filepath.ToSlash(rel); r == p || strings.HasPrefix(r, p+"/") {
			return true
		}
	}
	return false
}

// TestQuyDoiDungDonViCuaTungDong canh phép quy kết quả của lần tính về đơn vị
// của một dòng hạn mức.
//
// Bản trước gán MỘT đơn vị cho cả nhóm rồi trừ mọi dòng bằng con số đó, nên
// một dòng đo bằng token lãnh nguyên con số tiền và ngược lại. Mỗi dòng phải
// nhận đúng con số của đơn vị nó, lấy từ CÙNG một lần tính.
func TestQuyDoiDungDonViCuaTungDong(t *testing.T) {
	c := Charge{CostMicro: 3000, Tokens: 16800, Requests: 1}

	if got := UnitSpend(DimensionCredit, c); got != 3000 {
		t.Errorf("dòng đo bằng tiền nhận %d, muốn 3000", got)
	}
	if got := UnitSpend(DimensionToken, c); got != 16800 {
		t.Errorf("dòng đo bằng token nhận %d, muốn 16800 (token đã nhân hệ số)", got)
	}
	if got := UnitSpend(DimensionRequest, c); got != 1 {
		t.Errorf("dòng đo bằng lượt gọi nhận %d, muốn 1", got)
	}
	if got := UnitSpend(DimensionRequest, Charge{}); got != 0 {
		t.Errorf("request chưa phục vụ nhận %d lượt, muốn 0", got)
	}
}

// TestHoldDiTheoLuatCuaLanTinh canh ba đơn vị của phần hold.
//
// Lượt luôn là một: gói lượt không dính tới giá, nên hệ số hold 2,5 của model
// không được làm nó thành hai (bản trước làm vậy, và gói còn đúng một lượt bị
// từ chối ở cửa vào). Token nhân hệ số giá của key như lúc chốt. Hệ số hold 0
// tắt hold ở cả ba đơn vị.
func TestHoldDiTheoLuatCuaLanTinh(t *testing.T) {
	rate := pricing.Rate{InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000, HoldMultiplier: 2.5}

	if got := holdUnit(DimensionRequest, rate, 14); got != 1 {
		t.Errorf("hold lượt = %d, muốn 1", got)
	}
	// 30.000 token ở hệ số hold mặc định 1,5, co giãn theo 2,5 / 1,5 rồi nhân
	// hệ số giá 2.
	if got := holdUnit(DimensionToken, rate, 2); got != 100_000 {
		t.Errorf("hold token = %d, muốn 100000", got)
	}
	tat := rate
	tat.HoldMultiplier = 0
	for _, dim := range []string{DimensionCredit, DimensionToken, DimensionRequest} {
		if got := holdUnit(dim, tat, 14); got != 0 {
			t.Errorf("hệ số hold 0 mà %s vẫn hold %d", dim, got)
		}
	}
}
