package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedKeyWithRequestPackage tạo key có gói đo bằng REQUEST — đơn vị làm lỗi lộ ra rõ
// nhất, vì một request luôn phải trừ đúng 1 bất kể tiền là bao nhiêu.
func seedKeyWithRequestPackage(t *testing.T, db *store.DB, total int64) store.Key {
	t.Helper()
	key := seedKeyOnly(t, db)
	if _, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionRequest, TotalAmount: &total,
	}); errPkg != nil {
		t.Fatalf("create request package: %v", errPkg)
	}
	return key
}

// charged_units PHẢI BẰNG SỐ ĐƠN VỊ GÓI THẬT SỰ MẤT.
//
// Cột này ra đời để vế hoàn ngược hoàn về đúng số đã lấy. Nếu nó lớn hơn thực tế thì
// vế hoàn ngược sẽ trả lại nhiều hơn số đã trừ — biến một lỗi thu hai lần thành một
// lỗ hổng cho tiền chảy ngược.
//
// Đo trên hệ thật 2026-09-06, ngay sau khi cột này lên: gói kpkg_bvirh4n4l2grbw73 đo
// bằng REQUEST, mỗi request phải trừ 1 — nhưng 456 request ghi charged_units = 2 và
// 16 request ghi 4. Nguyên nhân là phép cộng settledUnits + out.Charged, trong khi
// settle đã trả về Applied ĐÃ GỒM mọi entry của Charged (mỗi lần append vào Charged
// đều kèm một `out.Applied += ...`). used_amount của gói không hề tăng theo con số
// đó — tức cột nói sai, không phải gói bị trừ hai lần.
func TestChargedUnitsMatchesWhatThePackageActuallyLost(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyWithRequestPackage(t, db, 100)

	// KHÔNG PlaceHold: đây là hình dạng THẬT của hàng lỗi trên hệ. Gói đo bằng
	// REQUEST nên HoldAmount ra 0, reservation_packages rỗng, và settle đi nhánh
	// settleSinglePackage với held.Hold = 0. Ở đó `Applied` và `Charged` là CÙNG một
	// lần trừ: Applied = 0 + (extra - uncovered), và Charged mang đúng `extra` đó.
	// Cộng hai số ấy là đếm một lần trừ thành hai.
	before := usedByKey(t, db, key.ID)
	registerAttempt(t, db, "req-units", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-units", key)
	if _, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 5_000)); errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	after := usedByKey(t, db, key.ID)
	actuallyLost := after - before

	var recorded int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(charged_units),0) FROM usage_records WHERE request_id = ?`,
		"req-units").Scan(&recorded); errRow != nil {
		t.Fatalf("đọc charged_units: %v", errRow)
	}
	if recorded != actuallyLost {
		t.Fatalf("charged_units = %d nhưng gói thật sự mất %d đơn vị — cột này là căn cứ"+
			" để hoàn ngược, nói sai là hoàn sai", recorded, actuallyLost)
	}
	if actuallyLost != 1 {
		t.Errorf("gói đo bằng request mà một request trừ %d đơn vị", actuallyLost)
	}
}

// CẢNH CHI TIÊU VƯỢT HOLD: settle phải trừ thêm, và số ghi vẫn phải bằng số mất.
// Đây là nhánh duy nhất `Charged` khác rỗng trong đường một-gói, nên nếu phép cộng
// sai thì chính ở đây nó lộ ra.
func TestChargedUnitsWhenSpendExceedsHold(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 10_000_000)

	registerAttempt(t, db, "req-over", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-over", key)
	if _, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 900_000)); errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	// Gói mất TỔNG từ đầu: PlaceHold đã trừ phần hold ngay lúc nhận request, nên
	// used_amount cuối cùng là toàn bộ số đã lấy — không phải chỉ phần settle thêm.
	lost := packageUsed(t, db, pkg.ID)

	var recorded int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(charged_units),0) FROM usage_records WHERE request_id = ?`,
		"req-over").Scan(&recorded); errRow != nil {
		t.Fatalf("đọc charged_units: %v", errRow)
	}
	if recorded != lost {
		t.Fatalf("charged_units = %d, gói mất %d", recorded, lost)
	}
}

// usedByKey đọc tổng used_amount của MỌI gói thuộc key. Khác packageUsed (theo một
// gói): phần spill có thể trừ sang gói khác, nên chỉ tổng theo key mới nói đúng
// "gói đã mất bao nhiêu".
func usedByKey(t *testing.T, db *store.DB, keyID string) int64 {
	t.Helper()
	var used int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(used_amount),0) FROM key_packages WHERE key_id = ?`,
		keyID).Scan(&used); errRow != nil {
		t.Fatalf("đọc used_amount: %v", errRow)
	}
	return used
}

// Cùng một luật cho gói đo bằng TOKEN: số ghi phải bằng số mất.
func TestChargedUnitsMatchesForTokenDimension(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)

	before := usedByKey(t, db, key.ID)
	registerAttempt(t, db, "req-units-token", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-units-token", key)
	if _, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 800)); errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	after := usedByKey(t, db, key.ID)

	var recorded int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(charged_units),0) FROM usage_records WHERE request_id = ?`,
		"req-units-token").Scan(&recorded); errRow != nil {
		t.Fatalf("đọc charged_units: %v", errRow)
	}
	if recorded != after-before {
		t.Fatalf("charged_units = %d, gói mất %d", recorded, after-before)
	}
}
