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

func settlementMoneyMoved(t *testing.T, db *store.DB, requestID string) (cost, moved int64) {
	t.Helper()
	if errRow := db.SQL().QueryRow(
		`SELECT cost_micro, money_moved_micro FROM request_settlements WHERE request_id = ?`,
		requestID).Scan(&cost, &moved); errRow != nil {
		t.Fatalf("đọc settlement %s: %v", requestID, errRow)
	}
	return cost, moved
}

// GÓI CẠN + TẮT TRÀN VÍ: Charge thu 0, không lén trừ ví.
//
// Đây là P1-1/P1-5: nếu gói không phủ nổi và key tắt tràn ví, Charge phải thu được
// 0 (WalletMicro = 0) và báo phần không phủ (Uncovered > 0) — không có đồng nào vào
// ví. Vế soi gương ở đường tự đọc là TestSelfReadCreditRespectsOverflowFlag.
func TestChargeRecordsZeroWalletWhenNothingCollected(t *testing.T) {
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
}
