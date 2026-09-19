package portal

import (
	"crypto/hmac"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// webhookRecharge nạp ví từ con bot Telegram của người vận hành.
//
// Ba điều tuyến này canh, và cả ba đều là chỗ bản trước đã sai:
//
//  1. Bí mật so bằng hmac.Equal chứ không bằng phép so chuỗi. So chuỗi dừng ở
//     byte lệch đầu tiên, và thời gian dừng đó nói cho kẻ dò biết nó đã đoán
//     đúng được bao nhiêu byte đầu.
//
//  2. Idempotent theo mã giao dịch. Bot gửi lại cùng một mã là chuyện thường —
//     mạng chập, bot khởi động lại — và lược đồ đã có chỉ số duy nhất trên
//     credit_ledger(ref_id) khi channel = 'telegram'. Lần gửi lại trả về 200
//     kèm dấu đã ghi trước đó, chứ không cộng tiền lần hai và cũng không trả
//     lỗi cho một con bot chỉ đang thử lại.
//
//  3. Gọi account.Recharge, tức có TRẢ HOA HỒNG. Bản trước gọi thẳng
//     AdjustBalance ở chính đường này, nên mọi khoản nạp qua Telegram không
//     bao giờ sinh hoa hồng, và không ai phát hiện ra cho tới khi người giới
//     thiệu đi hỏi.
func (s *Server) webhookRecharge(w http.ResponseWriter, r *http.Request) {
	secret := s.setting(settingTelegramWebhookSecret, "")
	if secret == "" {
		writeErr(w, http.StatusServiceUnavailable,
			"chưa đặt bí mật webhook nạp ví (telegram_webhook_secret)")
		return
	}
	given := r.Header.Get("X-Webhook-Secret")
	if !hmac.Equal([]byte(given), []byte(secret)) {
		writeErr(w, http.StatusUnauthorized, "bí mật webhook không đúng")
		return
	}

	var in struct {
		UserID     string `json:"user_id"`
		TelegramID int64  `json:"telegram_id"`
		// Amount tính bằng micro-credit, cùng đơn vị với mọi con số tiền khác.
		Amount int64  `json:"amount"`
		TxID   string `json:"tx_id"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	in.TxID = strings.TrimSpace(in.TxID)
	if in.TxID == "" {
		// Không có mã giao dịch thì không có gì để chống ghi hai lần, và một
		// khoản nạp ghi hai lần là tiền thật đi ra khỏi túi người vận hành.
		writeErr(w, http.StatusBadRequest, "thiếu tx_id")
		return
	}
	if in.Amount <= 0 {
		writeErr(w, http.StatusBadRequest, "số tiền nạp phải lớn hơn 0")
		return
	}

	userID, errUser := s.rechargeTarget(in.UserID, in.TelegramID)
	if errUser != nil {
		fail(w, errUser)
		return
	}

	balance, errRecharge := account.Recharge(s.db, userID, in.Amount,
		account.ReasonRecharge, in.TxID, "telegram", s.referralConfig())
	if errRecharge != nil {
		if errors.Is(errRecharge, account.ErrDuplicate) {
			// Mã giao dịch đã ghi rồi. Đây là thành công của lần trước, không
			// phải lỗi của lần này: trả 200 để con bot thôi thử lại.
			writeJSON(w, http.StatusOK, map[string]any{
				"status": "ok", "duplicate": true, "user_id": userID, "tx_id": in.TxID,
			})
			return
		}
		fail(w, errRecharge)
		return
	}
	s.audit(userID, "", "portal.wallet.recharge", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "user_id": userID, "balance": balance, "tx_id": in.TxID,
	})
}

// rechargeTarget tìm người nhận tiền theo mã người dùng hoặc mã Telegram.
//
// Nhận cả hai vì con bot biết mã Telegram của người đang chat với nó, còn
// trang quản trị biết mã người dùng; bắt bot tự tra một bảng nó không đọc được
// là bắt nó đoán.
func (s *Server) rechargeTarget(userID string, telegramID int64) (string, error) {
	if id := strings.TrimSpace(userID); id != "" {
		user, errUser := account.ByID(s.db, id)
		if errUser != nil {
			return "", errUser
		}
		return user.ID, nil
	}
	if telegramID != 0 {
		user, errUser := account.ByTelegramID(s.db, telegramID)
		if errUser != nil {
			return "", errUser
		}
		return user.ID, nil
	}
	return "", fmt.Errorf("%w: thiếu user_id hoặc telegram_id", account.ErrInvalidValue)
}
