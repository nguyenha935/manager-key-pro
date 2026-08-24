package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hold nhiều cửa sổ: settle xong thì usage_records PHẢI mang billed=1.
//
// Lỗi đã xảy ra trên server thật: holdDimensions để primary = credit với hold
// nhiều cửa sổ, nên out.UnitSpend là micro-credit, còn SettleWindows trả Applied
// cộng theo đơn vị TỪNG cửa sổ (cửa sổ request thì +1). Phép
// `UnitSpend - settledUnits` lấy 1.578.520 micro trừ 2 request → 1.578.518
// "đơn vị" vô nghĩa, đem đi spill rồi tràn ví ("insufficient wallet: need
// 1590333, have 0" trong log thật), và vì out.Charged rỗng nên billed = 0.
// Trang tổng quan lọc billed=1 nên đứng im ở dữ liệu ngày cũ dù 263 request
// thật đã chạy và quota đã bị trừ đúng.
func TestMultiWindowHoldMarksUsageBilled(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)

	// Gói AND-gated hai dòng đo bằng REQUEST — đúng hình dạng key đang chạy thật.
	fiveTotal, weekTotal := int64(1500), int64(10000)
	group, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Gói request 5h+7d",
		QuotaMode: store.QuotaModeRolling,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionRequest, TotalAmount: &fiveTotal, WindowHours: 5},
			{Dimension: store.DimensionRequest, TotalAmount: &weekTotal, WindowHours: 168},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	if len(group.Members) != 2 {
		t.Fatalf("phai co 2 dong, co %d", len(group.Members))
	}

	registerAttempt(t, db, "req-multi", key.ID, "claude:apikey:test")
	if out := mustPlaceHold(t, db, "req-multi", key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}

	// Một request nặng token: chính hình dạng đã lộ ra lỗi trộn đơn vị.
	result, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:test", 287961))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if !result.Billed {
		t.Error("hold nhieu cua so settle xong ma Billed=false — trang tong quan se dung im")
	}
	if result.Source != SourceKeyQuota {
		t.Errorf("Source = %q, muon key_quota", result.Source)
	}

	var billed int64
	var source string
	var packageID *string
	if errRow := db.SQL().QueryRow(
		`SELECT billed, COALESCE(source,''), key_package_id FROM usage_records
		 WHERE key_id = ? ORDER BY id DESC LIMIT 1`, key.ID).
		Scan(&billed, &source, &packageID); errRow != nil {
		t.Fatalf("doc usage_records: %v", errRow)
	}
	if billed != 1 {
		t.Error("usage_records.billed = 0 sau khi settle hold nhieu cua so")
	}
	if source != "key_quota" {
		t.Errorf("usage_records.source = %q, muon key_quota", source)
	}
	if packageID == nil || *packageID == "" {
		t.Error("usage_records.key_package_id trong — mat duong quy ve goi")
	}

	// Mỗi cửa sổ đo bằng request phải trừ ĐÚNG 1, không bị cộng thêm phần spill
	// bịa ra từ phép trộn đơn vị.
	for i := range group.Members {
		member := group.Members[i]
		if used := packageUsed(t, db, member.ID); used != 1 {
			t.Errorf("cua so %dh dung %d, muon dung 1 request", member.WindowHours, used)
		}
	}
}

// Ví không đủ tiền thì request vẫn phải được ghi nhận là ĐÃ TÍNH từ hạn mức khi
// hold hạn mức đã settle — không được vì ví thiếu mà đánh dấu cả request là
// chưa thu được.
func TestMultiWindowBilledEvenWhenWalletEmpty(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if _, errExec := db.SQL().Exec(
		`UPDATE keys SET overflow_to_wallet = 1 WHERE id = ?`, key.ID); errExec != nil {
		t.Fatalf("bat tran vi: %v", errExec)
	}
	reloaded, errKey := db.Keys().ByID(key.ID)
	if errKey != nil {
		t.Fatalf("doc lai key: %v", errKey)
	}

	fiveTotal, weekTotal := int64(1500), int64(10000)
	if _, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Gói request", QuotaMode: store.QuotaModeRolling,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionRequest, TotalAmount: &fiveTotal, WindowHours: 5},
			{Dimension: store.DimensionRequest, TotalAmount: &weekTotal, WindowHours: 168},
		}, CreatedBy: "test"}); errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}

	registerAttempt(t, db, "req-wallet", reloaded.ID, "claude:apikey:test")
	mustPlaceHold(t, db, "req-wallet", reloaded)

	result, errCharge := Charge(db, tokenUsage(reloaded.ID, "claude:apikey:test", 287961))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if !result.Billed {
		t.Error("vi rong khong duoc lam mat cong billed cua han muc key")
	}
	if result.Source != SourceKeyQuota {
		t.Errorf("Source = %q, muon key_quota (khong phai wallet)", result.Source)
	}
}
