package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedUnlimitedRequestGroup dựng một key + gói KHÔNG GIỚI HẠN đo bằng request —
// đúng hình dạng hai gói đang chạy thật trên server (grp của key_lg3mnxr…,
// grp của key_eomx…): total_amount NULL, dimension request.
//
// Đây là hình dạng tạo ra lỗ nhóm B: PlaceHold đi nhánh AllUnlimited(), ghi
// reservation amount 0, KHÔNG ghi reservation_packages, chỉ để lại tên gói ở
// reservations.key_package_id.
func seedUnlimitedRequestGroup(t *testing.T, db *store.DB) (store.Key, string) {
	t.Helper()
	key := seedKeyOnly(t, db)
	group, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Gói request không giới hạn",
		QuotaMode: store.QuotaModeLifetime,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionRequest, TotalAmount: nil},
		},
		CreatedBy: "test",
	})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	return key, group.Members[0].ID
}

// LỖ NHÓM B: hold trên gói KHÔNG GIỚI HẠN bị hoàn trước khi usage tới.
//
// PlaceHold của gói này ghi reservation amount 0 và không ghi hàng
// reservation_packages nào. Trước bản này, rechargeAfterRelease thấy rỗng là
// return ngay — rồi vòng spill lại LOẠI đúng group của hold (holdGroupID) — hết
// người trả: out.Charged rỗng, out.Billed = false dù cost đã tính xong. Đo được
// trên DB thật 2026-09-02: 18 lượt (2026-08-29 → 09-02) trên hai gói không giới
// hạn đo bằng request đứng ở billed = 0 đúng hình dạng này.
//
// Sau bản này: recharge có vế dự phòng đối xứng với Release (trừ vào chính gói
// mà reservation ghi), nên lượt gọi vẫn được tính 1 request và billed = 1.
func TestReleasedHoldOnUnlimitedPackageStillCharges(t *testing.T) {
	db := newTestDB(t)
	key, pkgID := seedUnlimitedRequestGroup(t, db)

	registerAttempt(t, db, "req-unl", key.ID, "claude:apikey:test")
	if out := mustPlaceHold(t, db, "req-unl", key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}
	// Gói không giới hạn: hold không giữ chỗ gì cả.
	if used := packageUsed(t, db, pkgID); used != 0 {
		t.Fatalf("goi khong gioi han khong duoc giu cho, dang used = %d", used)
	}

	// Hold bị hoàn trước khi usage tới (request.complete tới trước usage.handle).
	Release(db, "req-unl")

	// Upstream đã tiêu token thật và usage record về sau đó.
	result, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:test", 287961))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}

	if used := packageUsed(t, db, pkgID); used != 1 {
		t.Errorf("goi request dung %d, muon 1 — luot goi nay bi cho khong", used)
	}
	if !result.Billed {
		t.Error("Billed=false du hold da hoan va usage co token — chua thu duoc tien")
	}
	if result.Source != SourceKeyQuota {
		t.Errorf("Source = %q, muon %q", result.Source, SourceKeyQuota)
	}
	// usage_records phải ghi billed=1, không tái sinh hàng "chưa thu được".
	status, _ := reservationStatus(t, db, "req-unl")
	if status != "released" {
		t.Errorf("reservation status = %q, phai van la released", status)
	}
	var billed int
	if errRow := db.SQL().QueryRow(
		`SELECT billed FROM usage_records WHERE ref_id = ?`,
		"usage:req-unl:1").Scan(&billed); errRow != nil {
		t.Fatalf("doc usage_records: %v", errRow)
	}
	if billed != 1 {
		t.Errorf("usage_records.billed = %d, muon 1", billed)
	}
}

// Cùng gói, nhưng hold KHÔNG bị hoàn: đường settle bình thường phải xử lý được
// và không đếm hai lần sau khi bản này thêm vế trừ lại.
func TestUnlimitedPackageNormalSettleUnchanged(t *testing.T) {
	db := newTestDB(t)
	key, pkgID := seedUnlimitedRequestGroup(t, db)

	registerAttempt(t, db, "req-ok", key.ID, "claude:apikey:test")
	if out := mustPlaceHold(t, db, "req-ok", key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}

	result, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:test", 5000))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if !result.Billed {
		t.Error("Billed=false tren duong settle binh thuong")
	}
	if used := packageUsed(t, db, pkgID); used != 1 {
		t.Errorf("goi request dung %d, muon dung 1 (khong double)", used)
	}
}
