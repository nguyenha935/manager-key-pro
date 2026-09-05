package store

import "testing"

// Gói chưa dùng hết mà báo hết hạn mức: hold chạm trần rồi refund không mở dấu.
//
// Đo trên DB thật 2026-09-05, key_ruvu5levbx27jnwc: gói lifetime/credit
// total=3000, used=820, status='exhausted'. Đường đi tới đó là ConsumeTx cắt hold
// xuống bằng ĐÚNG chỗ còn lại, nên một estimate lớn hơn chỗ còn đẩy used chạm trần
// → MarkStates đóng dấu 'exhausted' → settle refund trả lại phần không dùng →
// used về 820 mà dấu vẫn nằm đó. Eligible lọc status='active' nên gói còn 2180/3000
// chết vĩnh viễn: mọi request sau là 402 trên một gói còn hơn hai phần ba hạn mức.
func TestRefundRevivesPackageThatHasRoomAgain(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "refund-revive")
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: amount(3000), Priority: 100,
	})

	// Một request có estimate vượt chỗ còn: hold bị cắt xuống bằng chỗ còn lại.
	taken, errConsume := db.KeyPackages().Consume(pkg.ID, 9999)
	if errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if taken != 3000 {
		t.Fatalf("hold lấy %d, muốn 3000 (cắt bằng chỗ còn lại)", taken)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, Now()); errMark != nil {
		t.Fatalf("mark states: %v", errMark)
	}
	if got := reload(t, db, pkg.ID).Status; got != PackageExhausted {
		t.Fatalf("sau khi chạm trần status = %q, muốn %q", got, PackageExhausted)
	}

	// Settle: thực chi 820, trả lại 2180.
	if errRefund := db.KeyPackages().Refund(pkg.ID, 2180); errRefund != nil {
		t.Fatalf("refund: %v", errRefund)
	}
	after := reload(t, db, pkg.ID)
	if after.UsedAmount != 820 {
		t.Fatalf("used_amount = %d, muốn 820", after.UsedAmount)
	}
	if after.Status != PackageActive {
		t.Fatalf("refund trả lại chỗ mà status vẫn %q: gói còn %d/%d nhưng chết vĩnh viễn",
			after.Status, 3000-after.UsedAmount, 3000)
	}

	eligible, errEligible := db.KeyPackages().Eligible(key.ID, Now())
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 1 {
		t.Fatalf("Eligible trả %d gói, muốn 1 — cổng vẫn 402 trên gói còn chỗ", len(eligible))
	}
}

// MarkStates là đường TỰ CHỮA cho những hàng đã mắc trước bản vá: chúng nằm
// 'exhausted' với used < total và không có gì mở ra. Lần đầu mở trang key phải
// đủ để chúng sống lại, không cần sửa tay DB.
func TestMarkStatesHealsStaleExhaustedRow(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "self-heal")
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: amount(3000), Priority: 100,
	})
	// Dựng lại đúng hàng mắc trên live: used 820, dấu exhausted.
	if _, errExec := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = 820, status = 'exhausted' WHERE id = ?`,
		pkg.ID); errExec != nil {
		t.Fatalf("dựng hàng mắc: %v", errExec)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, Now()); errMark != nil {
		t.Fatalf("mark states: %v", errMark)
	}
	if got := reload(t, db, pkg.ID).Status; got != PackageActive {
		t.Fatalf("status = %q, muốn %q: hàng cũ phải tự chữa khi mở trang", got, PackageActive)
	}
}

// Hồi sinh KHÔNG được vượt qua hạn chót: MarkStates mở dấu cạn trước, rồi hai câu
// sau xét lại ngay trong cùng lần chạy, nên một gói quá hạn ra khỏi hàm là
// 'expired'. Thiếu thứ tự đó thì gói hết hạn quay lại 'active'.
func TestMarkStatesRevivalNeverOutranksDeadline(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "deadline")
	now := Now()
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: amount(3000), Priority: 100,
		ValidUntil: now - 60_000,
	})
	if _, errExec := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = 820, status = 'exhausted' WHERE id = ?`,
		pkg.ID); errExec != nil {
		t.Fatalf("dựng hàng mắc: %v", errExec)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark states: %v", errMark)
	}
	if got := reload(t, db, pkg.ID).Status; got != PackageExpired {
		t.Fatalf("status = %q, muốn %q: gói quá hạn không được hồi sinh thành active", got, PackageExpired)
	}
}

// Dấu do admin đặt không phải trạng thái dẫn xuất: refund không được bật lại một
// gói admin đã tắt hoặc đã gỡ.
func TestRefundNeverRevivesAdminDecisions(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "admin-flags")
	for _, tc := range []struct{ status string }{{PackageDisabled}, {PackageRemoved}, {PackageExpired}} {
		pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
			KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
			Dimension: DimensionToken, TotalAmount: amount(1000), Priority: 100,
		})
		if _, errExec := db.SQL().Exec(
			`UPDATE key_packages SET used_amount = 1000, status = ? WHERE id = ?`,
			tc.status, pkg.ID); errExec != nil {
			t.Fatalf("đặt status %s: %v", tc.status, errExec)
		}
		if errRefund := db.KeyPackages().Refund(pkg.ID, 400); errRefund != nil {
			t.Fatalf("refund: %v", errRefund)
		}
		if got := reload(t, db, pkg.ID).Status; got != tc.status {
			t.Fatalf("refund đổi status %q thành %q: quyết định của admin bị ghi đè", tc.status, got)
		}
	}
}
