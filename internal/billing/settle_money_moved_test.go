package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// walletBalance đọc số dư ví hiện tại của chủ key.
func walletBalance(t *testing.T, db *store.DB, userID string) int64 {
	t.Helper()
	user, errUser := db.Users().ByID(userID)
	if errUser != nil {
		t.Fatalf("đọc ví: %v", errUser)
	}
	return user.Balance
}

// creditPackage cấp một gói credit đơn lẻ với hạn mức cho trước.
func creditPackage(t *testing.T, db *store.DB, key store.Key, total int64) store.KeyPackage {
	t.Helper()
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionCredit, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("cấp gói: %v", errPkg)
	}
	return pkg
}

func settlementMoneyMoved(t *testing.T, db *store.DB, requestID string) (cost, moved int64) {
	t.Helper()
	if errRow := db.SQL().QueryRow(
		`SELECT cost_micro, money_moved_micro FROM request_settlements WHERE request_id = ?`,
		requestID).Scan(&cost, &moved); errRow != nil {
		t.Fatalf("đọc settlement %s: %v", requestID, errRow)
	}
	return cost, moved
}

// GÓI CẠN + TẮT TRÀN VÍ: money_moved_micro = 0 dù cost_micro > 0.
//
// Đây là P1-1/P1-5: bản trước gắn cờ "đã thu" cho cả đường host rồi hoàn theo
// cost_micro khi bị thay thế — hoàn cả phần chưa từng thu. Nếu gói không phủ nổi
// và key tắt tràn ví, Charge thu được 0, nên money_moved_micro phải là 0.
func TestHostChargeRecordsZeroMoneyMovedWhenNothingCollected(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if errPrice := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); errPrice != nil {
		t.Fatalf("giá: %v", errPrice)
	}
	// Gói credit CẠN (1 micro), key mặc định tắt tràn ví. Không hold: request lọt
	// lưới cổng nhận (đúng nhóm bằng chứng "một request lẽ ra bị chặn").
	tiny := int64(1)
	if _, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionCredit, TotalAmount: &tiny,
	}); errPkg != nil {
		t.Fatalf("cấp gói cạn: %v", errPkg)
	}
	if _, errLog := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at)
		VALUES ('req-dry', ?, 'standard', ?)`, key.ID, store.Now()); errLog != nil {
		t.Fatalf("seed log: %v", errLog)
	}
	if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: "req-dry", KeyID: key.ID, UpstreamAccount: "a1", Provider: "claude", Model: "m",
	}); errReg != nil {
		t.Fatalf("register: %v", errReg)
	}

	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m",
		APIKey: key.ID, AuthID: "a1", ExecutorType: "ClaudeExecutor"}
	rec.Detail.InputTokens = 1000
	rec.Detail.OutputTokens = 200
	rec.Detail.TotalTokens = 1200

	result, errCharge := Charge(db, rec)
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.WalletMicro != 0 {
		t.Errorf("WalletMicro = %d, muốn 0 — key tắt tràn ví thì không có gì vào ví", result.WalletMicro)
	}
	if result.Uncovered <= 0 {
		t.Errorf("Uncovered = %d, muốn > 0 — gói cạn mà không tràn ví là phần không thu được", result.Uncovered)
	}

	if _, errSettle := Settle(db, SettleRequest{
		RequestID: "req-dry", Source: SourceHost, Shape: rec.Shape(), Record: rec,
		AttemptNo: result.AttemptNo, MoneyMoved: true, MoneyMovedMicro: result.WalletMicro,
	}); errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}

	cost, moved := settlementMoneyMoved(t, db, "req-dry")
	if cost <= 0 {
		t.Errorf("cost_micro = %d, muốn > 0 — request vẫn ĐÁNG giá", cost)
	}
	if moved != 0 {
		t.Errorf("money_moved_micro = %d, muốn 0 — không thu được đồng nào", moved)
	}
}

// HOST THAY ƯỚC LƯỢNG: chỉ hoàn đúng phần VÍ đã thu, không hoàn theo cost.
//
// Đường ước lượng (rank 1) qua cửa TỰ trừ ví một khoản. Host (rank 3) về sau
// THAY con số: cửa phải hoàn ĐÚNG khoản ví đường ước lượng đã lấy (đọc từ
// money_moved_micro), rồi Charge của host đã tự trừ số của nó. Ví ròng sau cùng =
// -số_host. Bản trước hoàn theo cost_micro của hàng ước lượng — số khác.
func TestHostSupersedeRefundsOnlyWalletActuallyMoved(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if errOverflow := db.Keys().SetOverflow(key.ID, true); errOverflow != nil {
		t.Fatalf("bật tràn ví: %v", errOverflow)
	}
	if errPrice := UpdatePrice(db, Price{Model: "m", InputPerMtok: 1_000_000,
		OutputPerMtok: 1_000_000, HoldMultiplier: 1.5}); errPrice != nil {
		t.Fatalf("giá: %v", errPrice)
	}
	// Ví dư dả, KHÔNG gói: mọi khoản đi thẳng vào ví, nên money_moved_micro đo được
	// trực tiếp bằng thay đổi số dư.
	if _, errBal := db.Users().AdjustBalance(key.UserID, 1_000_000_000, store.ReasonRecharge,
		"seed-bal", "system", key.ID); errBal != nil {
		t.Fatalf("nạp ví: %v", errBal)
	}
	start := walletBalance(t, db, key.UserID)

	const reqID = "req-super"
	// Đường ước lượng nộp số nhỏ qua cửa (rank estimated). Không hold → cửa tự trừ ví.
	estShape := Classify(RawTokens{InputTokens: 100, OutputTokens: 20, TotalTokens: 120}, ConventionIndependent)
	estRec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}
	estRes, errEst := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceEstimated, Shape: estShape, Record: estRec, AttemptNo: 0,
	})
	if errEst != nil {
		t.Fatalf("settle ước lượng: %v", errEst)
	}
	afterEst := walletBalance(t, db, key.UserID)
	walletMovedByEst := start - afterEst
	if walletMovedByEst <= 0 {
		t.Fatalf("ước lượng không trừ ví (ròng %d) — kịch bản test không thành", walletMovedByEst)
	}
	_, movedRow := settlementMoneyMoved(t, db, reqID)
	if movedRow != walletMovedByEst {
		t.Fatalf("money_moved_micro = %d nhưng ví trừ thật %d — cột không khớp thực tế",
			movedRow, walletMovedByEst)
	}
	_ = estRes

	// Host về: Charge tự trừ ví số của host, rồi Settle hoàn phần ước lượng đã lấy.
	if _, errLog := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at)
		VALUES (?, ?, 'standard', ?)`, reqID, key.ID, store.Now()); errLog != nil {
		t.Fatalf("seed log: %v", errLog)
	}
	if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: reqID, KeyID: key.ID, UpstreamAccount: "a1", Provider: "claude", Model: "m",
	}); errReg != nil {
		t.Fatalf("register: %v", errReg)
	}
	hostRec := UsageRecord{Provider: "claude", Model: "m", Alias: "m",
		APIKey: key.ID, AuthID: "a1", ExecutorType: "ClaudeExecutor"}
	hostRec.Detail.InputTokens = 5000
	hostRec.Detail.OutputTokens = 120
	hostRec.Detail.TotalTokens = 5120
	charged, errCharge := Charge(db, hostRec)
	if errCharge != nil {
		t.Fatalf("charge host: %v", errCharge)
	}
	if _, errSettle := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceHost, Shape: hostRec.Shape(), Record: hostRec,
		AttemptNo: charged.AttemptNo, MoneyMoved: true, MoneyMovedMicro: charged.WalletMicro,
	}); errSettle != nil {
		t.Fatalf("settle host: %v", errSettle)
	}

	end := walletBalance(t, db, key.UserID)
	// Ví ròng đã trừ = tiền host thật (Charge của host), vì phần ước lượng đã được
	// hoàn trọn. Không phụ thuộc cost của hàng ước lượng.
	netDebited := start - end
	if netDebited != charged.WalletMicro {
		t.Errorf("ví trừ ròng = %d, muốn = tiền host %d — hoàn không đúng phần ước lượng đã lấy",
			netDebited, charged.WalletMicro)
	}
	cost, moved := settlementMoneyMoved(t, db, reqID)
	if cost != charged.CostMicro {
		t.Errorf("cost_micro = %d, muốn = tiền host %d", cost, charged.CostMicro)
	}
	if moved != charged.WalletMicro {
		t.Errorf("money_moved_micro = %d, muốn = ví host đã trừ %d", moved, charged.WalletMicro)
	}
}
