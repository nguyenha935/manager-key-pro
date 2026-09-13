package account

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Chế độ trả hoa hồng giới thiệu.
const (
	ReferralPercent = "percent"
	ReferralFixed   = "fixed"
)

// ReferralConfig là cấu hình hoa hồng do người vận hành đặt.
//
// Người gọi đọc nó từ bảng settings rồi truyền xuống, chứ gói này không tự đọc
// cài đặt: hoa hồng phải chạy được bên trong giao dịch của khoản nạp, và một
// lần đọc cài đặt giữa chừng là một lần chạm CSDL không cần thiết trong lúc
// đang giữ khoá ghi.
type ReferralConfig struct {
	// Mode là percent hoặc fixed. Giá trị khác nghĩa là tắt hoa hồng.
	Mode string
	// Tiers là phần trăm của từng tầng khi Mode là percent: phần tử đầu cho
	// người giới thiệu trực tiếp, phần tử sau cho người trên nữa.
	Tiers []int
	// FixedCredit là số micro-credit trả một lần khi Mode là fixed.
	FixedCredit int64
	// QualifyRecharge là tổng số tiền tuyến dưới phải nạp trước khi khoản
	// thưởng cố định được mở. 0 nghĩa là không có điều kiện.
	QualifyRecharge int64
}

// OnRecharge trả hoa hồng cho tuyến trên sau một khoản nạp tiền thật.
//
// Hàm này nhận giao dịch của người gọi và KHÔNG tự mở giao dịch mới: nó chạy
// bên trong cùng giao dịch với khoản nạp, nên không có khoảnh khắc nào tiền đã
// vào ví mà hoa hồng chưa trả.
//
// Hoa hồng chỉ trả trên tiền thật nạp vào. Tiền thưởng, tiền hoàn và tiền điều
// chỉnh tay không sinh hoa hồng, nếu không thì hoa hồng sẽ tự đẻ ra hoa hồng.
func OnRecharge(tx *sql.Tx, userID string, amount int64, refID string, cfg ReferralConfig) error {
	if amount <= 0 {
		return nil
	}
	if cfg.Mode != ReferralPercent && cfg.Mode != ReferralFixed {
		return nil
	}
	referrer, errParent := parentOf(tx, userID)
	if errParent != nil {
		return errParent
	}
	if referrer == "" {
		return nil
	}
	if cfg.Mode == ReferralFixed {
		return payFixed(tx, userID, referrer, refID, cfg)
	}
	return payPercent(tx, userID, referrer, amount, refID, cfg)
}

// payPercent đi ngược chuỗi người giới thiệu, trả cho mỗi tầng một phần trăm
// của chính khoản vừa nạp.
//
// Vòng lặp có bản đồ đã thấy để chống vòng lặp trong chuỗi giới thiệu. Lược đồ
// chỉ chặn được trường hợp tự giới thiệu chính mình; một vòng ba người thì
// không ràng buộc nào bắt được, và nếu nó xảy ra thì vòng lặp này sẽ trả tiền
// mãi mãi.
func payPercent(tx *sql.Tx, userID, referrer string, amount int64, refID string, cfg ReferralConfig) error {
	seen := map[string]bool{userID: true}
	upline := referrer
	for tier, percent := range cfg.Tiers {
		if upline == "" || seen[upline] {
			break
		}
		seen[upline] = true
		if percent > 0 {
			// Chia cho 100 sau khi nhân: chia trước là mất phần lẻ của chính
			// đơn vị micro, thứ mà micro-credit sinh ra để giữ.
			reward := amount * int64(percent) / 100
			if reward > 0 {
				if errGrant := grant(tx, upline, userID, tier+1, ReferralPercent,
					amount, reward, refID); errGrant != nil {
					return errGrant
				}
			}
		}
		next, errParent := parentOf(tx, upline)
		if errParent != nil {
			return errParent
		}
		upline = next
	}
	return nil
}

// payFixed trả cho người giới thiệu trực tiếp đúng một lần, sau khi tuyến dưới
// đã nạp đủ ngưỡng.
//
// Tính ngưỡng bằng tổng sổ cái chứ không bằng một cột cộng dồn riêng: cột cộng
// dồn là một con số thứ hai có thể lệch, còn sổ cái thì luôn là sự thật.
func payFixed(tx *sql.Tx, userID, referrer, refID string, cfg ReferralConfig) error {
	if cfg.FixedCredit <= 0 {
		return nil
	}
	if cfg.QualifyRecharge > 0 {
		var total int64
		if errRow := tx.QueryRow(`
			SELECT COALESCE(SUM(delta), 0) FROM credit_ledger
			 WHERE user_id = ? AND reason = ? AND delta > 0`,
			userID, ReasonRecharge).Scan(&total); errRow != nil {
			return fmt.Errorf("cộng tiền nạp của tuyến dưới: %w", errRow)
		}
		if total < cfg.QualifyRecharge {
			return nil
		}
	}
	return grant(tx, referrer, userID, 1, ReferralFixed, 0, cfg.FixedCredit, refID)
}

// grant ghi dòng hoa hồng TRƯỚC rồi mới cộng tiền.
//
// Thứ tự này là toàn bộ cơ chế chống trả hai lần ở chế độ cố định: chỉ số duy
// nhất trên cặp (người nhận, tuyến dưới) khi mode = 'fixed' làm lần chèn thứ
// hai thất bại, và vì tiền chỉ cộng SAU khi chèn thành công nên lần thứ hai
// không đụng được vào ví. Cộng tiền trước rồi mới ghi sổ thì lần thứ hai đã
// trả tiền xong mới phát hiện ra là thừa.
func grant(tx *sql.Tx, uplineID, fromUserID string, tier int, mode string, base, reward int64, refID string) error {
	_, errInsert := tx.Exec(`
		INSERT INTO referral_earnings (user_id, from_user_id, tier, mode, base_amount, reward, ref_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uplineID, fromUserID, tier, mode, base, reward, refID, store.Now())
	if errInsert != nil {
		if isUniqueViolation(errInsert) {
			// Cặp này đã được thưởng rồi. Đây là đường chạy bình thường của
			// chế độ cố định, không phải lỗi.
			return nil
		}
		return fmt.Errorf("ghi dòng hoa hồng: %w", errInsert)
	}
	if _, errAdjust := AdjustBalance(tx, uplineID, reward, ReasonReferralBonus,
		refID, "referral", ""); errAdjust != nil {
		return fmt.Errorf("cộng hoa hồng cho %s: %w", uplineID, errAdjust)
	}
	return nil
}

// parentOf đọc người giới thiệu trực tiếp, rỗng nếu không có.
func parentOf(tx *sql.Tx, userID string) (string, error) {
	var parent sql.NullString
	errRow := tx.QueryRow(`SELECT referred_by FROM users WHERE id = ?`, userID).Scan(&parent)
	if isNoRows(errRow) {
		return "", ErrNotFound
	}
	if errRow != nil {
		return "", fmt.Errorf("đọc người giới thiệu: %w", errRow)
	}
	return parent.String, nil
}

// ReferralReportRow là tổng hợp hoa hồng của một người nhận.
type ReferralReportRow struct {
	UserID      string
	Username    string
	Invites     int64 // số tuyến dưới khác nhau đã sinh hoa hồng
	Payouts     int64 // số dòng hoa hồng
	TotalReward int64 // micro-credit
	LastAt      int64
}

// Report tổng hợp hoa hồng theo người nhận, nhiều tiền nhất trước.
func Report(db *store.DB) ([]ReferralReportRow, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT e.user_id,
		       COALESCE(u.username, ''),
		       COUNT(DISTINCT e.from_user_id),
		       COUNT(*),
		       COALESCE(SUM(e.reward), 0),
		       COALESCE(MAX(e.created_at), 0)
		  FROM referral_earnings e
		  LEFT JOIN users u ON u.id = e.user_id
		 GROUP BY e.user_id
		 ORDER BY 5 DESC, e.user_id`)
	if errQuery != nil {
		return nil, fmt.Errorf("tổng hợp hoa hồng: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ReferralReportRow, 0, 16)
	for rows.Next() {
		var r ReferralReportRow
		if errScan := rows.Scan(&r.UserID, &r.Username, &r.Invites, &r.Payouts,
			&r.TotalReward, &r.LastAt); errScan != nil {
			return nil, fmt.Errorf("đọc dòng tổng hợp hoa hồng: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt tổng hợp hoa hồng: %w", errRows)
	}
	return out, nil
}

// isNoRows cho biết lỗi có phải "không có hàng nào" hay không.
func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
