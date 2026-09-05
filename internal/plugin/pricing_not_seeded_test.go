package plugin

import "testing"

// Boot KHÔNG được viết một hàng nào vào bảng `pricing`.
//
// Bảng đó là sổ tay của admin: một hàng nghĩa là "người vận hành đã tự quyết giá
// này", và nó là tầng cao nhất trong pricing.Resolve nên nó thắng cả giá đã sync
// từ nhà cung cấp. Boot tự chèn vào đó là ký tên admin lên con số máy tự bịa.
//
// Vì sao cần TEST chứ không chỉ xoá hàm: bản trước có SeedPricing() với guard
// `if count > 0 { return nil }`, và guard đó ĐỌC ĐÚNG NHƯ MỘT BẢN VÁ HỢP LÝ nếu
// chỉ nhìn code. Cái nó không thấy là "count == 0" còn nghĩa là ADMIN VỪA CỐ Ý
// XOÁ: đo trên DB thật, admin xoá lúc 22:48:16 rồi boot lúc 22:48:35 đặt lại y
// nguyên, ba lần trong hai ngày. Test này là chỗ duy nhất ghi lại rằng BẢNG RỖNG
// LÀ TRẠNG THÁI ĐÚNG, để lần sau ai thấy bảng giá trống và định "seed cho có" thì
// gặp một câu đỏ thay vì một khoảng trống mời gọi.
func TestBootLeavesAdminPricingTableEmpty(t *testing.T) {
	booted := bootTestApp(t)

	var count int
	if errCount := booted.db.SQL().QueryRow(`SELECT COUNT(1) FROM pricing`).Scan(&count); errCount != nil {
		t.Fatalf("dem hang pricing: %v", errCount)
	}
	if count != 0 {
		var names string
		_ = booted.db.SQL().QueryRow(`SELECT GROUP_CONCAT(model, ', ') FROM pricing`).Scan(&names)
		t.Fatalf("boot da tu dat gia cho %d model (%s) — bang pricing chi duoc chua gia admin tu dat", count, names)
	}
}
