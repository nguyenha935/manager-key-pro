package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// BẬC 3 — HOST THAY ƯỚC LƯỢNG: ĐỐI SOÁT GÓI VỀ SỐ HOST (chiều giảm).
//
// Đường tự đọc (rank estimated) settle hold → gói token bị trừ số ƯỚC LƯỢNG rồi
// reservation đánh dấu settled. Host (rank host) về sau THAY con số, nhưng
// billing.Charge thấy hold đã settled nên KHÔNG trừ gói đồng nào (MoneyMovedMicro
// = 0). Bản trước chỉ hoàn phần VÍ (refundSupersededCharge), nên gói mắc kẹt ở số
// ước lượng, không bao giờ chỉnh về số host.
//
// Cửa phải đối soát gói: đưa used_amount từ số token ước lượng về số token host,
// qua reservation_packages + Shape đã lưu — không thêm cột, không migration. Ở
// đây host đo THẤP hơn ước lượng nên gói phải được HOÀN phần chênh.
func TestHostSupersedeReconcilesTokenPackageDown(t *testing.T) {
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
	const reqID = "req-super-token-down"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	estShape := Classify(RawTokens{InputTokens: 1800, OutputTokens: 200, TotalTokens: 2000}, ConventionIndependent)
	hostShape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}

	if _, errEst := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: estShape, Record: rec, AttemptNo: 0,
	}); errEst != nil {
		t.Fatalf("settle uoc luong: %v", errEst)
	}
	if used := packageUsed(t, db, pkg.ID); used != estShape.Total {
		t.Fatalf("sau uoc luong goi tru %d, muon %d — tien de test khong thanh", used, estShape.Total)
	}

	// Host về: Charge thấy hold đã settled nên chuyển 0 (MoneyMoved=true, Micro=0).
	if _, errHost := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceHost, Shape: hostShape, Record: rec,
		AttemptNo: 0, MoneyMoved: true, MoneyMovedMicro: 0,
	}); errHost != nil {
		t.Fatalf("settle host: %v", errHost)
	}

	if used := packageUsed(t, db, pkg.ID); used != hostShape.Total {
		t.Errorf("goi token dung o %d, muon %d (so host) — host thay uoc luong ma goi khong doi soat",
			used, hostShape.Total)
	}
}

// BẬC 3 — chiều TĂNG: host đo CAO hơn ước lượng nên gói phải bị trừ THÊM phần chênh.
func TestHostSupersedeReconcilesTokenPackageUp(t *testing.T) {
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
	const reqID = "req-super-token-up"
	if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	estShape := Classify(RawTokens{InputTokens: 800, OutputTokens: 200, TotalTokens: 1000}, ConventionIndependent)
	hostShape := Classify(RawTokens{InputTokens: 1300, OutputTokens: 200, TotalTokens: 1500}, ConventionIndependent)
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}

	if _, errEst := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: estShape, Record: rec, AttemptNo: 0,
	}); errEst != nil {
		t.Fatalf("settle uoc luong: %v", errEst)
	}
	if used := packageUsed(t, db, pkg.ID); used != estShape.Total {
		t.Fatalf("sau uoc luong goi tru %d, muon %d — tien de test khong thanh", used, estShape.Total)
	}

	if _, errHost := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceHost, Shape: hostShape, Record: rec,
		AttemptNo: 0, MoneyMoved: true, MoneyMovedMicro: 0,
	}); errHost != nil {
		t.Fatalf("settle host: %v", errHost)
	}

	if used := packageUsed(t, db, pkg.ID); used != hostShape.Total {
		t.Errorf("goi token dung o %d, muon %d (so host) — doi soat khong tru them phan chenh",
			used, hostShape.Total)
	}
}

// BẬC 3 — VẾ GÁC TRÀN VÍ Ở ĐƯỜNG TỰ ĐỌC: gói credit cạn + key TẮT tràn ví thì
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
