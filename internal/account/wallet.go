package account

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Lý do hợp lệ của một dòng sổ cái ví.
//
// Lược đồ cố ý không có CHECK trên cột reason, vì SQLite không sửa được CHECK
// bằng ALTER và bản trước phải dựng lại cả bảng ở mỗi lần khởi động chỉ để
// thêm một lý do mới. Danh sách này là chốt chặn thay thế.
const (
	ReasonRecharge      = "recharge"
	ReasonUsage         = "usage"
	ReasonPurchase      = "purchase"
	ReasonRefund        = "refund"
	ReasonReferralBonus = "referral_bonus"
	ReasonAdjust        = "adjust"
	ReasonHold          = "hold"
	ReasonRelease       = "release"
)

func validReason(reason string) bool {
	switch reason {
	case ReasonRecharge, ReasonUsage, ReasonPurchase, ReasonRefund,
		ReasonReferralBonus, ReasonAdjust, ReasonHold, ReasonRelease:
		return true
	}
	return false
}

// LedgerEntry là một dòng sổ cái ví.
type LedgerEntry struct {
	ID           int64  `json:"id"`
	UserID       string `json:"user_id"`
	KeyID        string `json:"key_id"`
	Delta        int64  `json:"delta"`
	Reason       string `json:"reason"`
	RefID        string `json:"ref_id"`
	Channel      string `json:"channel"`
	BalanceAfter int64  `json:"balance_after"`
	CreatedAt    int64  `json:"created_at"`
}

// AdjustBalance là HÀM DUY NHẤT được thay đổi cột users.balance.
//
// BẤT BIẾN: số dư của một người luôn bằng tổng cột delta của chính người đó
// trong credit_ledger. Bất biến ấy giữ được vì hàm này ghi cả hai nơi trong
// cùng một giao dịch, và vì không có đường nào khác đụng vào cột balance. Bản
// trước có ba nơi sửa số dư, một trong ba quên ghi sổ, nên hai con số lệch nhau
// và không ai dựng lại được đã lệch từ lúc nào.
//
// Người gọi truyền vào giao dịch của mình, chứ hàm này không tự mở giao dịch:
// một lần chốt tiền đụng tới dòng chốt, phần giữ chỗ, sổ cái hạn mức và sổ cái
// ví; tách ví ra một giao dịch riêng là tự tạo ra trạng thái nửa vời.
//
// Trả về số dư sau khi đã chuyển.
func AdjustBalance(tx *sql.Tx, userID string, delta int64, reason, refID, channel, keyID string) (int64, error) {
	if userID == "" {
		return 0, fmt.Errorf("%w: thiếu mã người dùng", ErrInvalidValue)
	}
	if !validReason(reason) {
		return 0, fmt.Errorf("%w: lý do sổ cái %q", ErrInvalidValue, reason)
	}

	// Sàn nằm ngay trong câu UPDATE, không phải trong một lần đọc trước đó:
	// đọc rồi mới ghi là một cuộc đua, và bên thua là số dư. SQLite chạy câu
	// này trên hàng đã khoá, nên điều kiện và phép trừ thấy cùng một giá trị.
	//
	// Sàn chỉ áp cho khoản TRỪ. Nếu hạn mức nợ bị hạ xuống trong lúc ví đang
	// âm sâu hơn hạn mức mới, người đó vẫn phải nạp tiền vào được, nếu không
	// thì không còn đường nào ra khỏi tình trạng đó.
	result, errExec := tx.Exec(`
		UPDATE users
		   SET balance = balance + ?
		 WHERE id = ?
		   AND (? >= 0
		        OR balance + ? >= CASE wallet_mode WHEN 'postpaid' THEN -credit_limit ELSE 0 END)`,
		delta, userID, delta, delta)
	if errExec != nil {
		return 0, fmt.Errorf("cập nhật số dư: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("đếm số hàng đã ghi số dư: %w", errRows)
	}
	if affected == 0 {
		// Không ghi được chỉ có hai nguyên nhân, và hai nguyên nhân đó dẫn tới
		// hai xử lý khác hẳn nhau ở phía trên, nên phải nói rõ là cái nào.
		var exists int
		errRow := tx.QueryRow(`SELECT 1 FROM users WHERE id = ?`, userID).Scan(&exists)
		if errors.Is(errRow, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		if errRow != nil {
			return 0, fmt.Errorf("kiểm tra người dùng: %w", errRow)
		}
		return 0, fmt.Errorf("%w: cần %d micro", ErrInsufficientBalance, -delta)
	}

	var after int64
	if errRow := tx.QueryRow(`SELECT balance FROM users WHERE id = ?`, userID).Scan(&after); errRow != nil {
		return 0, fmt.Errorf("đọc số dư sau khi chuyển: %w", errRow)
	}

	if _, errLedger := tx.Exec(`
		INSERT INTO credit_ledger (user_id, key_id, delta, reason, ref_id, channel, balance_after, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, keyID, delta, reason, refID, channel, after, store.Now()); errLedger != nil {
		if isUniqueViolation(errLedger) {
			// Cùng một mã giao dịch Telegram gửi lại lần nữa. Chỉ số duy nhất
			// trên (ref_id) khi channel = 'telegram' biến việc đó thành vô hại,
			// miễn là người gọi hoàn tác giao dịch khi thấy lỗi này.
			return 0, fmt.Errorf("ghi sổ cái ví, mã giao dịch %q đã dùng: %w", refID, ErrDuplicate)
		}
		return 0, fmt.Errorf("ghi sổ cái ví: %w", errLedger)
	}
	return after, nil
}

// Spendable là số tiền còn chi được của một người: số dư tính tới sàn của ví.
// Không bao giờ âm; người không còn trong hệ thì không còn gì để chi.
func Spendable(tx *sql.Tx, userID string) (int64, error) {
	var n int64
	err := tx.QueryRow(`
		SELECT MAX(0, balance + CASE wallet_mode WHEN 'postpaid' THEN credit_limit ELSE 0 END)
		  FROM users WHERE id = ?`, userID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("đọc số còn chi được: %w", err)
	}
	return n, nil
}

// Recharge cộng tiền vào ví và trả hoa hồng giới thiệu trong cùng một giao dịch.
//
// MỌI đường nạp tiền phải đi qua đây: trang quản trị, webhook Telegram, và bất
// kỳ cổng thanh toán nào thêm sau. Bản trước gọi hoa hồng ở riêng đường quản
// trị, nên tiền nạp qua Telegram không bao giờ trả hoa hồng, và không ai phát
// hiện ra cho tới khi người giới thiệu đi hỏi.
//
// Hoa hồng nằm trong CÙNG giao dịch với khoản nạp, nên không có trạng thái
// "đã cộng tiền nhưng chưa trả hoa hồng" nào tồn tại được.
//
// NẠP TRÙNG bị từ chối bằng ErrDuplicate, xem nạpTrùng.
func Recharge(db *store.DB, userID string, amount int64, reason, refID, channel string, cfg ReferralConfig) (int64, error) {
	if amount == 0 {
		return 0, fmt.Errorf("%w: số tiền nạp bằng 0", ErrInvalidValue)
	}
	var after int64
	errTx := db.Tx(func(tx *sql.Tx) error {
		if errDup := nạpTrùng(tx, userID, amount, reason, refID, channel); errDup != nil {
			return errDup
		}
		balance, errAdjust := AdjustBalance(tx, userID, amount, reason, refID, channel, "")
		if errAdjust != nil {
			return errAdjust
		}
		after = balance
		// Hoa hồng chỉ trả trên tiền thật nạp vào. Hoàn tiền, điều chỉnh tay
		// hay chính khoản hoa hồng đều không sinh hoa hồng tiếp.
		if reason != ReasonRecharge || amount <= 0 {
			return nil
		}
		return OnRecharge(tx, userID, amount, refID, cfg)
	})
	return after, errTx
}

// trùngTrong là khoảng mà một khoản nạp y hệt khoản liền trước bị coi là gửi lại.
const trùngTrong = 10 * time.Minute

// nạpTrùng từ chối khoản nạp y hệt khoản LIỀN TRƯỚC của người ấy qua cùng kênh:
// mất câu trả lời rồi bấm "Nạp" lần nữa là khách nhận tiền hai lần.
//
// Chỉ so với khoản liền trước, nên nạp, trừ lại rồi nạp lại vẫn qua. Cố ý nạp hai
// lần cùng số tiền thì đổi ghi chú.
func nạpTrùng(tx *sql.Tx, userID string, amount int64, reason, refID, channel string) error {
	var trùng bool
	err := tx.QueryRow(`
		SELECT delta = ? AND reason = ? AND ref_id = ? AND created_at > ?
		  FROM credit_ledger WHERE user_id = ? AND channel = ?
		 ORDER BY created_at DESC, id DESC LIMIT 1`,
		amount, reason, refID, store.Now()-trùngTrong.Milliseconds(), userID, channel).Scan(&trùng)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("đọc khoản nạp liền trước: %w", err)
	}
	if trùng {
		return fmt.Errorf("%w: khoản nạp y hệt vừa được ghi chưa tới %d phút trước; muốn nạp thêm lần nữa thì đổi ghi chú",
			ErrDuplicate, int(trùngTrong.Minutes()))
	}
	return nil
}

// Ledger đọc sổ cái ví của một người, mới nhất trước.
func Ledger(db *store.DB, userID string, limit int) ([]LedgerEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, errQuery := db.SQL().Query(`
		SELECT id, user_id, key_id, delta, reason, ref_id, channel, balance_after, created_at
		  FROM credit_ledger
		 WHERE user_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`, userID, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc sổ cái ví: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]LedgerEntry, 0, 16)
	for rows.Next() {
		var e LedgerEntry
		if errScan := rows.Scan(&e.ID, &e.UserID, &e.KeyID, &e.Delta, &e.Reason,
			&e.RefID, &e.Channel, &e.BalanceAfter, &e.CreatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc dòng sổ cái ví: %w", errScan)
		}
		out = append(out, e)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt sổ cái ví: %w", errRows)
	}
	return out, nil
}

// LedgerSum cộng cột delta của một người. Đây là vế phải của bất biến ví, và
// phép kiểm tự động dùng đúng hàm này để đối chiếu với cột balance.
func LedgerSum(db *store.DB, userID string) (int64, error) {
	var total int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(delta), 0) FROM credit_ledger WHERE user_id = ?`,
		userID).Scan(&total); errRow != nil {
		return 0, fmt.Errorf("cộng sổ cái ví: %w", errRow)
	}
	return total, nil
}
