package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedRequestGroup dựng một key + gói AND-gated hai cửa sổ đo bằng request,
// đúng hình dạng key đang chạy thật trên server.
func seedRequestGroup(t *testing.T, db *store.DB) store.Key {
	t.Helper()
	key := seedKeyOnly(t, db)
	fiveTotal, weekTotal := int64(1500), int64(10000)
	if _, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Gói request 5h+7d",
		QuotaMode: store.QuotaModeRolling,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionRequest, TotalAmount: &fiveTotal, WindowHours: 5},
			{Dimension: store.DimensionRequest, TotalAmount: &weekTotal, WindowHours: 168},
		}, CreatedBy: "test"}); errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	return key
}

func usedByWindow(t *testing.T, db *store.DB, keyID string) map[int64]int64 {
	t.Helper()
	groups, errGroups := db.PackageGroups().ListGroups(keyID)
	if errGroups != nil {
		t.Fatalf("list groups: %v", errGroups)
	}
	out := map[int64]int64{}
	for _, g := range groups {
		for i := range g.Members {
			out[g.Members[i].WindowHours] = packageUsed(t, db, g.Members[i].ID)
		}
	}
	return out
}

// RÒ RỈ HẠN MỨC: hold đã bị hoàn (client ngắt giữa đường, hoặc janitor dọn hold
// treo) nhưng usage record vẫn về mang token thật — upstream ĐÃ tiêu token.
//
// Trước bản này: SettleWindows không kiểm trạng thái hold nên nó settle lên một
// hold đã hoàn, và Charge không trừ lại gì. Đo được trên DB thật: gói 5 giờ đếm
// 408 request trong khi 481 request có token trong cùng chu kỳ — 73 lượt gọi
// miễn phí.
func TestReleasedHoldWithTokensStillChargesQuota(t *testing.T) {
	db := newTestDB(t)
	key := seedRequestGroup(t, db)

	registerAttempt(t, db, "req-cancel", key.ID, "claude:apikey:test")
	if out := mustPlaceHold(t, db, "req-cancel", key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}
	// Hold trừ trước 1 request mỗi cửa sổ.
	afterHold := usedByWindow(t, db, key.ID)
	if afterHold[5] != 1 || afterHold[168] != 1 {
		t.Fatalf("hold phai tru 1 moi cua so, duoc %v", afterHold)
	}

	// Client ngắt giữa đường → hold được hoàn.
	Release(db, "req-cancel")
	afterRelease := usedByWindow(t, db, key.ID)
	if afterRelease[5] != 0 || afterRelease[168] != 0 {
		t.Fatalf("Release phai hoan het, con %v", afterRelease)
	}

	// Nhưng upstream đã sinh token và usage record về sau đó.
	result, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:test", 287961))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}

	afterCharge := usedByWindow(t, db, key.ID)
	if afterCharge[5] != 1 {
		t.Errorf("cua so 5h dung %d, muon 1 — luot goi nay bi cho khong", afterCharge[5])
	}
	if afterCharge[168] != 1 {
		t.Errorf("cua so 7d dung %d, muon 1", afterCharge[168])
	}
	if !result.Billed {
		t.Error("Billed=false du da tru lai han muc")
	}
	if result.Source != SourceKeyQuota {
		t.Errorf("Source = %q, muon key_quota", result.Source)
	}
}

// Không token thì KHÔNG được trừ lại: một lượt thất bại thật sự phải miễn phí.
func TestReleasedHoldWithoutTokensChargesNothing(t *testing.T) {
	db := newTestDB(t)
	key := seedRequestGroup(t, db)

	registerAttempt(t, db, "req-fail", key.ID, "claude:apikey:test")
	mustPlaceHold(t, db, "req-fail", key)
	Release(db, "req-fail")

	rec := tokenUsage(key.ID, "claude:apikey:test", 0)
	rec.Failed = true
	rec.Failure.StatusCode = 502
	result, errCharge := Charge(db, rec)
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.Billed {
		t.Error("luot that bai khong token ma van bi tinh tien")
	}
	used := usedByWindow(t, db, key.ID)
	if used[5] != 0 || used[168] != 0 {
		t.Errorf("khong token ma van tru han muc: %v", used)
	}
}

// Một request có NHIỀU attempt (host tự retry sang credential khác) chỉ được trừ
// hạn mức MỘT lần cho cái hold của nó.
//
// Hold nhiều cửa sổ giữ 1 request mỗi cửa sổ. Attempt đầu settle cái hold đó;
// attempt sau tới thì hold đã 'settled' nên không được trừ thêm — nếu không, một
// request bị host retry ba lần sẽ ăn ba suất hạn mức của user.
func TestRetriedRequestChargesQuotaOnce(t *testing.T) {
	db := newTestDB(t)
	key := seedRequestGroup(t, db)

	// Hai attempt của CÙNG một request, như khi host retry sang credential khác.
	registerAttempt(t, db, "req-retry", key.ID, "claude:apikey:a")
	registerAttempt(t, db, "req-retry", key.ID, "claude:apikey:b")
	if out := mustPlaceHold(t, db, "req-retry", key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}

	if _, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:a", 120000)); errCharge != nil {
		t.Fatalf("charge attempt 1: %v", errCharge)
	}
	afterFirst := usedByWindow(t, db, key.ID)
	if afterFirst[5] != 1 {
		t.Fatalf("attempt dau phai tru dung 1, tru %d", afterFirst[5])
	}

	if _, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:b", 130000)); errCharge != nil {
		t.Fatalf("charge attempt 2: %v", errCharge)
	}
	afterSecond := usedByWindow(t, db, key.ID)
	if afterSecond[5] != afterFirst[5] || afterSecond[168] != afterFirst[168] {
		t.Errorf("mot request bi tru hai lan: %v -> %v", afterFirst, afterSecond)
	}
}

// Bản ghi không nối được với attempt nào (orphan) VẪN phải bị tính tiền: token
// đã tiêu thật. Đây là hành vi có chủ đích, không phải lỗ hổng — nhưng nó chỉ
// được đi đường spill, không được coi là settle của một hold nào.
func TestOrphanUsageStillChargesChain(t *testing.T) {
	db := newTestDB(t)
	key := seedRequestGroup(t, db)

	// Không register attempt nào → Charge không claim được gì.
	result, errCharge := Charge(db, tokenUsage(key.ID, "claude:apikey:lac", 90000))
	if errCharge != nil {
		t.Fatalf("charge orphan: %v", errCharge)
	}
	if result.RequestID != "" {
		t.Errorf("orphan lai co request id %q", result.RequestID)
	}
	if !result.Billed {
		t.Error("orphan co token that ma khong bi tinh tien")
	}
	orphans, errList := db.RequestAttempts().ListOrphans(10)
	if errList != nil {
		t.Fatalf("list orphans: %v", errList)
	}
	if len(orphans) != 1 {
		t.Errorf("phai luu 1 hang orphan, luu %d", len(orphans))
	}
}
