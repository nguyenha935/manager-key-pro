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
	"errors"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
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

func (quotaAdapter) Groups(tx *sql.Tx, keyID string, now int64, requested, resolved string) ([]money.Group, error) {
	groups, err := plans.EligibleChainForTx(tx, keyID, now, requested, resolved)
	if err != nil {
		return nil, err
	}
	out := make([]money.Group, 0, len(groups))
	for _, g := range groups {
		out = append(out, money.Group{ID: g.ID})
	}
	return out, nil
}

func (quotaAdapter) Charge(tx *sql.Tx, keyPackageID string, amount int64,
	meta money.MoveMeta) error {
	return plans.ChargeTxAs(tx, moveInput(keyPackageID, amount, meta))
}

// GroupLines đọc lại các dòng của đúng nhóm đã nhận lượt. Dòng đã gỡ hoặc đã
// tắt không có mặt (GroupsFrom bỏ chúng), nên gói admin gỡ giữa lượt không gánh
// thêm gì nữa.
func (quotaAdapter) GroupLines(tx *sql.Tx, keyID, groupID, requested, resolved, provider, authID string) ([]money.Line, error) {
	group, err := plans.LoadGroupTx(tx, keyID, groupID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := make([]money.Line, 0, len(group.Members))
	for _, m := range group.Members {
		if !m.AppliesToCall(requested, resolved, provider, authID) {
			continue
		}
		lines = append(lines, money.Line{KeyPackageID: m.ID, Dimension: m.Dimension})
	}
	return lines, nil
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

// walletAdapter cho gói tiền dùng ví: một đường đổi số dư, một đường đọc.
type walletAdapter struct{}

func (walletAdapter) Adjust(tx *sql.Tx, userID string, delta int64,
	reason, refID, channel, keyID string) (int64, error) {
	return account.AdjustBalance(tx, userID, delta, reason, refID, channel, keyID)
}

func (walletAdapter) Spendable(tx *sql.Tx, userID string) (int64, error) {
	return account.Spendable(tx, userID)
}

// gateAdapter chạy các phép canh của cổng vào theo đúng thứ tự đã định.
//
// Thứ tự không tuỳ tiện: phép rẻ và chắc chắn đứng trước phép đắt. Trạng thái
// chủ key đứng sau trạng thái key vì nó phải đọc thêm một bảng; danh sách model
// đứng trước danh sách địa chỉ vì nó bắt được nhiều lỗi cấu hình hơn; số lượt
// mỗi phút đứng cuối vì nó có tác dụng phụ là ghi nhận một lượt.
type gateAdapter struct {
	db           *store.DB
	served       func(string) (bool, bool)
	servedByKind func(kind, model string) (bool, bool)
}

func (g gateAdapter) Check(in request.GateInput) request.Decision {
	servedFn := g.served
	if g.servedByKind != nil {
		kind := in.Kind
		servedFn = func(m string) (bool, bool) { return g.servedByKind(kind, m) }
	}
	gateIn := policy.GateInput{
		Key: policy.Key{
			ID:            in.Key.ID,
			Status:        in.Key.Status,
			ExpiresAt:     in.Key.ExpiresAt,
			AllowedModels: in.Key.AllowedModels,
			IPAllowlist:   in.Key.IPAllowlist,
			RPM:           in.Key.RPM,
		},
		Model:         in.Model,
		ResolvedModel: in.ResolvedModel,
		ClientIP:      in.ClientIP,
		IsCount:       in.IsCount,
		Served:        servedFn,
	}
	if user, err := account.ByID(g.db, in.Key.UserID); err == nil {
		gateIn.UserStatus = user.Status
	} else if isNotFound(err) {
		gateIn.UserMissing = true
	} else {
		gateIn.UserReadError = true
	}

	verdict := policy.Decide(gateIn)
	if verdict.Allowed {
		return request.Decision{Allowed: true}
	}
	return request.Decision{
		Allowed:    false,
		Code:       verdict.Code,
		Message:    verdict.Message,
		HTTPStatus: verdict.HTTPStatus,
		RetryAfter: verdict.RetryAfter,
	}
}

// servedAdapter trả lời hệ có phục vụ model này không.
//
// Bản chụp được đọc lại mỗi lần hỏi, và gói danh mục tự lo phần đệm theo thời
// gian sống. Chưa biết thì cho qua, và đó là chiều an toàn có chủ đích.
//
// own hỏi các đường plugin tự phục vụ (nguồn embedding riêng, nguồn System
// One). Model của chúng không bao giờ có trong /v1/models của CPA, nên chỉ hỏi
// danh sách của CPA là chặn chúng bằng model_not_served.
type servedAdapter struct {
	db  *store.DB
	own func(string) bool
}

func (s servedAdapter) Serves(model string) (bool, bool) {
	ok, known := catalog.ServedLookup(s.db)(model)
	if !ok && s.own != nil && s.own(model) {
		return true, true
	}
	return ok, known
}

// SettingTrustedIPHeader là tên tiêu đề mang địa chỉ người gọi thật.
//
// Rỗng là mặc định và nghĩa là KHÔNG tin tiêu đề nào. Người vận hành đứng sau
// Cloudflare khai "Cf-Connecting-Ip", đứng sau nginx khai "X-Real-Ip". Plugin
// không tự đoán được vì nó không nhìn thấy địa chỉ kết nối trực tiếp.
const SettingTrustedIPHeader = "trusted_ip_header"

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

func (s settingsAdapter) TrustedIPHeader() string {
	return strings.TrimSpace(settingString(s.db, SettingTrustedIPHeader))
}
