// Package core nối các gói nghiệp vụ lại với nhau và cài đặt mặt tiếp xúc mà
// cổng ABI gọi tới.
//
// Ở đây không có luật nghiệp vụ nào. Mỗi kiểu trong tệp này chỉ làm một việc:
// dịch giữa mặt tiếp xúc mà một gói KHAI CẦN và mặt tiếp xúc mà gói khác CUNG
// CẤP. Tách ra như vậy để gói tiền kiểm thử được mà không phải dựng cả kho gói,
// và để chỗ nào phụ thuộc vào chỗ nào đọc được bằng mắt.
package core

import (
	"database/sql"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// quotaAdapter cho gói tiền dùng gói hạn mức.
//
// Mọi hàm đều nhận giao dịch đang mở chứ không nhận kết nối chung. Với SQLite
// ở chế độ WAL, đọc qua một kết nối khác sẽ thấy ảnh chụp TRƯỚC giao dịch, nên
// phần hạn mức vừa trừ không hiện ra và phép tràn sang nhóm kế sẽ tính trên số
// cũ; còn ghi qua kết nối khác thì đụng khoá ghi mà chính giao dịch này đang
// giữ.
//
// Riêng RenewDue cầm kết nối chung chứ không cầm giao dịch, vì nó phải chốt
// từng lần đẩy chu kỳ một.
type quotaAdapter struct{ db *store.DB }

func (quotaAdapter) Groups(tx *sql.Tx, keyID string, now int64) ([]money.Group, error) {
	groups, err := plans.EligibleChainTx(tx, keyID, now)
	if err != nil {
		return nil, err
	}
	out := make([]money.Group, 0, len(groups))
	for _, g := range groups {
		lines := make([]money.Line, 0, len(g.Members))
		for _, m := range g.Members {
			lines = append(lines, money.Line{KeyPackageID: m.ID, Dimension: m.Dimension})
		}
		out = append(out, money.Group{ID: g.ID, Lines: lines})
	}
	return out, nil
}

func (quotaAdapter) Consume(tx *sql.Tx, keyPackageID string, amount int64,
	meta money.MoveMeta) (int64, error) {
	return plans.ConsumeTxAs(tx, moveInput(keyPackageID, amount, meta))
}

func (quotaAdapter) Refund(tx *sql.Tx, keyPackageID string, amount int64,
	meta money.MoveMeta) error {
	return plans.RefundTxAs(tx, moveInput(keyPackageID, amount, meta))
}

func (quotaAdapter) MarkStates(tx *sql.Tx, keyID string, now int64) error {
	return plans.MarkStatesTx(tx, keyID, now)
}

func (q quotaAdapter) RenewDue(keyID string, now int64) error {
	return plans.RenewDue(q.db, keyID, now)
}

func moveInput(keyPackageID string, amount int64, meta money.MoveMeta) plans.MoveInput {
	return plans.MoveInput{
		KeyPackageID: keyPackageID,
		KeyID:        meta.KeyID,
		RequestID:    meta.RequestID,
		Action:       meta.Action,
		Delta:        amount,
		Actor:        meta.Actor,
	}
}

// walletAdapter cho gói tiền dùng ví. Đúng một hàm, vì ví chỉ có đúng một
// đường đổi số dư.
type walletAdapter struct{}

func (walletAdapter) Adjust(tx *sql.Tx, userID string, delta int64,
	reason, refID, channel, keyID string) (int64, error) {
	return account.AdjustBalance(tx, userID, delta, reason, refID, channel, keyID)
}

// gateAdapter chạy các phép canh của cổng vào theo đúng thứ tự đã định.
//
// Thứ tự không tuỳ tiện: phép rẻ và chắc chắn đứng trước phép đắt. Trạng thái
// chủ key đứng sau trạng thái key vì nó phải đọc thêm một bảng; danh sách model
// đứng trước danh sách địa chỉ vì nó bắt được nhiều lỗi cấu hình hơn; số lượt
// mỗi phút đứng cuối vì nó có tác dụng phụ là ghi nhận một lượt.
type gateAdapter struct {
	db     *store.DB
	served func(string) (bool, bool)
}

func (g gateAdapter) Check(in request.GateInput) request.Decision {
	key := policy.Key{
		ID:               in.Key.ID,
		Status:           in.Key.Status,
		ExpiresAt:        in.Key.ExpiresAt,
		AllowedModels:    in.Key.AllowedModels,
		AllowedProviders: in.Key.AllowedProviders,
		IPAllowlist:      in.Key.IPAllowlist,
		RPM:              in.Key.RPM,
	}

	if ok, code, msg, retry := policy.CheckKeyStatus(key, store.Now()); !ok {
		return deny(code, msg, retry, 403)
	}
	// Chủ key không đọc được vì lỗi tạm thời thì CHO QUA: chặn ở đây biến một
	// lần nghẽn cơ sở dữ liệu thành mất toàn bộ lưu lượng, mà trạng thái key
	// thì vừa kiểm ở trên rồi. Chủ key KHÔNG TỒN TẠI thì chặn, vì đó không
	// phải lỗi tạm thời.
	if user, err := account.ByID(g.db, in.Key.UserID); err == nil {
		if ok, code, msg, retry := policy.CheckUserStatus(user.Status); !ok {
			return deny(code, msg, retry, 403)
		}
	} else if isNotFound(err) {
		return deny("user_blocked", "chủ key không còn tồn tại", 0, 403)
	}

	if ok, code, msg, retry := policy.CheckModel(key, in.Model, in.ResolvedModel); !ok {
		return deny(code, msg, retry, 403)
	}
	if ok, code, msg, retry := policy.CheckModelServed(in.Model, in.ResolvedModel, g.served); !ok {
		return deny(code, msg, retry, 404)
	}
	if ok, code, msg, retry := policy.CheckIP(key, in.ClientIP); !ok {
		return deny(code, msg, retry, 403)
	}
	// Lượt đếm token KHÔNG tính vào số lượt mỗi phút. Chúng đi rất dày trước
	// mỗi lượt chat thật, nên tính chúng vào là để một key bình thường tự khoá
	// mình bằng chính các lượt đếm của nó.
	if !in.IsCount {
		if ok, code, msg, retry := policy.CheckRPM(key); !ok {
			return deny(code, msg, retry, 429)
		}
	}
	return request.Decision{Allowed: true}
}

func deny(code any, message string, retryAfter, status int) request.Decision {
	return request.Decision{
		Allowed:    false,
		Code:       toCode(code),
		Message:    message,
		HTTPStatus: status,
		RetryAfter: retryAfter,
	}
}

// servedAdapter trả lời máy chủ có phục vụ model này không.
//
// Bản chụp được đọc lại mỗi lần hỏi, và gói danh mục tự lo phần đệm theo thời
// gian sống. Chưa biết thì cho qua, và đó là chiều an toàn có chủ đích.
type servedAdapter struct{ db *store.DB }

func (s servedAdapter) Serves(model string) (bool, bool) {
	return catalog.ServedLookup(s.db)(model)
}

// settingsAdapter đọc bảng cài đặt.
type settingsAdapter struct{ db *store.DB }

func (s settingsAdapter) LogMode() string {
	if v := settingString(s.db, "log_mode_global"); v != "" {
		return v
	}
	return "normal"
}

func (s settingsAdapter) FullLogRetentionHours() int {
	if n := settingInt(s.db, "full_log_retention_hours"); n > 0 {
		return n
	}
	return 72
}

// SettingHoldScale là khoá cài đặt giữ hệ số hold.
const SettingHoldScale = "hold_scale"

// HoldScale đọc hệ số hold. Chuỗi rỗng là chưa ai đặt, trả mặc định; một số 0
// ghi rõ ràng là người vận hành tắt hold.
func (s settingsAdapter) HoldScale() float64 {
	raw := strings.TrimSpace(settingString(s.db, SettingHoldScale))
	if raw == "" {
		return pricing.DefaultHoldScale
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return pricing.DefaultHoldScale
	}
	return v
}
