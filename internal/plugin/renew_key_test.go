package plugin

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Gia hạn key phải nạp vào hạn mức THẬT — bảng key_packages — chứ không phải cột
// keys.quota_amount.
//
// Vì sao có test này: bản trước mgmtRenewKey chỉ chạy
//
//	UPDATE keys SET quota_amount = ?, expires_at = ? …
//
// và keys_repo.go tự ghi về nhóm cột đó: "nothing enforces any more". Nên admin
// bấm Gia hạn là API trả 200, key_quota_history ghi "renew", mà cổng chặn request
// không đổi một đơn vị nào. Đây đúng cái bẫy mà issue.BuyPackage đã ghi chú:
// "Writing only the frozen keys.quota_amount would take the user's money and
// grant nothing."
func TestRenewKeyTopsUpRealPackage(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	pkg, errPkg := app.db.Packages().Create(store.CreatePackageInput{
		Name: "Gói tháng", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 1000, DurationDays: 30, PriceCredit: 1000, Visible: true,
	})
	if errPkg != nil {
		t.Fatalf("tao goi: %v", errPkg)
	}
	// Key đã có một gói cùng dimension: gia hạn phải NẠP THÊM vào nó, không tạo
	// gói thứ hai — đó là điều phân biệt "nạp lại" với "gán gói mới".
	if _, errCreate := app.db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: keyID, UserID: "u", PackageID: pkg.ID,
		QuotaMode: store.QuotaModeLifetime, Dimension: store.DimensionToken,
		TotalAmount: ptrInt64(1000), Priority: 100,
	}); errCreate != nil {
		t.Fatalf("gan goi ban dau: %v", errCreate)
	}

	status, body := mgmtCall(t, "POST", "/keys/renew", map[string]any{
		"id": keyID, "package_id": pkg.ID, "extend_days": 30,
	})
	if status != http.StatusOK {
		t.Fatalf("gia han tra %d: %v", status, body)
	}

	packages, errList := app.db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		t.Fatalf("doc goi: %v", errList)
	}
	if len(packages) != 1 {
		t.Fatalf("phai nap vao goi san co, thuc te co %d goi", len(packages))
	}
	if packages[0].TotalAmount == nil || *packages[0].TotalAmount != 2000 {
		got := int64(-1)
		if packages[0].TotalAmount != nil {
			got = *packages[0].TotalAmount
		}
		t.Errorf("han muc that phai thanh 2000, thuc te %d — gia han da ghi vao cot dong bang", got)
	}
	// Hạn của key phải dời thêm; đây là vế DUY NHẤT của bản cũ thật sự có tác dụng.
	k, _ := app.db.Keys().ByID(keyID)
	if k.ExpiresAt <= store.Now() {
		t.Errorf("han key khong duoc doi: %d", k.ExpiresAt)
	}
}

// add_quota phải bị TỪ CHỐI, không phải bỏ qua im lặng: một script cũ gửi nó
// xứng đáng biết con số đó chưa bao giờ có tác dụng.
func TestRenewKeyRejectsFrozenAddQuota(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)
	status, body := mgmtCall(t, "POST", "/keys/renew", map[string]any{
		"id": keyID, "add_quota": 1000,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("add_quota phai bi tu choi 400, thuc te %d: %v", status, body)
	}
}

// Không gói, không ngày: không có gì để làm, và trả 200 ở đây là nói dối.
func TestRenewKeyNeedsSomethingToDo(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)
	status, _ := mgmtCall(t, "POST", "/keys/renew", map[string]any{"id": keyID})
	if status != http.StatusBadRequest {
		t.Fatalf("thieu ca goi va ngay phai tra 400, thuc te %d", status)
	}
}

func ptrInt64(v int64) *int64 { return &v }
