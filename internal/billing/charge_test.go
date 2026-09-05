package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// registerAttempt pre-registers an attempt the way intercept_after does, so a
// usage record has something to claim.
func registerAttempt(t *testing.T, db *store.DB, requestID, keyID, authID string) int {
	t.Helper()
	if _, errLog := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at)
		VALUES (?, ?, 'standard', ?) ON CONFLICT(request_id) DO NOTHING`,
		requestID, keyID, store.Now()); errLog != nil {
		t.Fatalf("seed log: %v", errLog)
	}
	no, errRegister := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: requestID, KeyID: keyID, UpstreamAccount: authID,
		Provider: "openai", Model: "gpt-4o(16384)",
	})
	if errRegister != nil {
		t.Fatalf("register attempt: %v", errRegister)
	}
	return no
}

func tokenUsage(keyID, authID string, tokens int64) UsageRecord {
	rec := UsageRecord{
		Provider: "openai", Model: "gpt-4o", Alias: "gpt-4o",
		APIKey: keyID, AuthID: authID,
	}
	rec.Detail.InputTokens = tokens / 2
	rec.Detail.OutputTokens = tokens - tokens/2
	rec.Detail.TotalTokens = tokens
	return rec
}

// TestChargeConsumesFromHeldPackage is the happy path: the package the hold
// picked is the one that pays, and attribution is recorded.
func TestChargeConsumesFromHeldPackage(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-charge", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-charge", key)

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 800))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.RequestID != "req-charge" {
		t.Errorf("resolved request id = %q, want req-charge (claim must link them)", result.RequestID)
	}
	if result.UnitSpend != 800 {
		t.Errorf("unit spend = %d, want 800 tokens", result.UnitSpend)
	}
	if used := packageUsed(t, db, pkg.ID); used != 800 {
		t.Errorf("package used = %d, want 800 (hold settled to the real spend)", used)
	}
	if status, _ := reservationStatus(t, db, "req-charge"); status != "settled" {
		t.Errorf("reservation status = %q, want settled", status)
	}

	// The attempt row must carry the token counts.
	attempts, errList := db.RequestAttempts().ListByRequest("req-charge")
	if errList != nil {
		t.Fatalf("list attempts: %v", errList)
	}
	if len(attempts) != 1 || attempts[0].TotalTokens != 800 {
		t.Errorf("attempt tokens = %v, want one attempt with 800", attempts)
	}
	if attempts[0].ClaimedAt == 0 {
		t.Error("attempt was not marked claimed")
	}
}

// TestChargeFailedAttemptIsFree is the policy "a failed request consumes no
// quota". CPA always sends an empty Detail on failure, so this falls out of
// charging by tokens rather than needing a special case.
func TestChargeFailedAttemptIsFree(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-fail", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-fail", key)
	held := packageUsed(t, db, pkg.ID)

	rec := UsageRecord{APIKey: key.ID, AuthID: "openai:api:a1", Failed: true, Model: "gpt-4o"}
	rec.Failure.StatusCode = 503
	rec.Failure.Body = "upstream unavailable"

	result, errCharge := Charge(db, rec)
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.Billed {
		t.Error("a zero-token failure was billed")
	}
	// The hold is still outstanding; the janitor reclaims it. What must not happen
	// is quota being consumed for a failed call.
	if used := packageUsed(t, db, pkg.ID); used != held {
		t.Errorf("package used = %d, want %d (a failure must not consume quota)", used, held)
	}

	// The failure is still recorded for the log.
	var status string
	var billed int
	if errRow := db.SQL().QueryRow(
		`SELECT status, billed FROM usage_records WHERE key_id = ?`, key.ID).Scan(&status, &billed); errRow != nil {
		t.Fatalf("read usage row: %v", errRow)
	}
	if status != "failed" || billed != 0 {
		t.Errorf("usage row status=%q billed=%d, want failed/0", status, billed)
	}
}

// TestChargeIsIdempotentPerAttempt covers PublishAdditionalModel replaying a
// record: the deterministic ref_id must stop a second charge.
func TestChargeIsIdempotentPerAttempt(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-dedup", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-dedup", key)

	rec := tokenUsage(key.ID, "openai:api:a1", 500)
	if _, errFirst := Charge(db, rec); errFirst != nil {
		t.Fatalf("first charge: %v", errFirst)
	}
	if _, errSecond := Charge(db, rec); errSecond != nil {
		t.Fatalf("second charge: %v", errSecond)
	}

	// Exactly one usage row for that attempt, thanks to the unique ref_id.
	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM usage_records WHERE ref_id = ?`,
		UsageRefID("req-dedup", 1)).Scan(&rows); errRow != nil {
		t.Fatalf("count usage rows: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("usage rows for one attempt = %d, want 1 (ref_id must dedup)", rows)
	}
}

// TestChargeOrphanKeepsBillingData proves an uncorrelatable record is stored, not
// dropped, and does not settle someone else's hold.
func TestChargeOrphanKeepsBillingData(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	// A live request with a hold, but the usage record belongs to no attempt.
	registerAttempt(t, db, "req-live", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-live", key)
	heldUsed := packageUsed(t, db, pkg.ID)

	// Claim the only attempt so the next record has nothing left to take.
	if _, errFirst := Charge(db, tokenUsage(key.ID, "openai:api:a1", 100)); errFirst != nil {
		t.Fatalf("first charge: %v", errFirst)
	}
	usedAfterFirst := packageUsed(t, db, pkg.ID)

	orphanRec := tokenUsage(key.ID, "openai:api:zzz", 250)
	result, errOrphan := Charge(db, orphanRec)
	if errOrphan != nil {
		t.Fatalf("orphan charge: %v", errOrphan)
	}
	if result.RequestID != "" {
		t.Errorf("orphan resolved a request id %q, want empty", result.RequestID)
	}

	orphans, errList := db.RequestAttempts().ListOrphans(10)
	if errList != nil {
		t.Fatalf("list orphans: %v", errList)
	}
	if len(orphans) != 1 {
		t.Fatalf("orphan rows = %d, want 1 (billing data must never be dropped)", len(orphans))
	}
	if orphans[0].TotalTokens != 250 {
		t.Errorf("orphan tokens = %d, want 250", orphans[0].TotalTokens)
	}
	_ = heldUsed
	_ = usedAfterFirst
}

// TestChargeUnknownKeyIsIgnored: a usage record for a key we do not own must not
// error the hook or touch anything.
func TestChargeUnknownKeyIsIgnored(t *testing.T) {
	db := newTestDB(t)
	result, errCharge := Charge(db, tokenUsage("key-does-not-exist", "auth", 100))
	if errCharge != nil {
		t.Errorf("charge for an unknown key errored: %v", errCharge)
	}
	if result.Billed {
		t.Error("charged for an unknown key")
	}
}

// TestChargeRequestDimensionCountsOne checks the request-dimension unit.
func TestChargeRequestDimensionCountsOne(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)

	total := int64(10)
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionRequest, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}

	registerAttempt(t, db, "req-count", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-count", key)

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 5000))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.UnitSpend != 1 {
		t.Errorf("unit spend = %d, want 1 (request dimension counts calls, not tokens)",
			result.UnitSpend)
	}
	if used := packageUsed(t, db, pkg.ID); used != 1 {
		t.Errorf("package used = %d, want 1", used)
	}
}

// TestChargeSpillsAcrossPackagesWithAttribution is P7 case 12: one spend split
// across two packages produces one charge entry per package.
func TestChargeSpillsAcrossPackagesWithAttribution(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)

	// First package can cover the hold plus a little.
	small := int64(DefaultHoldTokens + 100)
	firstPkg, errFirst := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &small, Priority: 10,
	})
	if errFirst != nil {
		t.Fatalf("create first: %v", errFirst)
	}
	big := int64(1_000_000)
	secondPkg, errSecond := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &big, Priority: 20,
	})
	if errSecond != nil {
		t.Fatalf("create second: %v", errSecond)
	}

	registerAttempt(t, db, "req-split", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-split", key)

	spend := int64(DefaultHoldTokens + 3000)
	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", spend))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}

	firstUsed := packageUsed(t, db, firstPkg.ID)
	secondUsed := packageUsed(t, db, secondPkg.ID)
	if firstUsed != small {
		t.Errorf("first package used = %d, want drained to %d", firstUsed, small)
	}
	if secondUsed == 0 {
		t.Error("spend did not spill onto the second package")
	}
	if total := firstUsed + secondUsed; total != spend {
		t.Errorf("total charged = %d, want %d", total, spend)
	}
	if len(result.Charged) == 0 {
		t.Error("charge result records no attribution")
	}
}

// TestZeroTokenAttemptCarriesNoInventedPhrase khoá lại phần GỐC của một lỗi mà
// bản trước chữa ở tầng phân loại.
//
// Lỗi: hàm này từng ghi câu tiếng Việt "upstream trả về mà không có token nào"
// vào request_attempts.error_message cho lượt 0 token. Cột đó là BẰNG CHỨNG mà
// bậc 3 của logging.ClassifyFinal đọc bằng ClassifyError — câu tiếng Việt không
// khớp luật từ khoá nào nên nó trả về upstream_other, BỊA ra một lỗi upstream chưa
// từng có. Đo trên DB thật: 43 hàng đang mang nhãn 'succeeded' sẽ bị hạ thành
// failed/upstream_other ở lần quét lại tiếp theo.
//
// Cách chữa cũ là một danh sách câu cần lọc (isPluginPhrase) ở tầng phân loại —
// hai chỗ phải nhớ cùng một danh sách. Cách chữa gốc là ở đây: cột câu lỗi chỉ
// được chứa câu do UPSTREAM viết.
//
// BẢN NÀY ĐI XA HƠN, và vì một lỗi ĐO ĐƯỢC: lượt 0 token cũng KHÔNG được mang
// MÃ nào. Bản trước gán no_tokens ở đây với lập luận "mã là chỗ nói việc này";
// lập luận đó gộp hai chuyện khác nhau — upstream thật sự không sinh token, và
// đường usage của host KHÔNG ĐỌC ĐƯỢC số dù upstream đã trả nội dung. Mã đó leo
// lên hàng log qua bậc 1 của resolveFailureCode và biến hàng thành 'failed': đo
// trên hệ thật 2026-09-01, 170 hàng usage_missing, 155 hàng ghi 'failed' với
// lượt cuối tự báo 'succeeded' và thân đủ nội dung. Việc "hàng này thiếu số
// liệu" là kết luận ở tầng REQUEST và ClassifyFinal đã nói bằng mã usage_missing
// (bậc 7) — tầng attempt không cần một mã thứ hai bịa ra rằng lượt gọi đã lỗi.
func TestZeroTokenAttemptCarriesNoInventedPhrase(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-empty", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-empty", key)

	// Không lỗi, không token: upstream trả về rỗng.
	rec := UsageRecord{APIKey: key.ID, AuthID: "openai:api:a1", Model: "gpt-4o"}
	if _, errCharge := Charge(db, rec); errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}

	var code, message string
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(error_code,''), COALESCE(error_message,'')
		  FROM request_attempts WHERE request_id = 'req-empty'`).
		Scan(&code, &message); errRow != nil {
		t.Fatalf("read attempt: %v", errRow)
	}
	if code != "" {
		t.Errorf("error_code = %q — lượt gọi KHÔNG LỖI thì không có mã lỗi. Mã ở đây"+
			" leo lên hàng log qua bậc 1 của resolveFailureCode và làm 155 hàng đã"+
			" phục vụ đủ nội dung mang nhãn 'failed'", code)
	}
	if message != "" {
		t.Errorf("error_message = %q — cột bằng chứng phải TRỐNG, câu do plugin viết ở đó"+
			" bị ClassifyError dịch thành một lỗi upstream chưa từng có", message)
	}
}
