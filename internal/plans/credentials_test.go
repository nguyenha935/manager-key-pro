package plans

import (
	"strings"
	"testing"
)

// Bộ kiểm này canh tập credential của một gói. Luật đắt nhất ở đây là TRẦN LÀ
// BẮT BUỘC: không có nó thì gói bán quyền dùng một credential mà hệ không đếm
// được đã rút bao nhiêu.

func credThử(ref string, amount int64) Credential {
	return Credential{
		AccountRef:     ref,
		CapDimension:   DimensionToken,
		CapAmount:      amount,
		CapWindowHours: 24,
	}
}

func TestTapCredentialDiVeDuocNguyenVan(t *testing.T) {
	db := newTestDB(t)
	pkg, errPkg := CreatePackage(db, Package{Name: "gói thử"})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}

	muốn := []Credential{
		credThử("codex", 1_000_000),
		credThử("claude:apikey:0a1b2c3d", 500),
	}
	if err := ReplaceCredentials(db, pkg.ID, muốn); err != nil {
		t.Fatalf("ghi tập credential: %v", err)
	}
	được, errList := ListCredentials(db, pkg.ID)
	if errList != nil {
		t.Fatalf("đọc tập credential: %v", errList)
	}
	if len(được) != 2 {
		t.Fatalf("đọc ra %d dòng, muốn 2", len(được))
	}
	// Thứ tự theo mã, nên claude đứng trước codex.
	if được[0].AccountRef != "claude:apikey:0a1b2c3d" || được[1].AccountRef != "codex" {
		t.Fatalf("thứ tự = %q, %q", được[0].AccountRef, được[1].AccountRef)
	}
	if được[0].CapAmount != 500 || được[0].CapDimension != DimensionToken || được[0].CapWindowHours != 24 {
		t.Fatalf("trần đọc ra sai: %+v", được[0])
	}
	if được[0].PackageID != pkg.ID {
		t.Fatalf("mã gói = %q, muốn %q", được[0].PackageID, pkg.ID)
	}
}

// TestGoiGanCredentialBatBuocCoTran là vế chính: không có trần thì không ghi
// được, và đó là điều phân biệt tầng gói với tầng key.
func TestGoiGanCredentialBatBuocCoTran(t *testing.T) {
	for tên, cred := range map[string]Credential{
		"trần bằng 0": {AccountRef: "codex", CapDimension: DimensionToken, CapAmount: 0},
		"trần âm":     {AccountRef: "codex", CapDimension: DimensionToken, CapAmount: -5},
	} {
		if err := ValidateCredentials([]Credential{cred}); err == nil {
			t.Fatalf("%s mà vẫn được nhận", tên)
		}
	}
	// Chiều ngược: có trần thì qua.
	if err := ValidateCredentials([]Credential{credThử("codex", 1)}); err != nil {
		t.Fatalf("trần hợp lệ mà bị từ chối: %v", err)
	}
}

func TestTapCredentialKhongChoTrungMa(t *testing.T) {
	err := ValidateCredentials([]Credential{
		credThử("codex", 10),
		credThử("codex", 20),
	})
	if err == nil {
		t.Fatal("khai cùng một credential hai lần mà vẫn được nhận")
	}
	if !strings.Contains(err.Error(), "trùng") {
		t.Fatalf("thông điệp không nói lý do trùng: %v", err)
	}
}

// TestMaCredentialCoKyTuDieuKhienBiChan chặn từ lúc khai, không phải lúc dùng.
//
// Vé phạm vi gửi tập này sang cổng chọn credential bằng một chuỗi có hai dấu
// tách là ký tự điều khiển. Một mã mang dấu tách sẽ làm cổng nhận BỎ vé, tức
// lặng lẽ mất phép cắt theo gói. Chặn lúc khai thì ca đó không tồn tại.
func TestMaCredentialCoKyTuDieuKhienBiChan(t *testing.T) {
	for tên, ref := range map[string]string{
		"dấu tách trường":  "codex\x1fkhac",
		"dấu tách phần tử": "codex\x1ekhac",
		"ký tự xoá":        "codex\x7f",
		"dòng mới":         "codex\nkhac",
	} {
		if err := ValidateCredentials([]Credential{credThử(ref, 10)}); err == nil {
			t.Fatalf("mã có %s mà vẫn được nhận", tên)
		}
	}
}

func TestTranCuaGoiPhaiCoDonViHopLe(t *testing.T) {
	cred := credThử("codex", 10)
	cred.CapDimension = "gio"
	if err := ValidateCredentials([]Credential{cred}); err == nil {
		t.Fatal("đơn vị trần lạ mà vẫn được nhận")
	}
}

// TestThayTapCredentialLaThayTronBo canh phép thay cả bộ: một lần sửa nửa vời
// sẽ để lại gói đang hứa một credential mà không ai khai trần cho nó.
func TestThayTapCredentialLaThayTronBo(t *testing.T) {
	db := newTestDB(t)
	pkg, errPkg := CreatePackage(db, Package{Name: "gói thay bộ"})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	if err := ReplaceCredentials(db, pkg.ID, []Credential{
		credThử("codex", 10), credThử("kiro", 20), credThử("claude", 30),
	}); err != nil {
		t.Fatalf("ghi lần đầu: %v", err)
	}
	if err := ReplaceCredentials(db, pkg.ID, []Credential{credThử("kiro", 99)}); err != nil {
		t.Fatalf("ghi lần hai: %v", err)
	}
	được, errList := ListCredentials(db, pkg.ID)
	if errList != nil {
		t.Fatalf("đọc lại: %v", errList)
	}
	if len(được) != 1 || được[0].AccountRef != "kiro" || được[0].CapAmount != 99 {
		t.Fatalf("sau khi thay bộ còn %+v", được)
	}
}

// TestXoaGoiXoaTheoTapCredential canh khoá ngoại CASCADE: tập credential không
// sống sót sau khi hàng gói mất, vì nó không có nghĩa gì một mình.
func TestXoaGoiXoaTheoTapCredential(t *testing.T) {
	db := newTestDB(t)
	pkg, errPkg := CreatePackage(db, Package{Name: "gói sẽ xoá"})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	if err := ReplaceCredentials(db, pkg.ID, []Credential{credThử("codex", 10)}); err != nil {
		t.Fatalf("ghi tập credential: %v", err)
	}
	// Đi qua đường xoá hai pha. Gói này chưa ai mua nên không có grant nào,
	// và lượt quét ngay trong MarkPurge xoá hàng gói luôn.
	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatalf("xoá gói: %v", err)
	}
	if _, errGet := GetPackage(db, pkg.ID); errGet == nil {
		t.Fatal("hàng gói phải mất ngay khi không có grant nào giữ nó")
	}
	còn, errList := ListCredentials(db, pkg.ID)
	if errList != nil {
		t.Fatalf("đọc lại: %v", errList)
	}
	if len(còn) != 0 {
		t.Fatalf("còn %d dòng credential sau khi xoá gói", len(còn))
	}
}
