package plans

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh những luật đã trả giá để biết, chứ không canh chữ ký hàm:
// phép VÀ trong một nhóm, dự phòng giữa các nhóm, hai nghĩa khác nhau của
// "không có trần" và "trần 0", thứ tự bốn câu của MarkStates, vế hồi sinh của
// phép hoàn, mốc neo của chu kỳ, trần dưới sức ép song song, và bất biến của sổ.

const hourMillis = int64(3600 * 1000)

func newTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// seedKey dựng một người dùng và một key thật, vì key_packages có khoá ngoại
// tới cả hai và vì Eligible lọc theo sự tồn tại của key.
func seedKey(t *testing.T, db *store.DB, keyID string) string {
	t.Helper()
	userID := "user_" + keyID
	now := store.Now()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO users (id, username, referral_code, created_at)
		VALUES (?, ?, ?, ?)`, userID, "u-"+keyID, "ref-"+keyID, now); errExec != nil {
		t.Fatalf("thêm người dùng: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		keyID, userID, "hash-"+keyID, []byte("cipher"), []byte("nonce"), now, now); errExec != nil {
		t.Fatalf("thêm key: %v", errExec)
	}
	return userID
}

func amount(value int64) *int64 { return &value }

func attachGroup(t *testing.T, db *store.DB, keyID, userID, mode string, priority int, lines ...Line) Group {
	t.Helper()
	group, errAttach := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, QuotaMode: mode,
		GroupPriority: priority, Lines: lines, CreatedBy: "kiểm thử",
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	return group
}

// lineOf tìm dòng theo đơn vị đo trong một nhóm.
func lineOf(t *testing.T, group Group, dimension string) KeyPackage {
	t.Helper()
	for _, member := range group.Members {
		if member.Dimension == dimension {
			return member
		}
	}
	t.Fatalf("nhóm %s không có dòng %s", group.ID, dimension)
	return KeyPackage{}
}

func mustConsume(t *testing.T, db *store.DB, keyPackageID string, want int64) int64 {
	t.Helper()
	taken, errConsume := Consume(db, keyPackageID, want)
	if errConsume != nil {
		t.Fatalf("trừ hạn mức: %v", errConsume)
	}
	return taken
}

func mustLoad(t *testing.T, db *store.DB, keyPackageID string) KeyPackage {
	t.Helper()
	row, errLoad := ByID(db, keyPackageID)
	if errLoad != nil {
		t.Fatalf("đọc dòng hạn mức: %v", errLoad)
	}
	return row
}

// TestGroupIsAndGated canh phép VÀ: một dòng cạn là cả nhóm chặn, dù các dòng
// khác còn nguyên.
func TestGroupIsAndGated(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_and")
	group := attachGroup(t, db, "key_and", userID, ModeLifetime, DefaultPriority,
		Line{Dimension: DimensionToken, TotalAmount: amount(100000)},
		Line{Dimension: DimensionRequest, TotalAmount: amount(2)},
	)

	requestLine := lineOf(t, group, DimensionRequest)
	if taken := mustConsume(t, db, requestLine.ID, 2); taken != 2 {
		t.Fatalf("trừ được %d, mong 2", taken)
	}
	now := store.Now()
	if errMark := MarkStates(db, "key_and", now); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}

	chain, errChain := Chain(db, "key_and")
	if errChain != nil {
		t.Fatalf("đọc chuỗi: %v", errChain)
	}
	if len(chain) != 1 {
		t.Fatalf("có %d nhóm, mong 1", len(chain))
	}
	blocking := chain[0].BlockingLine(now)
	if blocking == nil {
		t.Fatal("nhóm còn phục vụ được, trong khi dòng request đã cạn")
	}
	if blocking.Dimension != DimensionRequest {
		t.Fatalf("dòng chặn là %s, mong %s", blocking.Dimension, DimensionRequest)
	}
	// Dòng token còn nguyên, và đó chính là điểm của phép VÀ: nó không cứu nổi
	// nhóm.
	tokenLine := mustLoad(t, db, lineOf(t, group, DimensionToken).ID)
	if !tokenLine.HasRoomAt(store.Now()) {
		t.Fatal("dòng token đáng lẽ vẫn còn chỗ")
	}
	eligible, errEligible := EligibleChain(db, "key_and", now)
	if errEligible != nil {
		t.Fatalf("lọc nhóm còn dùng được: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Fatalf("còn %d nhóm dùng được, mong 0", len(eligible))
	}
}

// TestFallbackToNextGroup canh dự phòng: nhóm cạn thì key rơi xuống nhóm kế
// theo group_priority, và key chưa bị chặn.
func TestFallbackToNextGroup(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_chain")
	first := attachGroup(t, db, "key_chain", userID, ModeLifetime, 1,
		Line{Dimension: DimensionRequest, TotalAmount: amount(1)})
	second := attachGroup(t, db, "key_chain", userID, ModeLifetime, 2,
		Line{Dimension: DimensionRequest, TotalAmount: amount(10)})

	if taken := mustConsume(t, db, lineOf(t, first, DimensionRequest).ID, 1); taken != 1 {
		t.Fatalf("trừ được %d, mong 1", taken)
	}
	now := store.Now()
	if errMark := MarkStates(db, "key_chain", now); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}

	eligible, errEligible := EligibleChain(db, "key_chain", now)
	if errEligible != nil {
		t.Fatalf("lọc nhóm còn dùng được: %v", errEligible)
	}
	if len(eligible) != 1 || eligible[0].ID != second.ID {
		t.Fatalf("nhóm phục vụ kế tiếp sai: %+v", eligible)
	}

	view, errView := BuildView(db, KeyFacts{ID: "key_chain", Status: "active", ExpiresAt: -1}, now)
	if errView != nil {
		t.Fatalf("dựng bề mặt đọc: %v", errView)
	}
	// Chỉ cần một nhóm còn phục vụ được là key vẫn "Đang dùng".
	if view.State != StateActive {
		t.Fatalf("trạng thái key là %q, mong %q", view.State, StateActive)
	}
	if view.ServingPlan != second.ID {
		t.Fatalf("gói đang phục vụ là %q, mong %q", view.ServingPlan, second.ID)
	}
	if len(view.Plans) != 2 || view.Plans[0].State != PlanExhausted {
		t.Fatalf("chuỗi hiển thị sai: %+v", view.Plans)
	}
}

// TestUnlimitedIsNotBlocked canh hai nghĩa khác nhau: nil là không giới hạn, 0
// là chặn hẳn.
func TestUnlimitedIsNotBlocked(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_null")
	unlimited := attachGroup(t, db, "key_null", userID, ModeLifetime, 1,
		Line{Dimension: DimensionToken, TotalAmount: nil})
	blocked := attachGroup(t, db, "key_null", userID, ModeLifetime, 2,
		Line{Dimension: DimensionToken, TotalAmount: amount(0)})

	unlimitedLine := lineOf(t, unlimited, DimensionToken)
	if taken := mustConsume(t, db, unlimitedLine.ID, 9_000_000); taken != 9_000_000 {
		t.Fatalf("dòng không giới hạn trừ được %d, mong trừ thẳng", taken)
	}
	blockedLine := lineOf(t, blocked, DimensionToken)
	if taken := mustConsume(t, db, blockedLine.ID, 1); taken != 0 {
		t.Fatalf("dòng trần 0 trừ được %d, mong 0", taken)
	}

	now := store.Now()
	if errMark := MarkStates(db, "key_null", now); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}
	eligible, errEligible := EligibleChain(db, "key_null", now)
	if errEligible != nil {
		t.Fatalf("lọc nhóm còn dùng được: %v", errEligible)
	}
	if len(eligible) != 1 || eligible[0].ID != unlimited.ID {
		t.Fatalf("nhóm còn dùng được sai: %+v", eligible)
	}
	if !eligible[0].AllUnlimited() {
		t.Fatal("nhóm không giới hạn đáng lẽ báo AllUnlimited")
	}

	lines, errLines := Eligible(db, "key_null", now)
	if errLines != nil {
		t.Fatalf("lọc dòng còn dùng được: %v", errLines)
	}
	if len(lines) != 1 || lines[0].ID != unlimitedLine.ID {
		t.Fatalf("dòng còn dùng được sai: %+v", lines)
	}
}

// TestMarkStatesRevivesBeforeExpiring canh thứ tự: câu hồi sinh chạy trước, và
// ba câu sau xét lại NGAY hàng vừa hồi sinh, nên một dòng quá hạn chót ra khỏi
// MarkStates là 'expired' chứ không phải 'active'.
func TestMarkStatesRevivesBeforeExpiring(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_order")
	now := store.Now()
	group := attachGroup(t, db, "key_order", userID, ModeLifetime, 1,
		Line{Dimension: DimensionRequest, TotalAmount: amount(10)})
	line := lineOf(t, group, DimensionRequest)

	// Dựng lại đúng thế mắc kẹt của bản cũ: còn chỗ nhưng vẫn mang dấu cạn.
	if taken := mustConsume(t, db, line.ID, 4); taken != 4 {
		t.Fatalf("trừ được %d, mong 4", taken)
	}
	if errStatus := SetStatus(db, line.ID, StatusExhausted); errStatus != nil {
		t.Fatalf("đóng dấu cạn: %v", errStatus)
	}
	// Hạn chót lùi về quá khứ. Dòng đang 'exhausted' nên SetPlanDeadline không
	// hồi sinh nó, đúng thứ ta cần để đo thứ tự của MarkStates.
	if errExtend := SetPlanDeadline(db, "key_order", group.ID, now-hourMillis, "admin"); errExtend != nil {
		t.Fatalf("dời hạn chót: %v", errExtend)
	}

	if errMark := MarkStates(db, "key_order", now); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}
	after := mustLoad(t, db, line.ID)
	if after.Status != StatusExpired {
		t.Fatalf("trạng thái là %q, mong %q — câu hồi sinh chạy trước nhưng câu hết hạn phải xét lại ngay",
			after.Status, StatusExpired)
	}
}

// TestRefundRevivesPackage canh vế hồi sinh của phép hoàn. Thiếu vế này thì một
// gói còn chỗ vẫn nằm 'exhausted' vĩnh viễn, đúng lỗi đã đo được ở bản cũ.
func TestRefundRevivesPackage(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_refund")
	group := attachGroup(t, db, "key_refund", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(3000)})
	line := lineOf(t, group, DimensionCredit)

	// Giữ chỗ theo ước lượng lớn hơn phần thật, đúng đường đi của một request.
	if taken := mustConsume(t, db, line.ID, 5000); taken != 3000 {
		t.Fatalf("trừ được %d, mong cắt xuống 3000", taken)
	}
	now := store.Now()
	if errMark := MarkStates(db, "key_refund", now); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}
	if status := mustLoad(t, db, line.ID).Status; status != StatusExhausted {
		t.Fatalf("trạng thái sau khi chạm trần là %q, mong %q", status, StatusExhausted)
	}

	if errRefund := Refund(db, line.ID, 2180); errRefund != nil {
		t.Fatalf("hoàn hạn mức: %v", errRefund)
	}
	after := mustLoad(t, db, line.ID)
	if after.Status != StatusActive {
		t.Fatalf("trạng thái sau khi hoàn là %q, mong %q", after.Status, StatusActive)
	}
	if after.EffectiveUsed(store.Now()) != 820 || after.RemainingAt(store.Now()) != 2180 {
		t.Fatalf("đã dùng %d còn lại %d, mong 820 và 2180", after.EffectiveUsed(store.Now()), after.RemainingAt(store.Now()))
	}
	eligible, errEligible := EligibleChain(db, "key_refund", store.Now())
	if errEligible != nil {
		t.Fatalf("lọc nhóm còn dùng được: %v", errEligible)
	}
	if len(eligible) != 1 {
		t.Fatal("gói còn 2180/3000 phải phục vụ lại được")
	}
}

// TestRenewAnchorsToOldCycleEnd canh mốc neo: chu kỳ mới bắt đầu ở cycle_end
// CŨ, không ở thời điểm hiện tại, nên dãy cửa sổ liền mạch.
func TestRenewAnchorsToOldCycleEnd(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_cycle")
	group := attachGroup(t, db, "key_cycle", userID, ModeRolling, 1,
		Line{Dimension: DimensionToken, TotalAmount: amount(100), WindowHours: 5})
	line := lineOf(t, group, DimensionToken)
	span := int64(5) * hourMillis
	firstEnd := line.CycleEnd

	if taken := mustConsume(t, db, line.ID, 100); taken != 100 {
		t.Fatalf("trừ được %d, mong 100", taken)
	}
	renewed, errRenew := RenewCAS(db, line.ID, firstEnd)
	if errRenew != nil {
		t.Fatalf("làm mới chu kỳ: %v", errRenew)
	}
	if !renewed {
		t.Fatal("so-sánh-rồi-đổi phải thắng ở lần đầu")
	}
	after := mustLoad(t, db, line.ID)
	if after.CycleStart != firstEnd || after.CycleEnd != firstEnd+span {
		t.Fatalf("chu kỳ mới là [%d, %d], mong [%d, %d]",
			after.CycleStart, after.CycleEnd, firstEnd, firstEnd+span)
	}
	if after.EffectiveUsed(store.Now()) != 0 || after.Status != StatusActive {
		t.Fatalf("sau khi làm mới: đã dùng %d trạng thái %q", after.EffectiveUsed(store.Now()), after.Status)
	}
	// Lần thử thứ hai với cùng mốc cũ phải thua: đó là điều giữ cho nhiều luồng
	// cùng làm mới không cộng dồn nhiều cửa sổ.
	again, errAgain := RenewCAS(db, line.ID, firstEnd)
	if errAgain != nil {
		t.Fatalf("làm mới lần hai: %v", errAgain)
	}
	if again {
		t.Fatal("so-sánh-rồi-đổi phải thua khi mốc đã đổi")
	}

	// Bỏ quên nhiều cửa sổ: RenewDue đẩy liên tiếp cho tới khi phủ được now, và
	// mọi mốc vẫn nằm đúng trên dãy cũ.
	future := firstEnd + 4*span + hourMillis
	if errDue := RenewDue(db, "key_cycle", future); errDue != nil {
		t.Fatalf("làm mới các dòng tới hạn: %v", errDue)
	}
	caught := mustLoad(t, db, line.ID)
	if (caught.CycleEnd-firstEnd)%span != 0 {
		t.Fatalf("cycle_end %d rơi ra ngoài dãy neo vào %d bước %d",
			caught.CycleEnd, firstEnd, span)
	}
	if caught.CycleEnd <= future || caught.CycleStart > future {
		t.Fatalf("chu kỳ [%d, %d] không phủ được mốc %d",
			caught.CycleStart, caught.CycleEnd, future)
	}
}

// TestConcurrentConsumeNeverExceedsTotal canh vế trần nằm trong chính câu cập
// nhật: hai lần trừ song song không cách nào cùng đẩy vượt trần.
func TestConcurrentConsumeNeverExceedsTotal(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_race")
	group := attachGroup(t, db, "key_race", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(100)})
	line := lineOf(t, group, DimensionCredit)

	var wait sync.WaitGroup
	taken := make([]int64, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func(at int) {
			defer wait.Done()
			errs[at] = db.Tx(func(tx *sql.Tx) error {
				got, errConsume := ConsumeTx(tx, line.ID, 60)
				taken[at] = got
				return errConsume
			})
		}(i)
	}
	wait.Wait()
	for at, err := range errs {
		if err != nil {
			t.Fatalf("luồng %d: %v", at, err)
		}
	}
	if total := taken[0] + taken[1]; total != 100 {
		t.Fatalf("hai luồng trừ tổng %d (%d và %d), mong đúng 100",
			total, taken[0], taken[1])
	}
	after := mustLoad(t, db, line.ID)
	if after.EffectiveUsed(store.Now()) != 100 {
		t.Fatalf("đã dùng %d, mong 100 — trần bị vượt", after.EffectiveUsed(store.Now()))
	}
}

// TestTxVariantsSeeUncommittedWork canh đúng điều mà đường tính tiền lo: bản
// chạy TRONG giao dịch thấy phần vừa trừ, còn bản đọc qua hồ kết nối thì không.
//
// Đây là lý do tồn tại của EligibleChainTx và MarkStatesTx. Dùng nhầm bản
// thường ở giữa một giao dịch thì phép tràn sang nhóm kế tính trên số cũ, và
// key tiêu quá tay đúng bằng phần vừa trừ.
func TestTxVariantsSeeUncommittedWork(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_tx")
	group := attachGroup(t, db, "key_tx", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(100)})
	line := lineOf(t, group, DimensionCredit)
	now := store.Now()

	errTx := db.Tx(func(tx *sql.Tx) error {
		taken, errConsume := ConsumeTx(tx, line.ID, 100)
		if errConsume != nil {
			return errConsume
		}
		if taken != 100 {
			t.Fatalf("trừ được %d, mong 100", taken)
		}

		inside, errInside := EligibleChainTx(tx, "key_tx", now)
		if errInside != nil {
			return errInside
		}
		if len(inside) != 0 {
			t.Fatalf("trong giao dịch còn %d nhóm dùng được, mong 0 — phần vừa trừ phải thấy được", len(inside))
		}

		// Cùng lúc đó, đường đọc qua hồ kết nối lấy một kết nối KHÁC và vẫn
		// thấy ảnh chụp trước giao dịch. Không phải lỗi của nó; đó chính là lý
		// do người gọi đang giữ khoá ghi không được dùng bản này.
		outside, errOutside := EligibleChain(db, "key_tx", now)
		if errOutside != nil {
			return errOutside
		}
		if len(outside) != 1 {
			t.Fatalf("ngoài giao dịch thấy %d nhóm dùng được, mong 1 (ảnh chụp cũ)", len(outside))
		}

		// Câu ghi của MarkStates cũng phải chạy trên chính giao dịch này; qua
		// kết nối khác nó sẽ chờ khoá ghi rồi hỏng SQLITE_BUSY.
		if errMark := MarkStatesTx(tx, "key_tx", now); errMark != nil {
			return errMark
		}
		rows, errRows := ListTx(tx, "key_tx")
		if errRows != nil {
			return errRows
		}
		if len(rows) != 1 || rows[0].Status != StatusExhausted {
			t.Fatalf("trạng thái trong giao dịch: %+v, mong %q", rows, StatusExhausted)
		}
		return nil
	})
	if errTx != nil {
		t.Fatalf("giao dịch: %v", errTx)
	}

	// Sau khi kết, hai đường nói cùng một điều.
	after, errAfter := EligibleChain(db, "key_tx", now)
	if errAfter != nil {
		t.Fatalf("lọc nhóm còn dùng được: %v", errAfter)
	}
	if len(after) != 0 {
		t.Fatalf("sau khi kết còn %d nhóm dùng được, mong 0", len(after))
	}
	if status := mustLoad(t, db, line.ID).Status; status != StatusExhausted {
		t.Fatalf("trạng thái sau khi kết là %q, mong %q", status, StatusExhausted)
	}
}

// TestLedgerMatchesUsedAmount canh bất biến của sổ: mọi thay đổi để lại một
// dòng, và tổng delta của các lý do thuộc trục "đã dùng" bằng đúng used_amount.
func TestLedgerMatchesUsedAmount(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_ledger")
	group := attachGroup(t, db, "key_ledger", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	line := lineOf(t, group, DimensionCredit)

	if taken := mustConsume(t, db, line.ID, 900); taken != 900 {
		t.Fatalf("trừ được %d, mong 900", taken)
	}
	if errRefund := Refund(db, line.ID, 400); errRefund != nil {
		t.Fatalf("hoàn hạn mức: %v", errRefund)
	}
	if errSettle := db.Tx(func(tx *sql.Tx) error {
		_, errMove := MoveQuota(tx, MoveInput{
			KeyPackageID: line.ID, RequestID: "req-1",
			Action: ActionSettle, Delta: 120, Actor: "cổng chốt",
		})
		return errMove
	}); errSettle != nil {
		t.Fatalf("chốt thêm: %v", errSettle)
	}
	if errReplenish := Replenish(db, line.ID, 500, "admin"); errReplenish != nil {
		t.Fatalf("nạp thêm trần: %v", errReplenish)
	}

	entries, errLedger := Ledger(db, line.ID, 0)
	if errLedger != nil {
		t.Fatalf("đọc sổ: %v", errLedger)
	}
	if len(entries) != 4 {
		t.Fatalf("sổ có %d dòng, mong 4 (giữ chỗ, hoàn, chốt, nạp thêm)", len(entries))
	}

	after := mustLoad(t, db, line.ID)
	var sumUsed int64
	for _, entry := range entries {
		if AffectsUsed(entry.Action) {
			sumUsed += entry.Delta
		}
	}
	if sumUsed != after.EffectiveUsed(store.Now()) {
		t.Fatalf("tổng delta trục đã dùng là %d, trong khi used_amount là %d",
			sumUsed, after.EffectiveUsed(store.Now()))
	}
	if after.EffectiveUsed(store.Now()) != 620 {
		t.Fatalf("đã dùng %d, mong 620", after.EffectiveUsed(store.Now()))
	}
	if after.TotalAmount == nil || *after.TotalAmount != 1500 {
		t.Fatalf("trần sau khi nạp thêm: %v, mong 1500", after.TotalAmount)
	}
	// Dòng sổ mới nhất phải nói đúng phần đã dùng tại thời điểm ghi.
	if entries[0].Action != ActionAdminReplenish || entries[0].UsedAfter != 620 {
		t.Fatalf("dòng sổ mới nhất sai: %+v", entries[0])
	}

	// Reset đi qua đúng cùng một cửa, nên nó cũng để lại dòng sổ và giữ bất biến.
	if errReset := Reset(db, line.ID, "admin"); errReset != nil {
		t.Fatalf("đưa phần đã dùng về 0: %v", errReset)
	}
	entries, errLedger = Ledger(db, line.ID, 0)
	if errLedger != nil {
		t.Fatalf("đọc lại sổ: %v", errLedger)
	}
	sumUsed = 0
	for _, entry := range entries {
		if AffectsUsed(entry.Action) {
			sumUsed += entry.Delta
		}
	}
	reset := mustLoad(t, db, line.ID)
	if reset.EffectiveUsed(store.Now()) != 0 || sumUsed != 0 {
		t.Fatalf("sau khi đưa về 0: đã dùng %d, tổng delta %d", reset.EffectiveUsed(store.Now()), sumUsed)
	}
}

// TestRollingWithoutWindowIsInvalidAssignment canh nhãn: một dòng rolling không
// có chu kỳ là gán sai, không phải hết hạn mức — nói sai sẽ khiến chủ key ngồi
// chờ một lần làm mới không bao giờ tới.
func TestRollingWithoutWindowIsInvalidAssignment(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_invalid")

	// Attach từ chối hình dạng này, nên nó chỉ tới được từ dữ liệu cũ; dựng
	// thẳng hàng để đo đúng đường mà bề mặt đọc phải chịu.
	if _, errAttach := Attach(db, AttachInput{
		KeyID: "key_invalid", UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{{Dimension: DimensionToken, TotalAmount: amount(10)}},
	}); errAttach == nil {
		t.Fatal("gắn dòng rolling không chu kỳ đáng lẽ bị từ chối")
	}

	now := store.Now()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority,
			quota_mode, dimension, total_amount, used_amount, window_hours,
			cycle_start, cycle_end, valid_until, status, created_at, updated_at)
		VALUES ('kpkg_legacy', 'key_invalid', ?, 'grp_legacy', 1, 'rolling',
			'token', 10, 10, 0, 0, 0, -1, 'active', ?, ?)`,
		userID, now, now); errExec != nil {
		t.Fatalf("dựng hàng dữ liệu cũ: %v", errExec)
	}

	view, errView := BuildView(db, KeyFacts{ID: "key_invalid", Status: "active", ExpiresAt: -1}, now)
	if errView != nil {
		t.Fatalf("dựng bề mặt đọc: %v", errView)
	}
	if len(view.Plans) != 1 || view.Plans[0].State != StateInvalidAssignment {
		t.Fatalf("trạng thái gói là %+v, mong %q", view.Plans, StateInvalidAssignment)
	}
	if view.State != StateInvalidAssignment {
		t.Fatalf("trạng thái key là %q, mong %q", view.State, StateInvalidAssignment)
	}
}

// TestKeyLifecycleWinsOverQuota canh thứ tự suy: vòng đời của key thắng hạn
// mức, kể cả khi mọi gói còn nguyên.
func TestKeyLifecycleWinsOverQuota(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_life")
	attachGroup(t, db, "key_life", userID, ModeLifetime, 1,
		Line{Dimension: DimensionToken, TotalAmount: amount(1000)})
	now := store.Now()

	banned, errBanned := BuildView(db, KeyFacts{ID: "key_life", Status: "banned", ExpiresAt: -1}, now)
	if errBanned != nil {
		t.Fatalf("dựng bề mặt đọc: %v", errBanned)
	}
	if banned.State != StateRevoked {
		t.Fatalf("key bị cấm hiện %q, mong %q", banned.State, StateRevoked)
	}
	expired, errExpired := BuildView(db,
		KeyFacts{ID: "key_life", Status: "active", ExpiresAt: now - hourMillis}, now)
	if errExpired != nil {
		t.Fatalf("dựng bề mặt đọc: %v", errExpired)
	}
	if expired.State != StateExpired {
		t.Fatalf("key quá hạn hiện %q, mong %q", expired.State, StateExpired)
	}
}

// TestPackageCatalogValidation canh các luật của danh mục: trần 12 dòng, chu kỳ
// trong khoảng, đơn vị hợp lệ, và không trùng (chu kỳ, đơn vị).
func TestPackageCatalogValidation(t *testing.T) {
	db := newTestDB(t)
	pkg, errCreate := CreatePackage(db, Package{
		Name: "Gói thử", PriceCredit: 100, DurationDays: 30,
		AllowedModels: []string{"claude-opus-5"}, RPM: 60, Visible: true,
	})
	if errCreate != nil {
		t.Fatalf("thêm gói: %v", errCreate)
	}
	if len(pkg.AllowedModels) != 1 || !pkg.Visible {
		t.Fatalf("gói đọc lại sai: %+v", pkg)
	}

	tooMany := make([]Window, 0, MaxLines+1)
	for i := 0; i <= MaxLines; i++ {
		tooMany = append(tooMany, Window{
			WindowHours: int64(i + 1), Dimension: DimensionToken, TotalAmount: amount(1),
		})
	}
	if errReplace := ReplaceWindows(db, pkg.ID, tooMany); errReplace == nil {
		t.Fatalf("%d dòng đáng lẽ bị từ chối", len(tooMany))
	}
	if errReplace := ReplaceWindows(db, pkg.ID, []Window{
		{WindowHours: MaxWindowHours + 1, Dimension: DimensionToken},
	}); errReplace == nil {
		t.Fatal("chu kỳ quá mười năm đáng lẽ bị từ chối")
	}
	if errReplace := ReplaceWindows(db, pkg.ID, []Window{
		{WindowHours: 5, Dimension: "bananas"},
	}); errReplace == nil {
		t.Fatal("đơn vị lạ đáng lẽ bị từ chối")
	}
	if errReplace := ReplaceWindows(db, pkg.ID, []Window{
		{WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(1)},
		{WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(2)},
	}); errReplace == nil {
		t.Fatal("hai dòng cùng (chu kỳ, đơn vị) đáng lẽ bị từ chối")
	}

	// Hình dạng được phép: cùng chu kỳ, khác đơn vị; và một chu kỳ không nằm
	// trong bất kỳ danh sách dựng sẵn nào.
	if errReplace := ReplaceWindows(db, pkg.ID, []Window{
		{WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(100000)},
		{WindowHours: 5, Dimension: DimensionRequest, TotalAmount: amount(20)},
		{WindowHours: 90 * 24, Dimension: DimensionCredit, TotalAmount: nil},
		{WindowHours: 0, Dimension: DimensionToken, TotalAmount: amount(9)},
	}); errReplace != nil {
		t.Fatalf("bộ dòng hợp lệ bị từ chối: %v", errReplace)
	}
	windows, errList := ListWindows(db, pkg.ID)
	if errList != nil {
		t.Fatalf("đọc dòng hạn mức: %v", errList)
	}
	if len(windows) != 4 {
		t.Fatalf("có %d dòng, mong 4", len(windows))
	}
	for _, window := range windows {
		if window.WindowHours == 90*24 && window.TotalAmount != nil {
			t.Fatal("dòng không giới hạn đọc lại thành có trần")
		}
	}
}

// TestSetGroupPriorityMovesWholeGroup canh việc xếp lại thứ tự ghi cả nhóm: một
// nhóm có các thành viên nói hai con số khác nhau sẽ sắp xếp không đoán được.
func TestSetGroupPriorityMovesWholeGroup(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_order2")
	first := attachGroup(t, db, "key_order2", userID, ModeLifetime, 1,
		Line{Dimension: DimensionToken, TotalAmount: amount(10)},
		Line{Dimension: DimensionRequest, TotalAmount: amount(10)})
	second := attachGroup(t, db, "key_order2", userID, ModeLifetime, 2,
		Line{Dimension: DimensionToken, TotalAmount: amount(10)})

	if errPriority := SetGroupPriority(db, "key_order2", first.ID, 9); errPriority != nil {
		t.Fatalf("đổi thứ tự gói: %v", errPriority)
	}
	chain, errChain := Chain(db, "key_order2")
	if errChain != nil {
		t.Fatalf("đọc chuỗi: %v", errChain)
	}
	if len(chain) != 2 || chain[0].ID != second.ID || chain[1].ID != first.ID {
		t.Fatalf("thứ tự chuỗi sai: %+v", chain)
	}
	for _, member := range chain[1].Members {
		if member.GroupPriority != 9 {
			t.Fatalf("thành viên %s mang thứ tự %d, mong 9", member.ID, member.GroupPriority)
		}
	}

	// Gỡ nhóm đầu thì nó rời khỏi chuỗi nhưng hàng vẫn còn để đọc lịch sử.
	if errRemove := Remove(db, "key_order2", first.ID); errRemove != nil {
		t.Fatalf("gỡ gói: %v", errRemove)
	}
	chain, errChain = Chain(db, "key_order2")
	if errChain != nil {
		t.Fatalf("đọc lại chuỗi: %v", errChain)
	}
	if len(chain) != 1 || chain[0].ID != second.ID {
		t.Fatalf("chuỗi sau khi gỡ sai: %+v", chain)
	}
	rows, errList := List(db, "key_order2")
	if errList != nil {
		t.Fatalf("liệt kê dòng: %v", errList)
	}
	if len(rows) != 3 {
		t.Fatalf("còn %d hàng, mong 3 — hàng đã gỡ phải ở lại", len(rows))
	}
}

// TestOrphanRowsAreIgnored canh vế EXISTS: một hàng hạn mức trỏ tới key đã biến
// mất không được coi là hạn mức còn sống.
func TestOrphanRowsAreIgnored(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_ghost")
	attachGroup(t, db, "key_ghost", userID, ModeLifetime, 1,
		Line{Dimension: DimensionToken, TotalAmount: amount(10)})

	// Xoá key bằng một đường KHÔNG bật khoá ngoại, đúng cách hàng mồ côi đã
	// xuất hiện trên dữ liệu thật.
	if _, errPragma := db.SQL().Exec(`PRAGMA foreign_keys = OFF`); errPragma != nil {
		t.Fatalf("tắt khoá ngoại: %v", errPragma)
	}
	if _, errDelete := db.SQL().Exec(`DELETE FROM keys WHERE id = ?`, "key_ghost"); errDelete != nil {
		t.Fatalf("xoá key: %v", errDelete)
	}
	if _, errPragma := db.SQL().Exec(`PRAGMA foreign_keys = ON`); errPragma != nil {
		t.Fatalf("bật lại khoá ngoại: %v", errPragma)
	}

	var orphans int
	if errCount := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE key_id = ?`, "key_ghost").Scan(&orphans); errCount != nil {
		t.Fatalf("đếm hàng mồ côi: %v", errCount)
	}
	if orphans == 0 {
		t.Skip("hàng đã biến mất theo key, không dựng được thế mồ côi")
	}
	eligible, errEligible := Eligible(db, "key_ghost", store.Now())
	if errEligible != nil {
		t.Fatalf("lọc dòng còn dùng được: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Fatalf("hàng mồ côi vẫn được coi là dùng được: %+v", eligible)
	}
}

// TestLamMoiChuKyGhiDauMocVaoSo canh chỗ trống đã đo được trên máy thật: phần
// đã dùng tụt về 0 khi cửa sổ mới mở, còn sổ thì không nói gì, nên cộng sổ ra
// một con số khác hẳn con số trên hàng.
func TestLamMoiChuKyGhiDauMocVaoSo(t *testing.T) {
	db := newTestDB(t)
	keyID := "key-chu-ky"
	userID := seedKey(t, db, keyID)
	group := attachGroup(t, db, keyID, userID, ModeRolling, 10,
		Line{Dimension: DimensionRequest, TotalAmount: amount(100), WindowHours: 1})
	line := lineOf(t, group, DimensionRequest)

	if err := db.Tx(func(tx *sql.Tx) error {
		_, errMove := MoveQuota(tx, MoveInput{KeyPackageID: line.ID, KeyID: keyID,
			Action: ActionHold, Delta: 40, Actor: "request"})
		return errMove
	}); err != nil {
		t.Fatalf("tiêu hạn mức: %v", err)
	}
	// Kéo cả chu kỳ lẫn dòng sổ về quá khứ, đúng như một key tiêu hết trong
	// cửa sổ cũ rồi ngủ qua ranh giới: phần đã tiêu phải nằm TRƯỚC mốc đóng.
	end := store.Now() - 1000
	if _, err := db.SQL().Exec(
		`UPDATE key_packages SET cycle_start = ?, cycle_end = ?, used_cycle = ? WHERE id = ?`,
		end-hourMillis, end, end-hourMillis, line.ID); err != nil {
		t.Fatalf("kéo chu kỳ: %v", err)
	}
	if _, err := db.SQL().Exec(
		`UPDATE quota_ledger SET created_at = ? WHERE key_package_id = ?`,
		end-60_000, line.ID); err != nil {
		t.Fatalf("kéo dòng sổ: %v", err)
	}

	renewed, errRenew := RenewCAS(db, line.ID, end)
	if errRenew != nil || !renewed {
		t.Fatalf("đẩy chu kỳ: renewed=%v err=%v", renewed, errRenew)
	}

	var used, cycleStart int64
	if err := db.SQL().QueryRow(
		`SELECT used_amount, cycle_start FROM key_packages WHERE id = ?`, line.ID).
		Scan(&used, &cycleStart); err != nil {
		t.Fatal(err)
	}
	if used != 0 {
		t.Fatalf("phần đã dùng sau khi đẩy chu kỳ = %d, muốn 0", used)
	}

	var delta, usedAfter, at int64
	var actor string
	if err := db.SQL().QueryRow(`
		SELECT delta, used_after, actor, created_at FROM quota_ledger
		 WHERE key_package_id = ? AND action = ?`, line.ID, ActionCycle).
		Scan(&delta, &usedAfter, &actor, &at); err != nil {
		t.Fatalf("đọc dấu mốc chu kỳ: %v", err)
	}
	if delta != -40 || usedAfter != 0 || actor != "cycle" {
		t.Fatalf("dấu mốc = delta %d, used_after %d, actor %q; muốn -40, 0, cycle", delta, usedAfter, actor)
	}
	if at != end {
		t.Fatalf("mốc ghi = %d, muốn %d (lúc chu kỳ cũ đóng)", at, end)
	}

	// Hai phép cộng phải cùng ra con số trên hàng: cộng trọn sổ, và cộng sổ của
	// riêng chu kỳ đang chạy.
	var whole, current int64
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(delta),0) FROM quota_ledger WHERE key_package_id = ?`, line.ID).
		Scan(&whole); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(SUM(delta),0) FROM quota_ledger
		 WHERE key_package_id = ? AND action <> ? AND created_at >= ?`,
		line.ID, ActionCycle, cycleStart).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if whole != used || current != used {
		t.Fatalf("cộng trọn sổ = %d, cộng chu kỳ đang chạy = %d; cả hai phải bằng %d", whole, current, used)
	}
}
