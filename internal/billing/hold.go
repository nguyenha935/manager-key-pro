package billing

import (
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// DefaultHoldMicro is the base hold (0.5 credit) when pricing has no per-call value.
const DefaultHoldMicro float64 = 500_000

// DefaultHoldTokens is the token hold for token-dimension packages (30k tokens ~
// an average request with some reasoning) when we have no better estimate.
const DefaultHoldTokens int64 = 30_000

// HoldAmount estimates what to reserve for one request, in the unit of the given
// dimension. Unlimited packages reserve nothing.
func HoldAmount(db *store.DB, dimension, model string) int64 {
	switch dimension {
	case store.DimensionToken:
		return DefaultHoldTokens
	case store.DimensionRequest:
		return 1
	default: // credit
		resolved, _ := pricing.Resolve(db, model)
		base := DefaultHoldMicro
		if resolved.PerCallCredit > 0 {
			base = resolved.PerCallCredit
		}
		mult := resolved.HoldMultiplier
		if mult <= 0 {
			mult = 1.5
		}
		return int64(base * mult)
	}
}

// HeldMember is one window's slice of a multi-window hold.
type HeldMember struct {
	PackageID string
	Dimension string
	Amount    int64
}

// HoldOutcome reports what a hold reserved, so the caller can deny the request
// when nothing could be reserved.
type HoldOutcome struct {
	Placed    bool
	Source    string
	PackageID string
	Amount    int64
	// GroupMembers lists the member window packages a key-quota hold reserved,
	// each with its own dimension and held amount.
	GroupMembers []HeldMember
	// Denied carries the 402 reason when quota could not cover the request.
	Denied  bool
	Code    string
	Message string
}

// PlaceHold reserves an estimate for one request against the key's packages or
// the owner's wallet, and records which package is on the hook.
//
// A key may hold several packages, and they form an ordered fallback chain: the
// hold walks the chain and takes the first package that can cover the estimate.
// Only when EVERY package fails does it deny. The previous version tried the
// first package, denied on the spot if it had no room, and treated the other
// packages as a rescue path for one specific race — so a key whose first package
// was spent got a 402 while its second package sat unused.
//
// It reports a denial rather than silently letting an exhausted key through:
// intercept_before turns that into a 402 before any upstream call happens.
func PlaceHold(db *store.DB, requestID, keyID, model string) (HoldOutcome, error) {
	if requestID == "" || keyID == "" {
		return HoldOutcome{}, nil
	}
	key, errKey := db.Keys().ByID(keyID)
	if errKey != nil {
		return HoldOutcome{}, fmt.Errorf("load key for hold: %w", errKey)
	}
	now := store.Now()
	resolved, errPrice := pricing.Resolve(db, model)
	if errPrice != nil {
		if errors.Is(errPrice, pricing.ErrUnpriced) {
			// NÓI RA TÊN ĐÃ TRA, không chỉ nói "chưa có giá". Admin phải biết tra
			// dưới tên nào mới thêm giá đúng chỗ: tên client gửi và tên dùng để tra
			// có thể khác nhau (hoa/thường, khoảng trắng, namespace nhà bán lại).
			// Không có tên trong câu thì mọi hàng bị chặn đều đọc giống nhau.
			canonical := pricing.CanonicalModelName(model)
			return HoldOutcome{
				Denied: true, Code: "model_unpriced",
				Message: fmt.Sprintf("model %q has no configured price in any source", canonical),
			}, nil
		}
		return HoldOutcome{}, fmt.Errorf("resolve price for hold: %w", errPrice)
	}
	// CPA selects the credential after this hook; the concrete multiplier is
	// captured by Charge when AuthID is known. Zero means not yet classified.
	priceSnapshot := marshalSnapshot(snapshotFromResolved(model, resolved, 0))

	// Estimate in credit first: that is the unit the wallet path needs, and
	// SelectQuota compares it against the balance.
	creditEstimate := HoldAmount(db, store.DimensionCredit, model)

	decision, errSelect := SelectQuota(db, key, creditEstimate, now)
	if errSelect != nil {
		return HoldOutcome{}, errSelect
	}
	if !decision.Allowed {
		return HoldOutcome{
			Denied:  true,
			Code:    decision.Code,
			Message: decision.Message,
		}, nil
	}

	if decision.Source == SourceWallet {
		user, errUser := db.Users().ByID(key.UserID)
		if errUser != nil {
			return HoldOutcome{}, fmt.Errorf("load user for wallet hold: %w", errUser)
		}
		if !user.CanSpend(creditEstimate) {
			return HoldOutcome{
				Denied: true, Code: CodeInsufficientBalance,
				Message: "wallet cannot cover this request",
			}, nil
		}
		if _, errAdjust := db.Users().AdjustBalance(key.UserID, -creditEstimate,
			store.ReasonHold, "hold:"+requestID, "system", keyID); errAdjust != nil {
			return HoldOutcome{}, fmt.Errorf("hold wallet: %w", errAdjust)
		}
		if errInsert := insertReservationSnapshot(db, requestID, keyID, key.UserID, model,
			creditEstimate, SourceWallet, "", priceSnapshot); errInsert != nil {
			// The reservation did not stick, so give the money back rather than
			// leaving a silent debit with nothing to settle it.
			refundWalletHold(db, key, creditEstimate, requestID)
			return HoldOutcome{}, errInsert
		}
		return HoldOutcome{Placed: true, Source: SourceWallet, Amount: creditEstimate}, nil
	}

	// Walk the key's packages in the owner's order and stop at the first one that
	// can carry this request.
	chain := decision.Groups
	if len(chain) == 0 {
		chain = []store.PackageGroup{decision.Group}
	}
	for _, group := range chain {
		if len(group.Members) == 0 {
			continue
		}
		first := group.Members[0]

		if !group.HasRoom() {
			// EligibleGroups said this one had room; a concurrent request drained
			// it in between. Fall through to the next package.
			continue
		}
		if group.AllUnlimited() {
			// Nothing to reserve, but the reservation row still records which
			// package serves the request so attribution stays correct.
			if errInsert := insertReservationSnapshot(db, requestID, keyID, key.UserID, model,
				0, SourceKeyQuota, first.ID, priceSnapshot); errInsert != nil {
				return HoldOutcome{}, errInsert
			}
			return HoldOutcome{Placed: true, Source: SourceKeyQuota, PackageID: first.ID,
				GroupMembers: unlimitedMembers(group)}, nil
		}

		members, errHoldTx := holdGroupTx(db, requestID, keyID, key.UserID, model, group, priceSnapshot)
		if errHoldTx != nil {
			return HoldOutcome{}, errHoldTx
		}
		if members == nil {
			// One line lost room mid-transaction and the whole hold rolled back
			// (all-or-nothing inside a package). Try the next package.
			continue
		}
		var total int64
		for _, m := range members {
			total += m.Amount
		}
		return HoldOutcome{Placed: true, Source: SourceKeyQuota, PackageID: first.ID,
			Amount: total, GroupMembers: members}, nil
	}

	// The whole chain is spent. If the key opted into the wallet, that is the last
	// tier before a denial — SelectQuota only offered the wallet when it saw no
	// eligible package at all, and by now the packages it did see are gone too.
	if key.OverflowToWallet {
		user, errUser := db.Users().ByID(key.UserID)
		if errUser != nil {
			return HoldOutcome{}, fmt.Errorf("load user for wallet fallback: %w", errUser)
		}
		if user.CanSpend(creditEstimate) {
			if _, errAdjust := db.Users().AdjustBalance(key.UserID, -creditEstimate,
				store.ReasonHold, "hold:"+requestID, "system", keyID); errAdjust != nil {
				return HoldOutcome{}, fmt.Errorf("hold wallet after chain drained: %w", errAdjust)
			}
			if errInsert := insertReservationSnapshot(db, requestID, keyID, key.UserID, model,
				creditEstimate, SourceWallet, "", priceSnapshot); errInsert != nil {
				refundWalletHold(db, key, creditEstimate, requestID)
				return HoldOutcome{}, errInsert
			}
			return HoldOutcome{Placed: true, Source: SourceWallet, Amount: creditEstimate}, nil
		}
	}
	return HoldOutcome{Denied: true, Code: CodeQuotaExhausted,
		Message: "every quota package on this key was drained while reserving"}, nil
}

// holdGroupTx reserves every member window of one group inside a single
// transaction: either every window gives up its slice or none does. Returns nil
// members (no error) when a member could not cover its slice.
func holdGroupTx(db *store.DB, requestID, keyID, userID, model string,
	group store.PackageGroup, priceSnapshot string) ([]HeldMember, error) {
	var members []HeldMember
	errTx := db.Tx(func(tx *sql.Tx) error {
		members = nil
		// Read fresh totals inside the tx: the EligibleGroups read is advisory.
		for _, m := range group.Members {
			if m.IsUnlimited() {
				continue // unlimited windows reserve nothing, they just record
			}
			want := HoldAmount(db, m.Dimension, model)
			if remaining := m.Remaining(); remaining >= 0 && want > remaining {
				want = remaining
			}
			if want <= 0 && !m.IsBlocked() {
				// A drained window: abort the whole group.
				return errWindowDrained
			}
			taken, errConsume := db.KeyPackages().ConsumeTx(tx, m.ID, want)
			if errConsume != nil {
				return errConsume
			}
			if taken != want {
				return errWindowDrained
			}
			members = append(members, HeldMember{
				PackageID: m.ID, Dimension: m.Dimension, Amount: taken})
		}
		// Record the reservation and every member's slice atomically too.
		var holdTotal int64
		for _, m := range members {
			holdTotal += m.Amount
		}
		firstID := ""
		if len(group.Members) > 0 {
			firstID = group.Members[0].ID
		}
		if errInsert := insertReservationTxSnapshot(tx, requestID, keyID, userID, model,
			holdTotal, SourceKeyQuota, firstID, priceSnapshot); errInsert != nil {
			return errInsert
		}
		for _, m := range members {
			if _, errExec := tx.Exec(`
				INSERT INTO reservation_packages (reservation_id, key_package_id, dimension, amount, settled)
				VALUES (?, ?, ?, ?, 0)
				ON CONFLICT(reservation_id, key_package_id) DO NOTHING`,
				requestID, m.PackageID, m.Dimension, m.Amount); errExec != nil {
				return fmt.Errorf("insert reservation_packages: %w", errExec)
			}
		}
		return nil
	})
	if errTx != nil {
		if errTx == errWindowDrained {
			return nil, nil // clean rollback, caller tries the next group
		}
		return nil, errTx
	}
	return members, nil
}

// errWindowDrained aborts a group hold without failing the request: the caller
// retries with the next eligible group.
var errWindowDrained = errors.New("window drained")

func unlimitedMembers(group store.PackageGroup) []HeldMember {
	out := make([]HeldMember, 0, len(group.Members))
	for _, m := range group.Members {
		out = append(out, HeldMember{PackageID: m.ID, Dimension: m.Dimension, Amount: 0})
	}
	return out
}

// insertReservationTx is insertReservation inside a caller-owned transaction.
func insertReservationTx(tx *sql.Tx, requestID, keyID, userID, model string,
	amount int64, source, packageID string) error {
	return insertReservationTxSnapshot(tx, requestID, keyID, userID, model, amount, source, packageID, "")
}

func insertReservationTxSnapshot(tx *sql.Tx, requestID, keyID, userID, model string,
	amount int64, source, packageID, priceSnapshot string) error {
	result, errExec := tx.Exec(`
		INSERT INTO reservations (reservation_id, key_id, user_id, model, hold, source,
			status, key_package_id, created_at, price_snapshot_json)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?, ?, ?)
		ON CONFLICT(reservation_id) DO NOTHING`,
		requestID, keyID, userID, model, amount, source,
		nullIfEmpty(packageID), store.Now(), nullIfEmpty(priceSnapshot))
	if errExec != nil {
		return fmt.Errorf("insert reservation: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("reservation rows affected: %w", errRows)
	}
	if affected == 0 {
		return fmt.Errorf("reservation %s already open", requestID)
	}
	return nil
}

// insertReservation records the hold. ON CONFLICT DO NOTHING, never INSERT OR
// REPLACE: replacing a row would drop the previous hold without refunding the
// quota it consumed.
func insertReservation(db *store.DB, requestID, keyID, userID, model string,
	amount int64, source, packageID string) error {
	return insertReservationSnapshot(db, requestID, keyID, userID, model, amount, source, packageID, "")
}

func insertReservationSnapshot(db *store.DB, requestID, keyID, userID, model string,
	amount int64, source, packageID, priceSnapshot string) error {
	result, errExec := db.SQL().Exec(`
		INSERT INTO reservations (reservation_id, key_id, user_id, model, hold, source,
			status, key_package_id, created_at, price_snapshot_json)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?, ?, ?)
		ON CONFLICT(reservation_id) DO NOTHING`,
		requestID, keyID, userID, model, amount, source,
		nullIfEmpty(packageID), store.Now(), nullIfEmpty(priceSnapshot))
	if errExec != nil {
		return fmt.Errorf("insert reservation: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("reservation rows affected: %w", errRows)
	}
	if affected == 0 {
		return fmt.Errorf("reservation %s already open", requestID)
	}
	return nil
}

func refundWalletHold(db *store.DB, key store.Key, amount int64, requestID string) {
	if amount <= 0 {
		return
	}
	if _, errAdjust := db.Users().AdjustBalance(key.UserID, amount, store.ReasonRefund,
		"hold-undo:"+requestID, "system", key.ID); errAdjust != nil {
		log.Printf("[mkp] hold undo wallet: %v", errAdjust)
	}
}

// heldReservation is the reservation belonging to one request.
type heldReservation struct {
	RequestID         string
	KeyID             string
	UserID            string
	Source            string
	PackageID         string
	Hold              int64
	Status            string
	PriceSnapshotJSON string
}

// loadHold reads the reservation for a request. Callers treat "not found" as
// "there is no hold", which is normal for requests admitted before this code ran
// or whose correlation failed.
func loadHold(db *store.DB, requestID string) (heldReservation, bool, error) {
	if requestID == "" {
		return heldReservation{}, false, nil
	}
	var held heldReservation
	var packageID, snapshot sql.NullString
	errRow := db.SQL().QueryRow(`
		SELECT reservation_id, key_id, user_id, source, key_package_id, hold, status, price_snapshot_json
		FROM reservations WHERE reservation_id = ?`, requestID).
		Scan(&held.RequestID, &held.KeyID, &held.UserID, &held.Source,
			&packageID, &held.Hold, &held.Status, &snapshot)
	if errRow != nil {
		if errRow == sql.ErrNoRows {
			return heldReservation{}, false, nil
		}
		return heldReservation{}, false, fmt.Errorf("load reservation: %w", errRow)
	}
	if packageID.Valid {
		held.PackageID = packageID.String
	}
	if snapshot.Valid {
		held.PriceSnapshotJSON = snapshot.String
	}
	return held, true, nil
}

// SettleOutcome reports how a hold was resolved.
type SettleOutcome struct {
	Settled bool
	// Applied is how much of the spend the hold absorbed.
	Applied int64
	// HoldWasReleased đúng khi hold có thật và đã bị HOÀN (status 'released')
	// trước khi usage record tới. Chỉ trường hợp này mới cần trừ lại: token đã
	// tiêu thật mà hạn mức đã được trả về.
	//
	// KHÔNG gộp với 'settled': hold settled nghĩa là đã trừ xong, trừ lại là
	// tính tiền hai lần cho cùng một lượt gọi.
	HoldWasReleased bool
	// Charged lists extra packages that covered a spend larger than the hold.
	Charged []Charged
}

// SettleHold finalizes the reservation for one request against the real spend.
//
// The reservation is found by request id — never guessed from key_id, which used
// to let two concurrent requests on one key settle each other's hold. A hold that
// cannot be identified is left alone for the janitor rather than approximated.
//
// When the spend exceeds the hold, the shortfall is charged to the same package
// first and then spills down the chain. When it is smaller, the difference goes
// back to whoever reserved it.
func SettleHold(db *store.DB, requestID, keyID string, actualSpend int64, now int64) (SettleOutcome, error) {
	return settleHoldIn(db, requestID, keyID, actualSpend, "", now)
}

// settleHoldIn is SettleHold with the unit actualSpend is measured in. Callers
// that know it (Charge) pass it so a line metered in another unit is not charged
// a number from the wrong scale; "" means "assume every line shares the unit",
// which is the single-line case.
func settleHoldIn(db *store.DB, requestID, keyID string, actualSpend int64,
	primaryDimension string, now int64) (SettleOutcome, error) {
	out := SettleOutcome{}
	if requestID == "" {
		return out, nil
	}
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		return out, errHold
	}
	if !hasHold || held.Status != "open" {
		out.HoldWasReleased = hasHold && held.Status == "released"
		return out, nil
	}

	switch held.Source {
	case SourceWallet:
		// The wallet hold is in micro-credit; settle against it directly.
		if actualSpend >= held.Hold {
			out.Applied = held.Hold
			extra := actualSpend - held.Hold
			if extra > 0 {
				charged, uncovered, errConsume := ConsumeFromPackage(db, keyID, "", extra, now)
				if errConsume != nil {
					return out, errConsume
				}
				out.Charged = charged
				out.Applied += extra - uncovered
			}
		} else {
			refund := held.Hold - actualSpend
			out.Applied = actualSpend
			if _, errAdjust := db.Users().AdjustBalance(held.UserID, refund, store.ReasonRefund,
				"settle:"+requestID, "system", keyID); errAdjust != nil {
				log.Printf("[mkp] settle refund wallet: %v", errAdjust)
			}
		}
	default:
		// Key-quota holds settle PER WINDOW through reservation_packages: each
		// window keeps its own dimension and never spills into another window —
		// the 5h and 7d budgets are independent by design.
		rows, errRows := loadReservationPackages(db, requestID)
		if errRows != nil {
			return out, errRows
		}
		if len(rows) == 0 {
			// Legacy hold from before v4 (or an unlimited group): fall back to the
			// single-package semantics so nothing is stranded.
			settleSinglePackage(db, held, requestID, keyID, actualSpend, now, &out)
		} else {
			settlePerWindow(db, rows, requestID, keyID, actualSpend, primaryDimension, now, &out)
		}
	}

	// Mark it settled last, and only if it is still open, so a concurrent release
	// cannot double-refund.
	result, errExec := db.SQL().Exec(
		`UPDATE reservations SET status = 'settled' WHERE reservation_id = ? AND status = 'open'`,
		requestID)
	if errExec != nil {
		return out, fmt.Errorf("mark reservation settled: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return out, fmt.Errorf("settle rows affected: %w", errRows)
	}
	out.Settled = affected == 1
	return out, nil
}

// Release gives a whole hold back. Called for requests that never produced a
// usage record (timeouts, rejects, cancels) and by the stale sweep.
//
// The status guard makes it idempotent: a hold already settled or released is
// left alone, so a late request.complete cannot refund a charged request.
func Release(db *store.DB, requestID string) {
	if requestID == "" {
		return
	}
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		log.Printf("[mkp] release lookup: %v", errHold)
		return
	}
	if !hasHold || held.Status != "open" {
		return
	}

	// Claim the row first. Whoever flips it from open owns the refund, so a
	// concurrent settle and release cannot both give the money back.
	//
	// KHÔNG thêm chốt "request đã có sổ cái thì đừng hoàn" ở đây, và đó là chủ đích.
	//
	// Chốt đó KHÔNG chữa được lỗi gói-không-bị-trừ: đo journal 2026-09-12, dòng
	// "dong 1 hold cua request da ket thuc" luôn đứng TRƯỚC dòng "khong phu" của
	// cùng request 20–150ms, tức release chạy khi hàng request_settlements CHƯA tồn
	// tại và không chốt nào ở đây nhìn thấy được nó. Vế chữa nằm ở cửa kết toán
	// (applySettlementMoney gọi rechargeAfterRelease khi hold đã bị hoàn).
	//
	// Và thêm nó là MỞ một lỗ mới: Settle ghi hàng settlement TRƯỚC khi dịch chuyển
	// tiền, mà applySettlementMoney thoát sớm khi spend <= 0 (và không được gọi khi
	// delta == 0), nên có hàng sổ cái mà hold vẫn 'open'. Chốt như vậy làm CẢ HAI
	// vòng dọn bỏ qua nó mãi mãi — hạn mức giữ oan vĩnh viễn.
	result, errExec := db.SQL().Exec(
		`UPDATE reservations SET status = 'released' WHERE reservation_id = ? AND status = 'open'`,
		requestID)
	if errExec != nil {
		log.Printf("[mkp] release mark: %v", errExec)
		return
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil || affected != 1 {
		return // someone else resolved it
	}
	if held.Hold <= 0 {
		return
	}

	switch held.Source {
	case SourceWallet:
		if _, errAdjust := db.Users().AdjustBalance(held.UserID, held.Hold, store.ReasonRefund,
			"release:"+requestID, "system", held.KeyID); errAdjust != nil {
			log.Printf("[mkp] release refund wallet: %v", errAdjust)
		}
	case SourceKeyQuota:
		rows, errRows := loadReservationPackages(db, requestID)
		if errRows != nil {
			log.Printf("[mkp] release load packages: %v", errRows)
			return
		}
		if len(rows) == 0 && held.PackageID != "" {
			if errRefund := db.KeyPackages().Refund(held.PackageID, held.Hold); errRefund != nil {
				log.Printf("[mkp] release refund package: %v", errRefund)
			}
			return
		}
		for _, row := range rows {
			if errRefund := db.KeyPackages().Refund(row.keyPackageID, row.amount); errRefund != nil {
				log.Printf("[mkp] release refund package %s: %v", row.keyPackageID, errRefund)
			}
		}
	}
}

// rechargeAfterRelease trừ lại hạn mức cho một lượt gọi mà hold đã bị hoàn
// trước khi usage record tới.
//
// Hai đường dẫn tới đây, cả hai đều là thật:
//   - client ngắt kết nối giữa đường: host báo outcome=canceled, handleComplete
//     gọi Release, nhưng upstream ĐÃ sinh token và usage record vẫn về sau đó;
//   - janitor dọn hold treo quá 15 phút, rồi usage record về muộn.
//
// Trong cả hai, token của nhà cung cấp đã bị tiêu thật, nên bỏ qua là cho không.
// Trên DB thật, 73 lượt gọi trong một chu kỳ 5 giờ đã lọt qua đường này.
//
// Trừ theo ĐÚNG đơn vị của từng cửa sổ (unitSpendFor), không quy về micro-credit
// — quy sai đơn vị là lỗi đã gây ra vòng sửa trước.
//
// Nhận SHAPE chứ không nhận UsageRecord: cửa kết toán (applySettlementMoney) dựng
// UsageRecord với Detail RỖNG và chỉ mang hình dạng đã phân loại, nên rec.Shape()
// ở đó ra 0 token. Shape là con số duy nhất mọi tầng sau cổng phân loại được đọc —
// cùng lý do unitSpendFor đọc shape.Total thay vì Detail.TotalTokens.
func rechargeAfterRelease(db *store.DB, held heldReservation, requestID, keyID string,
	shape Shape, costMicro int64, now int64) (SettleOutcome, error) {
	out := SettleOutcome{}
	rows, errRows := loadReservationPackages(db, requestID)
	if errRows != nil {
		return out, errRows
	}
	if len(rows) == 0 {
		// KHÔNG có hàng per-window KHÔNG có nghĩa là không có gói phải trả.
		// PlaceHold đi nhánh AllUnlimited() khi gói không giới hạn: nó ghi
		// reservation với amount 0 và CỐ TÌNH không ghi reservation_packages (không
		// có gì để giữ chỗ), chỉ để lại tên gói ở reservations.key_package_id.
		//
		// Thiếu vế này thì mọi lượt gọi trên gói không giới hạn mà hold bị hoàn
		// trước khi usage tới đều KHÔNG AI TRỪ: recharge trả về rỗng nên
		// settledInOwnUnits vẫn false, remaining = UnitSpend, rồi vòng spill lại
		// LOẠI đúng group đáng ra phải trả (holdGroupID loại group của hold) — hết
		// người trả, out.Charged rỗng, out.Billed = false dù cost đã tính xong.
		//
		// Đo được trên DB thật 2026-09-02: 18 lượt (2026-08-29 → 09-02) trên hai gói
		// không giới hạn đo bằng request đứng ở billed = 0 đúng hình dạng này, và
		// journal ghi đúng hai nhánh chết cuối đường: "units unbilled (packages
		// exhausted, overflow off)" cho key không bật overflow, "insufficient wallet
		// ... need 1, have 0" cho key có bật mà ví rỗng.
		//
		// ĐỐI XỨNG với Release: đường HOÀN đã có sẵn vế dự phòng cho hold không có
		// hàng per-window (hold.go, nhánh SourceKeyQuota) để hoàn vào chính gói mà
		// reservation ghi. Đường TRỪ LẠI phải soi đúng gương đó, nếu không hoàn và
		// trừ nói hai chuyện khác nhau về cùng một hold.
		return out, rechargeSinglePackage(db, held, keyID, shape, costMicro, now, &out)
	}
	for _, row := range rows {
		spend := unitSpendFor(row.dimension, shape, costMicro)
		if spend <= 0 {
			continue
		}
		taken, errConsume := db.KeyPackages().Consume(row.keyPackageID, spend)
		if errConsume != nil {
			log.Printf("[mkp] tru lai cua so %s: %v", row.keyPackageID, errConsume)
			continue
		}
		if taken > 0 {
			out.Charged = append(out.Charged, Charged{PackageID: row.keyPackageID, Amount: taken})
			out.Applied += taken
		}
	}
	if len(out.Charged) > 0 {
		log.Printf("[mkp] request %s: hold da hoan nhung ton %d token — da tru lai han muc",
			requestID, shape.Total)
		if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
			log.Printf("[mkp] mark states sau khi tru lai: %v", errMark)
		}
	}
	return out, nil
}

// rechargeSinglePackage trừ lại vào ĐÚNG gói mà reservation đã ghi, dùng cho hold
// không có hàng per-window (gói không giới hạn).
//
// Đơn vị lấy từ chính gói đó qua unitSpendFor — cùng phép mà đường per-window
// dùng — nên gói đo bằng request nhận 1, gói đo bằng token nhận số token, và
// không chỗ nào quy về micro-credit sai thang.
func rechargeSinglePackage(db *store.DB, held heldReservation, keyID string,
	shape Shape, costMicro int64, now int64, out *SettleOutcome) error {
	if held.PackageID == "" {
		return nil
	}
	pkg, errPkg := db.KeyPackages().ByID(held.PackageID)
	if errPkg != nil {
		return fmt.Errorf("load goi de tru lai sau khi hold bi hoan: %w", errPkg)
	}
	spend := unitSpendFor(pkg.Dimension, shape, costMicro)
	if spend <= 0 {
		return nil
	}
	taken, errConsume := db.KeyPackages().Consume(held.PackageID, spend)
	if errConsume != nil {
		return fmt.Errorf("tru lai goi %s: %w", held.PackageID, errConsume)
	}
	if taken > 0 {
		out.Charged = append(out.Charged, Charged{PackageID: held.PackageID, Amount: taken})
		out.Applied += taken
		log.Printf("[mkp] hold da hoan tren goi khong gioi han %s: da tru lai %d %s",
			held.PackageID, taken, pkg.Dimension)
		if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
			log.Printf("[mkp] mark states sau khi tru lai goi don: %v", errMark)
		}
	}
	return nil
}

// reservedPackage is one window's slice of a hold.
type reservedPackage struct {
	keyPackageID string
	dimension    string
	amount       int64
}

// loadReservationPackages reads the per-window holds of one reservation.
// reservation_packages is the source of truth for multi-window holds;
// reservations.key_package_id only keeps the first member for attribution.
func loadReservationPackages(db *store.DB, requestID string) ([]reservedPackage, error) {
	rws, errQuery := db.SQL().Query(`
		SELECT key_package_id, dimension, amount FROM reservation_packages
		WHERE reservation_id = ? ORDER BY key_package_id`, requestID)
	if errQuery != nil {
		return nil, fmt.Errorf("load reservation packages: %w", errQuery)
	}
	defer func() { _ = rws.Close() }()
	out := make([]reservedPackage, 0, 4)
	for rws.Next() {
		var row reservedPackage
		if errScan := rws.Scan(&row.keyPackageID, &row.dimension, &row.amount); errScan != nil {
			return nil, fmt.Errorf("scan reservation package: %w", errScan)
		}
		out = append(out, row)
	}
	if errRows := rws.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate reservation packages: %w", errRows)
	}
	return out, nil
}

// attributedDimension is the unit a hold's single number is measured in: the
// dimension of the package reservations.key_package_id points at. That is the
// member SelectQuota estimated against, so its unit is the estimate's unit.
//
// Falls back to the only reserved row when there is exactly one (nothing to
// disambiguate), and to "" when the attribution is missing — "" preserves the old
// behaviour of charging every row, which is wrong but is not a regression, and a
// missing attribution means the reservation predates per-window holds.
func attributedDimension(db *store.DB, requestID string, rows []reservedPackage) string {
	if len(rows) == 1 {
		return rows[0].dimension
	}
	var packageID string
	if errScan := db.SQL().QueryRow(
		`SELECT COALESCE(key_package_id, '') FROM reservations WHERE reservation_id = ?`,
		requestID).Scan(&packageID); errScan != nil || packageID == "" {
		return ""
	}
	for _, row := range rows {
		if row.keyPackageID == packageID {
			return row.dimension
		}
	}
	return ""
}

// settlePerWindow settles each reserved line against the hold it took.
//
// It is reached from SettleHold, whose caller only has ONE number: the spend in
// the paying package's primary unit. That number is only meaningful for lines
// metered in that same unit, so a line in another unit is settled by releasing
// its hold rather than by charging it a figure from the wrong scale. The
// multi-unit case has a real conversion and goes through SettleWindows, which
// gets the usage record itself.
//
// The old code had an if/else here whose two branches were identical, so every
// line — tokens, requests, credits alike — was charged the same number. A
// token-metered line then absorbed a credit figure, and vice versa.
func settlePerWindow(db *store.DB, rows []reservedPackage, requestID, keyID string,
	actualSpend int64, primaryDimension string, now int64, out *SettleOutcome) {
	// Callers that know the unit pass it (Charge). SettleHold does not, and
	// treating "" as "every line shares the unit" is what charged a token line a
	// credit figure. The unit is the one the hold was ESTIMATED in, which is the
	// dimension of the package the reservation is attributed to — not rows[0],
	// whose order follows a random key_package_id and flips between runs.
	if primaryDimension == "" {
		primaryDimension = attributedDimension(db, requestID, rows)
	}
	for _, row := range rows {
		spend := actualSpend
		if primaryDimension != "" && row.dimension != primaryDimension {
			// Not this line's unit: give the hold back untouched instead of
			// charging it a number measured in something else.
			spend = 0
		}
		if spend >= row.amount {
			out.Applied += row.amount
			extra := spend - row.amount
			if extra > 0 {
				// The window exceeded its hold: drain THIS window to its limit,
				// then spill the remainder down the chain (the next GROUP, not a
				// sibling window — siblings are independent budgets).
				taken, errConsume := db.KeyPackages().Consume(row.keyPackageID, extra)
				if errConsume != nil {
					log.Printf("[mkp] settle extra window %s: %v", row.keyPackageID, errConsume)
				} else if taken > 0 {
					out.Charged = append(out.Charged, Charged{PackageID: row.keyPackageID, Amount: taken})
					out.Applied += taken
					if taken < extra {
						rest := extra - taken
						spill, uncovered, errSpill := consumePackages(db, keyID, rest, now, groupIDOf(db, row.keyPackageID))
						if errSpill != nil {
							log.Printf("[mkp] settle spill: %v", errSpill)
						} else {
							out.Charged = append(out.Charged, spill...)
							out.Applied += rest - uncovered
						}
					}
				}
			}
		} else {
			refund := row.amount - spend
			out.Applied += spend
			if errRefund := db.KeyPackages().Refund(row.keyPackageID, refund); errRefund != nil {
				log.Printf("[mkp] settle refund window %s: %v", row.keyPackageID, errRefund)
			}
		}
		if _, errExec := db.SQL().Exec(
			`UPDATE reservation_packages SET settled = 1 WHERE reservation_id = ? AND key_package_id = ?`,
			requestID, row.keyPackageID); errExec != nil {
			log.Printf("[mkp] settle mark row: %v", errExec)
		}
	}
	if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
		log.Printf("[mkp] settle mark states: %v", errMark)
	}
}

// settleSinglePackage is the pre-v4 fallback for holds without per-window rows.
func settleSinglePackage(db *store.DB, held heldReservation, requestID, keyID string,
	actualSpend int64, now int64, out *SettleOutcome) {
	if actualSpend >= held.Hold {
		out.Applied = held.Hold
		extra := actualSpend - held.Hold
		if extra > 0 {
			charged, uncovered, errConsume := ConsumeFromPackage(db, keyID, held.PackageID, extra, now)
			if errConsume != nil {
				log.Printf("[mkp] settle extra: %v", errConsume)
			}
			out.Charged = charged
			out.Applied += extra - uncovered
		}
	} else {
		refund := held.Hold - actualSpend
		out.Applied = actualSpend
		if held.PackageID != "" {
			if errRefund := db.KeyPackages().Refund(held.PackageID, refund); errRefund != nil {
				log.Printf("[mkp] settle refund package: %v", errRefund)
			}
		}
	}
}

// ReleaseFinished đóng hold của những request ĐÃ kết thúc.
//
// Vì sao cần: hold đóng ở usage.handle, nhưng hook đó claim attempt theo
// (key_id, upstream_account) và lấy attempt chưa claim cũ nhất — không phải
// attempt của chính nó. Khi nhiều request chạy song song trên cùng một key, usage
// của request mới settle hold của request cũ, để hold của request vừa xong nằm
// lại 'open'. Đo được: 30 hold treo trong khi chỉ 1-2 lượt chạy thật.
//
// Một request đã có outcome terminal trong request_logs thì chắc chắn không còn
// chạy. Hold của nó là hạn mức đang bị giữ oan, và là lý do con số "đang xử lý"
// từng sai. Gọi ở đường đọc analytics (mỗi 3 giây) nên nó tự hết trước khi ai kịp
// nhìn thấy, thay vì chờ janitor 5 phút.
//
// Release() giữ nguyên tính idempotent nhờ chốt status = 'open', nên gọi nhiều
// lần hay gọi song song với usage.handle đều an toàn.

// HAI VÒNG DỌN DƯỚI ĐÂY KHÔNG HỎI SỔ CÁI, và đó là chủ đích — xem chú thích trong
// Release: release chạy TRƯỚC khi hàng request_settlements tồn tại nên chốt đó
// không thấy gì để chặn, mà thêm nó thì hold của request có sổ cái mà chưa settle
// xong (spend <= 0, delta == 0) bị bỏ qua mãi mãi.
//
// Hold bị hoàn oan KHÔNG mất hạn mức: cửa kết toán tự trừ lại qua
// rechargeAfterRelease khi settleHoldIn báo HoldWasReleased.
func ReleaseFinished(db *store.DB) {
	rows, errQuery := db.SQL().Query(`
		SELECT reservation_id FROM reservations r
		 WHERE r.status = 'open'
		   AND EXISTS (SELECT 1 FROM request_logs rl
		                WHERE rl.request_id = r.reservation_id
		                  AND rl.outcome IS NOT NULL
		                  AND rl.outcome <> 'in_flight')`)
	if errQuery != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan == nil {
			ids = append(ids, id)
		}
	}
	if errClose := rows.Close(); errClose != nil {
		return
	}
	for _, id := range ids {
		Release(db, id)
	}
	if len(ids) > 0 {
		log.Printf("[mkp] dong %d hold cua request da ket thuc", len(ids))
	}
}

// ReleaseStale frees reservations left open past maxAgeMs, for requests that died
// without a usage record. Run from the background janitor.
func ReleaseStale(db *store.DB, maxAgeMs int64) {
	// Hai nhóm cần dọn:
	//   1. Hold quá tuổi: request có thể vẫn đang chạy nhưng đã quá lâu.
	//   2. Hold của request ĐÃ KẾT THÚC (request_logs có outcome terminal): chắc
	//      chắn không còn chạy, dọn NGAY chứ không chờ 15 phút. Đây là nhóm sinh
	//      ra do lệch claim ở usage.handle; giữ chúng 'open' là giữ oan hạn mức
	//      của user và làm số "đang xử lý" trên trang tổng quan sai suốt thời
	//      gian đó (đo được: 30 hold treo trong khi chỉ 1-2 lượt chạy thật).
	rows, errQuery := db.SQL().Query(`
		SELECT reservation_id FROM reservations r
		 WHERE r.status = 'open'
		   AND (r.created_at < ?
		        OR EXISTS (SELECT 1 FROM request_logs rl
		                    WHERE rl.request_id = r.reservation_id
		                      AND rl.outcome IS NOT NULL
		                      AND rl.outcome <> 'in_flight'))`, store.Now()-maxAgeMs)
	if errQuery != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan == nil {
			ids = append(ids, id)
		}
	}
	if errClose := rows.Close(); errClose != nil {
		log.Printf("[mkp] release stale close: %v", errClose)
	}
	for _, id := range ids {
		Release(db, id)
	}
	if len(ids) > 0 {
		log.Printf("[mkp] released %d stale reservations", len(ids))
	}
}

// groupIDOf resolves the group a package belongs to, "" when unknown.
func groupIDOf(db *store.DB, packageID string) string {
	pkg, errPkg := db.KeyPackages().ByID(packageID)
	if errPkg != nil {
		return ""
	}
	return pkg.GroupID
}
