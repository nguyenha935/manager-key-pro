package plans

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ledgerBatch là số dòng sổ một mẻ gộp.
const ledgerBatch = 500

// expiredLedger là dòng sổ của MỘT LƯỢT GỌI đã quá hạn giữ và hàng request của nó không
// còn. Dòng của người vận hành (nạp, đặt lại, gia hạn), của đơn hàng và dấu mốc chu kỳ
// không nằm trong đây: chúng ít, và chúng là lịch sử của gói chứ không của một lượt.
const expiredLedger = `q.created_at < ?
	AND q.action IN ('hold', 'settle', 'refund', 'release', 'interrupted', 'usage')
	AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.request_id = q.request_id)`

// FoldLedger xoá một mẻ dòng sổ hạn mức quá hạn của một gói và để lại MỘT dòng archive
// mang tổng của chúng. Trả về số dòng của lượt gọi đã xoá, 0 khi không còn gì.
//
// used_amount bằng tổng sổ của chu kỳ đang chạy, và bất biến ấy phải còn đúng sau lượt
// gộp. Vì vậy chỉ phần nằm sau dấu mốc chu kỳ cuối và trong cửa sổ đang chạy mới được
// cộng vào dòng archive; phần của chu kỳ đã đóng không còn ai cộng nữa. Dòng archive là
// chính dòng mới nhất của mẻ, sửa tại chỗ, nên nó giữ đúng vị trí trước mọi dòng sau.
func FoldLedger(db *store.DB, cutoff int64) (int64, error) {
	var pkg string
	err := db.SQL().QueryRow(`SELECT q.key_package_id FROM quota_ledger q WHERE `+expiredLedger+` LIMIT 1`, cutoff).Scan(&pkg)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("tìm dòng sổ hạn mức quá hạn: %w", err)
	}
	var folded int64
	err = db.Tx(func(tx *sql.Tx) error {
		mark, opened, err := ledgerCycle(tx, pkg)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`
			SELECT q.id, q.action, q.delta, q.created_at FROM quota_ledger q
			 WHERE q.key_package_id = ? AND q.created_at < ? AND (q.action = ? OR `+expiredLedger+`)
			 ORDER BY q.created_at, q.id LIMIT ?`, pkg, cutoff, ActionArchive, cutoff, ledgerBatch)
		if err != nil {
			return fmt.Errorf("đọc dòng sổ hạn mức quá hạn: %w", err)
		}
		defer func() { _ = rows.Close() }()
		var ids []int64
		var last, sum int64
		for rows.Next() {
			var id, delta, at int64
			var action string
			if err := rows.Scan(&id, &action, &delta, &at); err != nil {
				return fmt.Errorf("đọc dòng sổ hạn mức quá hạn: %w", err)
			}
			ids = append(ids, id)
			if action != ActionArchive {
				folded++
			}
			if id > mark && at >= opened {
				last, sum = max(last, id), sum+delta
			}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("đọc dòng sổ hạn mức quá hạn: %w", err)
		}
		if sum != 0 {
			if _, err := tx.Exec(`UPDATE quota_ledger SET action = ?, request_id = '', actor = '', delta = ? WHERE id = ?`,
				ActionArchive, sum, last); err != nil {
				return fmt.Errorf("gộp sổ hạn mức: %w", err)
			}
		} else {
			last = 0
		}
		list, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM quota_ledger WHERE id IN (SELECT value FROM json_each(?)) AND id <> ?`,
			string(list), last); err != nil {
			return fmt.Errorf("xoá dòng sổ hạn mức đã gộp: %w", err)
		}
		return nil
	})
	return folded, err
}

// ledgerCycle trả mã dòng của dấu mốc chu kỳ cuối và mốc mở cửa sổ đang chạy của một gói
// hồi theo thời gian; cả hai bằng 0 khi gói không có chu kỳ hoặc đã gỡ khỏi key.
//
// Dấu mốc tìm từ dòng mới nhất ngược lại, vì hàm này chạy trong giao dịch ghi: tính MAX(id)
// là đọc mọi dòng sổ của gói, đo được 139 ms cho một gói.
func ledgerCycle(tx *sql.Tx, pkg string) (mark, opened int64, err error) {
	var mode string
	var hours, anchor int64
	err = tx.QueryRow(`SELECT quota_mode, window_hours, cycle_start FROM key_packages WHERE id = ?`, pkg).
		Scan(&mode, &hours, &anchor)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (mode != ModeRolling || hours <= 0) {
		return 0, 0, nil
	}
	if err == nil {
		err = tx.QueryRow(`SELECT id FROM quota_ledger WHERE key_package_id = ? AND action = ?
			ORDER BY created_at DESC, id DESC LIMIT 1`, pkg, ActionCycle).Scan(&mark)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, fmt.Errorf("đọc chu kỳ của gói: %w", err)
	}
	return mark, CurrentCycleStart(anchor, hours, store.Now()), nil
}
