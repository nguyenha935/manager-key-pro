package billing

import (
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ReverseEstimatedCharge HOÀN lại đúng phần đường ước lượng đã thu khi số THẬT của
// host về sau đó, và trả về ĐÚNG MỘT lần cho mỗi request.
//
// ── VÌ SAO CẦN, đo trên hệ thật ─────────────────────────────────────────────
//
// Hai đường tiền của một request không biết nhau:
//
//	usage.handle     → billing.Charge        (số của host)
//	request.complete → chargeRecoveredRow    (số plugin tự đếm)
//
// Trên đường stream, CPA gọi request.complete TRƯỚC rồi mới publish usage (hàng đợi
// bất đồng bộ, đo được usage về muộn tới 32 GIÂY). Nên plugin thường thu trước, và
// khi số host về thì cùng một request bị thu hai lần. Đo sau bản khóa charge_claims
// ngày 2026-09-06: vẫn 9/241 request mang cả hai hàng billed.
//
// Số ước lượng còn SAI: hàng a7bcacb2 plugin đếm 232.957 vào / 111 ra trong khi host
// đo 255.652 / 967 — lệch 8,7 lần ở chiều ra. Nên vế này không chỉ hoàn tiền: nó là
// chỗ THAY SỐ SUY RA BẰNG SỐ ĐO.
//
// ── VÌ SAO CHẠY Ở ĐÂU CHỖ NÀY ────────────────────────────────────────────────
//
// Phải chạy trong usage.handle, TRƯỚC AttachUsage: AttachUsage CỘNG DỒN
// (cost = cost + excluded.cost), nên nếu hoàn sau khi nó chạy thì cột cost của hàng
// log giữ vĩnh viễn tổng hai lần thu. Trước Charge thì cũng không được — hàng của
// host chưa tồn tại, không có gì để đối chiếu. Sau Charge, trước AttachUsage: host
// vừa ghi xong hàng của nó, và hàng estimate: bị đối chiếu ngay.
//
// ── HOÀN BẰNG NÃO ────────────────────────────────────────────────────────────
//
// KHÔNG hoàn bằng cost. charged_units (v31) mới là số gói THẬT SỰ mất — đã được
// test chốt bằng "số ghi phải bằng used_amount đổi" sau khi sửa lỗi cộng đôi
// settledUnits + Charged. Hoàn theo cost là suy lại đơn vị từ tiền, đúng lớp lỗi
// vừa bị bắt.
//
// Với đường ví (source = 'wallet'): hoàn thẳng số micro vào ví bằng ReasonRefund,
// cùng kênh mà debitWallet đã trừ.
//
// ── MỘT LẦN, KHÔNG HAI ───────────────────────────────────────────────────────
//
// Toàn bộ đọc-kiểm-hoàn nằm trong MỘT giao dịch (db.Tx), nên hai usage record của
// host về song song cho cùng một request bị xếp hàng, không chạy chồng nhau.
//
// VẾ THẬT SỰ GÁNH VIỆC là chính hai con số bị ĐẶT VỀ 0 trong giao dịch đó: lần hoàn
// sau đọc charged_units = 0 và cost = 0, nên nó hoàn 0 — vô hại. Điều kiện billed = 1
// ở hai câu SQL là vế PHÒNG (đọc rõ ý, và chặn hàng đã hạ khỏi lọt vào nhánh ví),
// không phải vế duy nhất. Phép chứng minh bằng đột biến 2026-09-06 đã cho thấy đúng
// điều đó: bỏ billed = 1 ở CẢ HAI câu, test idempotent vẫn xanh; chỉ khi con số
// không được đặt về 0 thì nó mới đỏ.
//
// Ghi lại như vậy vì bản chú thích trước nói sai chỗ gánh việc, và một chú thích sai
// dẫn người sau đi bảo vệ vế không cần bảo vệ, rồi bỏ vế thật.
//
// ── HỆ QUẢ ĐÃ CHẤP NHẬN ─────────────────────────────────────────────────────
//
// Nếu hoàn thất bại thì hàm trả lỗi và usage.handle vẫn tiếp tục tính tiền của host
// — tiền ước lượng đã thu KHÔNG được hoàn. Không có vòng dọn nào xét lại (janitor
// sửa dữ liệu đã bị bỏ). Đó là hướng đúng của sai số: giữ thêm phần sai của đường
// ước lượng vẫn rẻ hơn để request không được tính tiền của host.
func ReverseEstimatedCharge(db *store.DB, requestID string) error {
	if requestID == "" {
		return nil
	}
	return db.Tx(func(tx *sql.Tx) error {
		var (
			chargedUnits int64
			costMicro    int64
			source       sql.NullString
			packageID    sql.NullString
			keyID        sql.NullString
			userID       sql.NullString
		)
		// Hàng của đường ước lượng, CHỈ khi nó vẫn còn billed. Đây đồng thời là cửa
		// chống-hoàn-hai-lần: câu UPDATE ở dưới cùng giao dịch chỉ khớp khi billed=1.
		//
		// KHÔNG cần SELECT ... FOR UPDATE: SQLite không có nó, và cũng không cần —
		// db.Tx mở giao dịch bằng _txlock=immediate nên khoá ghi đã thuộc về giao
		// dịch này ngay từ BEGIN; không transaction khác đọc-ghi được xen vào.
		if errRow := tx.QueryRow(`
			SELECT charged_units, cost, source, key_package_id, key_id, user_id
			  FROM usage_records
			 WHERE request_id = ? AND ref_id = 'estimate:' || ? AND billed = 1`,
			requestID, requestID).
			Scan(&chargedUnits, &costMicro, &source, &packageID, &keyID, &userID); errRow != nil {
			if errors.Is(errRow, sql.ErrNoRows) {
				return nil // không có hàng ước lượng billed — không có gì để hoàn
			}
			return fmt.Errorf("reverse: đọc hàng ước lượng: %w", errRow)
		}
		if chargedUnits <= 0 && costMicro <= 0 {
			// Hàng billed mà không mang số: hoàn bằng không cũng phải hạ cờ, nếu
			// không hai usage record sau này cùng bỏ qua vì đọc thấy billed=1.
			_, errZero := tx.Exec(`
				UPDATE usage_records SET billed = 0, cost = 0, charged_units = 0
				 WHERE request_id = ? AND ref_id = 'estimate:' || ? AND billed = 1`,
				requestID, requestID)
			if errZero != nil {
				return fmt.Errorf("reverse: hạ hàng ước lượng rỗng: %w", errZero)
			}
			return nil
		}
		switch {
		case packageID.Valid && chargedUnits > 0:
			// Hoàn về GÓI theo đúng số đơn vị đã lấy. refundSQL tự mở lại nhãn
			// 'exhausted' khi chỗ vừa trả lại đủ dùng, và MAX(...,0) giữ an toàn
			// kể cả khi hoàn hai lần.
			if errRefund := refundPackageTx(tx, packageID.String, chargedUnits); errRefund != nil {
				return fmt.Errorf("reverse: hoàn gói: %w", errRefund)
			}
		case source.Valid && source.String == SourceWallet && userID.Valid && costMicro > 0:
			// Đường ví: hoàn thẳng micro-credit, cùng kênh đã trừ.
			if _, errWallet := tx.Exec(`
				UPDATE users SET balance = balance + ? WHERE id = ?`,
				costMicro, userID.String); errWallet != nil {
				return fmt.Errorf("reverse: hoàn ví: %w", errWallet)
			}
			if _, errLedger := tx.Exec(`
				INSERT INTO credit_ledger (user_id, key_id, delta, reason, ref_id, channel, balance_after, created_at)
				SELECT ?, ?, ?, ?, 'reverse-estimate:' || ?, 'system', balance, ?
				  FROM users WHERE id = ?`,
				userID.String, keyID.String, costMicro, store.ReasonRefund, requestID,
				store.Now(), userID.String); errLedger != nil {
				return fmt.Errorf("reverse: ghi sổ ví: %w", errLedger)
			}
		}
		// Hạ hàng ước lượng trong CÙNG giao dịch. Câu chỉ khớp khi billed = 1 —
		// đó là vế khiến toàn bộ hàm idempotent.
		if _, errLower := tx.Exec(`
			UPDATE usage_records SET billed = 0, cost = 0, charged_units = 0
			 WHERE request_id = ? AND ref_id = 'estimate:' || ? AND billed = 1`,
			requestID, requestID); errLower != nil {
			return fmt.Errorf("reverse: hạ hàng ước lượng: %w", errLower)
		}
		// Hàng log: trừ lại đúng phần ước lượng đã cộng. cost của hàng ước lượng là
		// con số SetRecoveredCost ghi — vẫn là số đúng dù charged_units mới là căn
		// cứ hoàn gói.
		if _, errLog := tx.Exec(`
			UPDATE request_logs
			   SET cost = MAX(cost - ?, 0), quota_charged = MAX(quota_charged - ?, 0)
			 WHERE request_id = ?`,
			costMicro, chargedUnits, requestID); errLog != nil {
			return fmt.Errorf("reverse: hạ hàng log: %w", errLog)
		}
		log.Printf("[mkp] hoan tien uoc luong %s: %d don vi / %d micro (so host da ve)",
			requestID, chargedUnits, costMicro)
		return nil
	})
}

// refundPackageTx là Refund trong giao dịch của người gọi, cùng refundSQL với
// KeyPackages().Refund — không viết luật hoàn thứ hai.
func refundPackageTx(tx *sql.Tx, packageID string, amount int64) error {
	if amount <= 0 {
		return nil
	}
	if _, errExec := tx.Exec(`
		UPDATE key_packages
		SET used_amount = MAX(used_amount - ?, 0),
			status = CASE
				WHEN status IN ('exhausted','awaiting_renewal')
				 AND total_amount IS NOT NULL
				 AND MAX(used_amount - ?, 0) < total_amount THEN 'active'
				ELSE status END,
			updated_at = ?
		WHERE id = ?`,
		amount, amount, store.Now(), packageID); errExec != nil {
		return errExec
	}
	return nil
}
