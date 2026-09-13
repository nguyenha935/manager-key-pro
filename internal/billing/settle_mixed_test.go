package billing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The mis-charge shape, pinned so it cannot come back: one group with a token
// line and a credit line, settled through SettleHold — the wallet/legacy entry
// that has no dimension. The old code charged BOTH lines the same figure (probe:
// token 4000 AND credit 50 for a single 4000 spend). A credit figure on a
// token-metered line is a number from the wrong scale.
//
// With the fix the unit comes from the reservation rows themselves; a line in
// another unit is released rather than charged, and the real multi-unit
// conversion path is SettleWindows, which gets the usage record.
func TestSettleHoldMixedUnitsChargesOnlyItsOwnUnit(t *testing.T) {
	db := openBillingDB(t)
	tok, cr := int64(10_000), int64(50)
	key := seedKeyOnly(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 1_000_000, OutputPerMtok: 1_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("seed price: %v", err)
	}
	if _, err := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "mixed", QuotaMode: store.QuotaModeLifetime,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionToken, TotalAmount: &tok},
			{Dimension: store.DimensionCredit, TotalAmount: &cr},
		},
		CreatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, errHold := PlaceHold(db, "req-mixed", key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	settled, errSettle := SettleHold(db, "req-mixed", key.ID, 4_000, store.Now())
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if settled.Applied != 4_000 {
		t.Fatalf("applied = %d, want exactly the token figure 4000 (old code: 4050)", settled.Applied)
	}

	pkgs, errList := db.KeyPackages().ListByKey(key.ID)
	if errList != nil {
		t.Fatal(errList)
	}
	for _, p := range pkgs {
		switch p.Dimension {
		case store.DimensionToken:
			if p.UsedAmount != 4_000 {
				t.Errorf("token line used = %d, want 4000", p.UsedAmount)
			}
		case store.DimensionCredit:
			if p.UsedAmount != 0 {
				t.Errorf("credit line absorbed %d from a token-figure settle — wrong scale", p.UsedAmount)
			}
		}
	}
}

// ĐƯỜNG TỰ ĐỌC/ƯỚC LƯỢNG TRỪ GÓI THEO ĐÚNG ĐƠN VỊ — KHÔNG THEO MICRO-CREDIT.
//
// Settle() của nguồn tự đọc tự dịch chuyển tiền qua
// applySettlementMoney. Bản trước đưa THẲNG delta (micro-credit) vào SettleHold và
// consumePackages, nên gói đo bằng TOKEN bị trừ số micro-cost thay vì số token
// thật — cùng lớp lỗi trộn đơn vị mà TestSettleHoldMixedUnits ghim cho đường host.
//
// Shape 1000 in + 200 out (Independent) = 1200 token; giá 3/15 per Mtok ra 6000
// micro. Gói token phải trừ 1200 token, không phải 6000.
func TestSettleSelfReadChargesTokenPackageInTokens(t *testing.T) {
	db := openBillingDB(t)
	key := seedKeyOnly(t, db)
	total := int64(1_000_000)
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("goi token: %v", errPkg)
	}
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-self-token"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	res, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	})
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !res.Applied {
		t.Fatal("settle khong ap")
	}
	if used := packageUsed(t, db, pkg.ID); used != shape.Total {
		t.Errorf("goi token tru %d, muon %d token that (bug cu: tru %d micro-cost)",
			used, shape.Total, res.CostMicro)
	}
}

// Gói đo bằng REQUEST: một request tự đọc trừ đúng 1, không phải micro-cost.
func TestSettleSelfReadChargesRequestPackageOne(t *testing.T) {
	db := openBillingDB(t)
	key := seedKeyOnly(t, db)
	total := int64(1_000_000)
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionRequest, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("goi request: %v", errPkg)
	}
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-self-request"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	res, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	})
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !res.Applied {
		t.Fatal("settle khong ap")
	}
	if used := packageUsed(t, db, pkg.ID); used != 1 {
		t.Errorf("goi request tru %d, muon 1 (bug cu: tru %d = 1 + tran micro-cost)",
			used, res.CostMicro)
	}
}

// Gói đo bằng CREDIT: micro-cost CHÍNH LÀ đơn vị của gói, nên phải trừ đúng
// cost_micro. Vế này pin rằng phép đổi đơn vị KHÔNG làm hồi quy chiều credit.
func TestSettleSelfReadChargesCreditPackageInMicro(t *testing.T) {
	db := openBillingDB(t)
	key := seedKeyOnly(t, db)
	total := int64(1_000_000)
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionCredit, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("goi credit: %v", errPkg)
	}
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-self-credit"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	res, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	})
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !res.Applied {
		t.Fatal("settle khong ap")
	}
	if used := packageUsed(t, db, pkg.ID); used != res.CostMicro {
		t.Errorf("goi credit tru %d, muon %d micro-cost", used, res.CostMicro)
	}
}

// HOLD BỊ HOÀN TRƯỚC KHI CỬA KỊP CHỐT: HẠN MỨC VẪN PHẢI BỊ TRỪ.
//
// Đây là vế mà đường host (Charge → rechargeAfterRelease) đã có từ 2026-09-02 còn
// CỬA KẾT TOÁN chưa soi gương, nên nó là lỗ hạn mức của đúng luồng mới.
//
// Thứ tự trên hệ thật, đọc từ journal 2026-09-12: handleComplete ghi outcome
// terminal (Finalize) TRƯỚC khi gọi settleRecoveredRow; ReleaseFinished chạy trên
// đường đọc analytics mỗi 3 giây nên nó chen đúng vào giữa — dòng "dong 1 hold cua
// request da ket thuc" luôn đứng TRƯỚC dòng "khong phu" của cùng request 20–150ms.
//
// Hold hoàn rồi thì settleHoldIn thoát ngay ở chốt status != 'open' (Applied = 0),
// còn đường tràn LOẠI chính nhóm của hold (excludeGroupID) — key một nhóm thì
// không còn ai trả, toàn bộ phần chi thành 'khong phu'. Tiền vào sổ cái vẫn đúng
// nhưng GÓI KHÔNG BỊ TRỪ: đo 7/71 hàng cost_micro > 0 dùng miễn phí hạn mức.
//
// Test dựng đúng thứ tự đó — hold, release, rồi mới Settle — và đòi gói bị trừ
// đúng 1 request. Không chữa được bằng cách chặn vòng dọn: lúc nó chạy, hàng
// request_settlements chưa tồn tại.
func TestSettleRechargesQuotaWhenHoldWasReleasedFirst(t *testing.T) {
	db := openBillingDB(t)
	key := seedRequestGroup(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-released-then-settle"
	if out := mustPlaceHold(t, db, reqID, key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}
	if used := usedByWindow(t, db, key.ID); used[5] != 1 || used[168] != 1 {
		t.Fatalf("hold phai giu 1 moi cua so, dang %v", used)
	}

	// Vòng dọn chen vào GIỮA Finalize và settleRecoveredRow.
	Release(db, reqID)
	if used := usedByWindow(t, db, key.ID); used[5] != 0 || used[168] != 0 {
		t.Fatalf("Release phai hoan het, con %v", used)
	}

	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200},
		ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	res, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	})
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !res.Applied || res.CostMicro <= 0 {
		t.Fatalf("chuan bi sai: cua khong chot tien (Applied=%v cost=%d)", res.Applied, res.CostMicro)
	}

	// VẾ CHÍNH: cả hai cửa sổ phải bị trừ đúng 1 request.
	used := usedByWindow(t, db, key.ID)
	if used[5] != 1 {
		t.Errorf("cua so 5h dung %d, muon 1 — hold bi hoan roi cua khong tru lai,"+
			" request nay dung mien phi han muc (7/71 hang tren he that)", used[5])
	}
	if used[168] != 1 {
		t.Errorf("cua so 7d dung %d, muon 1", used[168])
	}
	// Và nguồn thanh toán phải lập được, vì nó chính là cot payment_source rong.
	if res.PaymentSource != SourceKeyQuota {
		t.Errorf("PaymentSource = %q, muon %q — cot payment_source rong thi bang admin"+
			" khong chia duoc tien theo nguon", res.PaymentSource, SourceKeyQuota)
	}
}

// CÙNG LỖI, TRÊN ĐÚNG HÌNH DẠNG KEY ĐANG CHẠY THẬT.
//
// Test trên dùng gói CÓ giới hạn nên hold có hàng reservation_packages và phần trừ
// lại đi đường per-window. Nhưng key đang chạy trên server mang gói KHÔNG GIỚI HẠN
// đo bằng request (đo 2026-09-12: kpkg_srvwewthqbsa5nav, dimension request,
// total_amount NULL, rolling 5h) — PlaceHold đi nhánh AllUnlimited() nên KHÔNG ghi
// hàng per-window nào, và phần trừ lại đi đường rechargeSinglePackage.
//
// Hai đường khác nhau, nên vế ghim phải có cả hai: đúng 158 reservation trong một
// giờ trên hệ thật không có hàng reservation_packages nào.
func TestSettleRechargesUnlimitedPackageWhenHoldWasReleasedFirst(t *testing.T) {
	db := openBillingDB(t)
	key, pkgID := seedUnlimitedRequestGroup(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-unl-released-then-settle"
	if out := mustPlaceHold(t, db, reqID, key); !out.Placed {
		t.Fatalf("hold bi tu choi: %+v", out)
	}
	// Gói không giới hạn không giữ chỗ gì, nên không có gì để hoàn — hold vẫn bị
	// chuyển sang 'released' và đó là đủ để settleHoldIn thoát.
	Release(db, reqID)

	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200},
		ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	res, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	})
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !res.Applied || res.CostMicro <= 0 {
		t.Fatalf("chuan bi sai: cua khong chot tien (Applied=%v cost=%d)", res.Applied, res.CostMicro)
	}

	if used := packageUsed(t, db, pkgID); used != 1 {
		t.Errorf("goi dung %d, muon 1 — hold bi hoan roi cua khong tru lai, day la"+
			" hinh dang key dang chay that", used)
	}
	if res.PaymentSource != SourceKeyQuota {
		t.Errorf("PaymentSource = %q, muon %q", res.PaymentSource, SourceKeyQuota)
	}
}

func openBillingDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "billing.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// VẾ GÁC TRÀN VÍ Ở ĐƯỜNG TỰ ĐỌC: gói credit cạn + key TẮT tràn ví thì
// phần không phủ là THẤT THU, không được lén trừ ví.
//
// applySettlementMoney (lần chốt đầu của đường tự đọc) khi gói credit không phủ
// nổi vẫn trừ ví BẤT KỂ key có bật tràn ví hay không — lệch với billing.Charge
// (charge.go:496 gác đúng cờ). Test seed ví dư để phân biệt: nếu vế gác thiếu, ví
// bị trừ; có vế gác, ví nguyên vẹn.
func TestSelfReadCreditRespectsOverflowFlag(t *testing.T) {
	db := openBillingDB(t)
	key := seedKeyOnly(t, db) // mặc định OverflowToWallet = false
	if _, errBal := db.Users().AdjustBalance(key.UserID, 1_000_000_000, store.ReasonRecharge,
		"seed-bal", "system", key.ID); errBal != nil {
		t.Fatalf("nap vi: %v", errBal)
	}
	tiny := int64(1)
	if _, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionCredit, TotalAmount: &tiny,
	}); errPkg != nil {
		t.Fatalf("goi credit can: %v", errPkg)
	}
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("gia: %v", err)
	}
	const reqID = "req-self-credit-nooverflow"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	start := walletBalance(t, db, key.UserID)
	shape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	if _, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: shape, Record: rec, AttemptNo: 0,
	}); errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}

	if end := walletBalance(t, db, key.UserID); end != start {
		t.Errorf("vi tru %d — key TAT tran vi thi phan credit khong phu phai that thu, khong cham vi",
			start-end)
	}
	if _, moved := settlementMoneyMoved(t, db, reqID); moved != 0 {
		t.Errorf("money_moved_micro = %d, muon 0 — khong dong nao vao vi khi tran vi tat", moved)
	}
}
