package plugin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"golang.org/x/crypto/argon2"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// ---- Key update (rename, transfer, access lists, log mode) ----

type updateKeyBody struct {
	ID               string   `json:"id"`
	Name             *string  `json:"name"`
	UserID           *string  `json:"user_id"` // admin transfer
	AllowedModels    []string `json:"allowed_models"`
	AllowedProviders []string `json:"allowed_providers"`
	IPAllowlist      []string `json:"ip_allowlist"`
	RPM              *int     `json:"rpm"`
	LogMode          *string  `json:"log_mode"`
	Overflow         *bool    `json:"overflow_to_wallet"`
	ExpiresAt        *int64   `json:"expires_at"` // -1 = không bao giờ, 0 = để nguyên
	SetProviders     bool     `json:"set_providers"`
	SetModels        bool     `json:"set_models"`
	SetIP            bool     `json:"set_ip_allowlist"`
}

// mgmtUpdateKey ghi mọi thay đổi của một key trong MỘT transaction.
//
// Bản trước gọi tám phương thức Set* nối nhau, mỗi cái commit riêng. LogMode là
// cái duy nhất tự kiểm giá trị và nó nằm gần CUỐI chuỗi: gửi log_mode sai chính
// tả thì tên, chủ, hạn dùng, model, IP, RPM đều đã đổi xong, admin nhận đúng một
// câu 400 và không có gì trên màn hình nói cho họ biết bảy cột kia đã đổi.
//
// Chuyển chủ vẫn là một transaction RIÊNG (TransferWithPackages) đặt trước, vì nó
// phải kéo theo key_packages và có rào "đang có reservation mở" của riêng nó.
func mgmtUpdateKey(body []byte) ([]byte, error) {
	var in updateKeyBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.ID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	k, errKey := app.db.Keys().ByID(in.ID)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}

	// Tên rỗng bị TỪ CHỐI, không bỏ qua êm. Bản trước lặng lẽ giữ tên cũ rồi trả
	// 200 "updated", nên admin xoá tên, thấy báo đã lưu, tải lại thì tên cũ vẫn ở
	// đó và không hiểu vì sao.
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "tên key không được để trống"})
	}
	// Kiểm mọi giá trị TRƯỚC khi ghi bất cứ thứ gì: một transaction không cứu được
	// cái đã commit ở lần gọi trước, nên rào phải đứng trước cả lần ghi đầu tiên.
	if in.RPM != nil && *in.RPM < 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "RPM không được âm (0 = không giới hạn)"})
	}
	if in.LogMode != nil {
		if errMode := validLogMode(*in.LogMode); errMode != nil {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errMode.Error()})
		}
	}

	if in.UserID != nil && strings.TrimSpace(*in.UserID) == "" {
		// Bỏ trống owner = trả key về user hệ thống (key không thuộc ai nữa).
		sys, errSys := EnsureSystemUser(app.db)
		if errSys != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSys.Error()})
		}
		*in.UserID = sys.ID
	}
	if in.UserID != nil && *in.UserID != k.UserID {
		// Transfer to another user; block while a reservation is open.
		var open int
		_ = app.db.SQL().QueryRow(
			`SELECT COUNT(1) FROM reservations WHERE key_id = ? AND status = 'open'`, in.ID).Scan(&open)
		if open > 0 {
			return mgmtJSON(http.StatusConflict, map[string]string{"error": "key has an open reservation; retry later"})
		}
		if _, errTarget := app.db.Users().ByID(*in.UserID); errTarget != nil {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "target user not found"})
		}
		// Gói hạn mức mang bản chụp chủ nên phải đi cùng key, trong cùng transaction.
		// usage_records cố ý giữ chủ cũ: đó là lịch sử đã thu tiền.
		if errTransfer := app.db.Keys().TransferWithPackages(in.ID, *in.UserID); errTransfer != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errTransfer.Error()})
		}
		audit("admin", "key.transfer", in.ID, *in.UserID, "")
	}

	cols := []string{}
	vals := []any{}
	if in.Name != nil {
		cols = append(cols, "name")
		vals = append(vals, strings.TrimSpace(*in.Name))
	}
	// 0 nghĩa là "để nguyên hạn dùng", -1 là "không bao giờ hết hạn".
	if in.ExpiresAt != nil && *in.ExpiresAt != 0 {
		cols = append(cols, "expires_at")
		vals = append(vals, *in.ExpiresAt)
	}
	if in.SetModels {
		cols = append(cols, "allowed_models")
		vals = append(vals, store.EncodeJSONList(in.AllowedModels))
	}
	if in.SetProviders {
		cols = append(cols, "allowed_providers")
		vals = append(vals, store.EncodeJSONList(in.AllowedProviders))
	}
	if in.SetIP {
		cols = append(cols, "ip_allowlist")
		vals = append(vals, store.EncodeJSONList(in.IPAllowlist))
	}
	if in.RPM != nil {
		cols = append(cols, "rpm")
		vals = append(vals, *in.RPM)
	}
	if in.LogMode != nil {
		cols = append(cols, "log_mode")
		vals = append(vals, nullableLogMode(*in.LogMode))
	}
	if in.Overflow != nil {
		flag := 0
		if *in.Overflow {
			flag = 1
		}
		cols = append(cols, "overflow_to_wallet")
		vals = append(vals, flag)
	}
	if len(cols) > 0 {
		if errUpdate := app.db.Keys().UpdateFields(in.ID, cols, vals); errUpdate != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUpdate.Error()})
		}
	}
	audit("admin", "key.update", in.ID, k.UserID, strings.Join(cols, ","))
	return mgmtJSON(http.StatusOK, map[string]string{"id": in.ID, "status": "updated"})
}

// validLogMode và nullableLogMode nhân đôi rào của KeysRepo.SetLogMode, vì bản
// transaction không đi qua phương thức ấy nữa. Giữ nguyên tập giá trị: rỗng =
// theo cấu hình toàn cục.
func validLogMode(mode string) error {
	switch strings.TrimSpace(mode) {
	case "", "full", "standard", "error_only":
		return nil
	}
	return fmt.Errorf("chế độ ghi log không hợp lệ: %q (chỉ full|standard|error_only hoặc rỗng)", mode)
}

func nullableLogMode(mode string) any {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return nil
	}
	return mode
}

// ---- Key status (tạm tắt / bật lại / thu hồi) ----

// mgmtSetKeyStatus là đường DUY NHẤT để tắt một key mà không xoá nó.
//
// Trước endpoint này, trang admin chỉ có "Xoá key này": muốn dừng một key đang bị
// lạm dụng thì phải xoá vĩnh viễn, mất luôn cả gói và liên kết đơn hàng. Cổng
// admission đã tôn trọng Key.IsActive từ lâu (hooks.go), tức DB đã hiểu 'disabled'
// và 'banned' — chỉ thiếu đúng một cái nút.
func mgmtSetKeyStatus(body []byte) ([]byte, error) {
	var in struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if strings.TrimSpace(in.ID) == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	k, errKey := app.db.Keys().ByID(in.ID)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	// Thu hồi là một chiều: bật lại một key đã thu hồi thì cái nhãn "đã thu hồi"
	// mất hết ý nghĩa với người từng được thông báo là key đó đã chết.
	if k.Status == store.KeyStatusBanned && in.Status != store.KeyStatusBanned {
		return mgmtJSON(http.StatusConflict, map[string]string{
			"error": "key đã thu hồi thì không bật lại được, hãy tạo key mới"})
	}
	if errSet := app.db.Keys().SetStatus(in.ID, in.Status); errSet != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errSet.Error()})
	}
	audit("admin", "key.status", in.ID, k.UserID, in.Status)
	return mgmtJSON(http.StatusOK, map[string]string{"id": in.ID, "status": strings.TrimSpace(in.Status)})
}

// ---- Key account bindings (% share of upstream accounts) ----

func mgmtListBindings(keyID string) ([]byte, error) {
	if keyID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "key_id required"})
	}
	bindings, errList := scheduler.ListBindings(app.db, keyID)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"bindings": bindings})
}

type setBindingsBody struct {
	KeyID    string              `json:"key_id"`
	Bindings []scheduler.Binding `json:"bindings"`
}

func mgmtSetBindings(body []byte, force bool) ([]byte, error) {
	var in setBindingsBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.KeyID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "key_id required"})
	}
	if !force {
		for _, b := range in.Bindings {
			if !catalog.RefKnown(app.db, b.AccountRef) {
				return mgmtJSON(http.StatusBadRequest, map[string]any{
					"error":       "account_ref chưa từng xuất hiện trong catalog (chưa thấy CPA route tới). Dùng ?force=1 nếu chắc chắn.",
					"account_ref": b.AccountRef,
				})
			}
		}
	}
	if errSet := scheduler.SetBindings(app.db, in.KeyID, in.Bindings); errSet != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errSet.Error()})
	}
	audit("admin", "key.bindings", in.KeyID, "", fmt.Sprintf(`{"count":%d,"force":%t}`, len(in.Bindings), force))
	return mgmtJSON(http.StatusOK, map[string]string{"key_id": in.KeyID, "status": "saved"})
}

// ---- Upstream account catalog (R7) ----

func mgmtCatalogAccounts(provider string) ([]byte, error) {
	accounts, errList := app.db.UpstreamAccounts().List()
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	if provider != "" {
		filtered := accounts[:0]
		for _, acc := range accounts {
			if acc.Provider == provider {
				filtered = append(filtered, acc)
			}
		}
		accounts = filtered
	}
	type accountView struct {
		ID       string   `json:"id"`
		Provider string   `json:"provider"`
		BaseURL  string   `json:"base_url"`
		Models   []string `json:"models"`
		Source   string   `json:"source"`
		Status   string   `json:"status"`
		LastSeen int64    `json:"last_seen"`
	}
	out := make([]accountView, 0, len(accounts))
	for _, acc := range accounts {
		out = append(out, accountView{
			ID: acc.ID, Provider: acc.Provider, BaseURL: acc.BaseURL,
			Models: acc.Models, Source: acc.Source, Status: acc.Status,
			LastSeen: acc.LastSeen,
		})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"accounts": out})
}

func mgmtCatalogModels() ([]byte, error) {
	models, errModels := app.db.UpstreamAccounts().Models()
	if errModels != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errModels.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"models": models})
}

func mgmtCatalogProviders() ([]byte, error) {
	providers, errProviders := app.db.UpstreamAccounts().Providers()
	if errProviders != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errProviders.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"providers": providers})
}

// ---- User update (role, wallet mode, credit limit) ----

type updateUserBody struct {
	ID          string  `json:"id"`
	Role        *string `json:"role"`
	WalletMode  *string `json:"wallet_mode"`
	CreditLimit *int64  `json:"credit_limit"`
	Username    *string `json:"username"`
	Status      *string `json:"status"` // active|pending|disabled|banned
}

func mgmtUpdateUser(body []byte) ([]byte, error) {
	var in updateUserBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.ID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	current, errUser := app.db.Users().ByID(in.ID)
	if errUser != nil {
		if store.IsNotFound(errUser) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "không tìm thấy user"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUser.Error()})
	}
	cols, vals := []string{}, []any{}
	if in.Role != nil {
		if *in.Role != "user" && *in.Role != "admin" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "vai trò phải là user hoặc admin"})
		}
		cols, vals = append(cols, "role"), append(vals, *in.Role)
	}
	if in.WalletMode != nil {
		if *in.WalletMode != "prepaid" && *in.WalletMode != "postpaid" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "chế độ ví phải là prepaid hoặc postpaid"})
		}
		cols, vals = append(cols, "wallet_mode"), append(vals, *in.WalletMode)
	}
	if in.CreditLimit != nil {
		if *in.CreditLimit < 0 {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "hạn mức nợ không được âm"})
		}
		cols, vals = append(cols, "credit_limit"), append(vals, *in.CreditLimit)
	}
	if in.Username != nil && strings.TrimSpace(*in.Username) != "" {
		newName := strings.TrimSpace(*in.Username)
		if errName := store.ValidateUsername(newName); errName != nil {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errName.Error()})
		}
		// Đổi tên user hệ thống là một cái bẫy im lặng: EnsureSystemUser tìm nó
		// THEO USERNAME, nên sau khi đổi tên, lần tạo key không chọn chủ tiếp theo
		// sẽ tạo một user 'system' THỨ HAI, và số key cũ vẫn thuộc hàng đã đổi tên
		// — mồ côi khỏi đường key-không-chủ mà không có lỗi nào hiện ra.
		if current.Username == systemUsername && newName != systemUsername {
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": "không đổi tên được user hệ thống: mọi key không có chủ đang gán vào tên này",
			})
		}
		cols, vals = append(cols, "username"), append(vals, newName)
	}
	revokeSessions := false
	if in.Status != nil {
		// 'disabled' PHẢI nằm ở đây. Schema cho phép nó, UsersRepo.SetStatus cho
		// phép nó, modal cài đặt của cổng có sẵn option "tạm ngưng" — nhưng nhánh
		// này từng chỉ nhận active|pending|banned, nên chọn "tạm ngưng" rồi bấm Lưu
		// là chắc chắn nhận 400. Đó cũng là đường lưu trữ của user không xoá được,
		// nên thiếu nó thì không còn đường nào.
		switch *in.Status {
		case "active", "pending", "disabled", "banned":
			cols, vals = append(cols, "status"), append(vals, *in.Status)
		default:
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": "trạng thái phải là active, pending, disabled hoặc banned",
			})
		}
		// Mọi trạng thái khác active đều CHẶN đăng nhập (portal_extra.go) và chặn
		// luôn key phục vụ (policy.CheckUserStatus tại handleAuthenticate). Nên
		// phiên đang mở phải bị thu hồi cho cả ba, không riêng banned: để lại phiên
		// nghĩa là người bị tạm ngưng vẫn xem được trang mình cho tới khi hết hạn.
		revokeSessions = *in.Status != "active"
	}
	if len(cols) == 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "không có gì để cập nhật"})
	}
	// MỘT câu UPDATE trong MỘT transaction. Bản trước lặp trên một map và chạy
	// mỗi cột một câu riêng: đổi username sang tên đã có người dùng thì câu đó nổ
	// vì UNIQUE, còn các câu chạy trước nó ĐÃ commit, và thứ tự lặp trên map là
	// ngẫu nhiên nên lần nào cũng hỏng một nửa khác nhau.
	if errUpdate := app.db.Users().UpdateFields(in.ID, cols, vals); errUpdate != nil {
		if errors.Is(errUpdate, store.ErrDuplicate) {
			return duplicateUsernameJSON()
		}
		if store.IsNotFound(errUpdate) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "không tìm thấy user"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUpdate.Error()})
	}
	if revokeSessions {
		if _, errRevoke := app.db.Sessions().DeleteByUser(in.ID); errRevoke != nil {
			log.Printf("[mkp] revoke sessions on status change: %v", errRevoke)
		}
	}
	audit("admin", "user.update", "", in.ID, mustMarshalCompact(map[string]any{"fields": cols}))
	return mgmtJSON(http.StatusOK, map[string]string{"id": in.ID, "status": "updated"})
}

type resetPasswordBody struct {
	UserID   string `json:"user_id"`
	Password string `json:"password"`
}

func mgmtResetPassword(body []byte) ([]byte, error) {
	var in resetPasswordBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.UserID == "" || in.Password == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "user_id and password required"})
	}
	hash := argon2Hash(in.Password)
	if errSet := app.db.Users().SetPassword(in.UserID, hash); errSet != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
	}
	// Revoke sessions so the old password stops working everywhere.
	if _, errExec := app.db.SQL().Exec(`DELETE FROM sessions WHERE user_id = ?`, in.UserID); errExec != nil {
		log.Printf("[mkp] revoke sessions: %v", errExec)
	}
	audit("admin", "user.reset_password", "", in.UserID, "")
	return mgmtJSON(http.StatusOK, map[string]string{"status": "updated"})
}

// argon2Hash mirrors the portal's argon2id format so both login paths accept
// passwords set from either side.
func argon2Hash(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=4$%s$%s",
		hex.EncodeToString(salt), hex.EncodeToString(hash))
}

// ---- Admin session administration (P8) ----

func mgmtListUserSessions(userID string) ([]byte, error) {
	if userID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "user_id required"})
	}
	sessions, errList := app.db.Sessions().ListByUser(userID)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	type view struct {
		ID        string `json:"id"` // truncated token hash
		IP        string `json:"ip"`
		UserAgent string `json:"user_agent"`
		CreatedAt int64  `json:"created_at"`
		ExpiresAt int64  `json:"expires_at"`
	}
	out := make([]view, 0, len(sessions))
	for _, sess := range sessions {
		label := sess.TokenHash
		if len(label) > 12 {
			label = label[:12]
		}
		out = append(out, view{ID: label, IP: sess.IP, UserAgent: sess.UserAgent,
			CreatedAt: sess.CreatedAt, ExpiresAt: sess.ExpiresAt})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"sessions": out})
}

func mgmtDeleteUserSessions(userID string) ([]byte, error) {
	if userID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "user_id required"})
	}
	removed, errDelete := app.db.Sessions().DeleteByUser(userID)
	if errDelete != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errDelete.Error()})
	}
	audit("admin", "user.sessions_revoke", "", userID, fmt.Sprintf(`{"removed":%d}`, removed))
	return mgmtJSON(http.StatusOK, map[string]any{"user_id": userID, "removed": removed})
}
