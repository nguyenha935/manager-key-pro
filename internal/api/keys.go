package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// NewKeyID sinh mã cho một key mới.
//
// Gói keys nhận mã từ người gọi chứ không tự sinh, nên nó phải sinh ở đây. Hàm
// được xuất ra để mkpctl dùng chung đúng một cách đặt mã: hai cách đặt mã cho
// cùng một bảng là thứ chỉ lộ ra khi đã có dữ liệu thật.
func NewKeyID() string {
	var raw [10]byte
	if _, errRand := rand.Read(raw[:]); errRand != nil {
		// crypto/rand không hỏng trên một hệ đang chạy được; nếu nó hỏng thì
		// tiếp tục với một mã đoán được là tệ hơn dừng hẳn.
		panic(fmt.Sprintf("sinh mã key: %v", errRand))
	}
	return "k_" + hex.EncodeToString(raw[:])
}

// keyRow là một key trên màn hình danh sách: dạng che của chuỗi key đi kèm để
// giao diện không phải tự ghép lại.
type keyRow struct {
	keys.Key
	Masked string `json:"masked"`
}

func rowsOf(list []keys.Key) []keyRow {
	out := make([]keyRow, 0, len(list))
	for _, k := range list {
		out = append(out, keyRow{Key: k, Masked: k.Masked()})
	}
	return out
}

func keysList(a *App, c *Ctx) (any, error) {
	if userID := c.Str("user_id"); userID != "" {
		list, errList := keys.ByUser(a.DB, userID)
		if errList != nil {
			return nil, errList
		}
		return map[string]any{"keys": rowsOf(list)}, nil
	}
	limit, offset := c.limit(100, 500)
	list, errList := keys.List(a.DB, int(limit), int(offset))
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"keys": rowsOf(list)}, nil
}

// keyInput là thân của tạo và sửa key.
type keyInput struct {
	ID               string   `json:"id"`
	UserID           string   `json:"user_id"`
	Name             string   `json:"name"`
	ExpiresAt        int64    `json:"expires_at"`
	OverflowToWallet bool     `json:"overflow_to_wallet"`
	AllowedModels    []string `json:"allowed_models"`
	AllowedProviders []string `json:"allowed_providers"`
	IPAllowlist      []string `json:"ip_allowlist"`
	RPM              int      `json:"rpm"`
	LogMode          string   `json:"log_mode"`
}

func (in keyInput) toCreate() keys.CreateInput {
	return keys.CreateInput{
		ID: in.ID, UserID: in.UserID, Name: in.Name, ExpiresAt: in.ExpiresAt,
		OverflowToWallet: in.OverflowToWallet, AllowedModels: in.AllowedModels,
		AllowedProviders: in.AllowedProviders, IPAllowlist: in.IPAllowlist,
		RPM: in.RPM, LogMode: in.LogMode,
	}
}

func keysCreate(a *App, c *Ctx) (any, error) {
	var in keyInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.UserID == "" {
		return nil, fmt.Errorf("%w: thiếu user_id", errBadRequest)
	}
	if _, errUser := lookupUser(a, in.UserID); errUser != nil {
		return nil, errUser
	}
	in.ID = NewKeyID()
	key, plaintext, errCreate := keys.Create(a.DB, a.Secret, in.toCreate())
	if errCreate != nil {
		return nil, errCreate
	}
	// Chuỗi nguyên văn đi ra ĐÚNG MỘT LẦN, ngay tại đây. Không đường nào đọc
	// lại được nó nếu không có khoá giải mã.
	return map[string]any{"key": keyRow{Key: key, Masked: key.Masked()}, "plaintext": plaintext}, nil
}

func keysDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if errDelete := keys.Delete(a.DB, id); errDelete != nil {
		return nil, errDelete
	}
	return map[string]any{"deleted": id}, nil
}

func keysUpdate(a *App, c *Ctx) (any, error) {
	var in keyInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id", errBadRequest)
	}
	if errUpdate := keys.Update(a.DB, in.ID, in.toCreate()); errUpdate != nil {
		return nil, errUpdate
	}
	key, errRead := keys.ByID(a.DB, in.ID)
	if errRead != nil {
		return nil, errRead
	}
	return map[string]any{"key": keyRow{Key: key, Masked: key.Masked()}}, nil
}

func keysStatus(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	status, errStatus := c.Require("status")
	if errStatus != nil {
		return nil, errStatus
	}
	if errSet := keys.SetStatus(a.DB, id, status); errSet != nil {
		return nil, errSet
	}
	return map[string]any{"id": id, "status": status}, nil
}

func keysReveal(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	plaintext, errReveal := keys.Reveal(a.DB, a.Secret, id)
	if errReveal != nil {
		return nil, errReveal
	}
	return map[string]any{"id": id, "plaintext": plaintext}, nil
}

// ---------------------------------------------------- ràng buộc credential

func bindingsList(a *App, c *Ctx) (any, error) {
	keyID, errKey := c.Require("key_id")
	if errKey != nil {
		return nil, errKey
	}
	list, errList := scheduler.ListBindings(a.DB, keyID)
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"bindings": list}, nil
}

// bindingInput là một dòng ràng buộc gửi lên.
type bindingInput struct {
	AccountRef   string `json:"account_ref"`
	SharePercent int    `json:"share_percent"`
	Priority     int    `json:"priority"`
	Enabled      bool   `json:"enabled"`
}

func bindingsSet(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID    string         `json:"key_id"`
		Force    bool           `json:"force"`
		Bindings []bindingInput `json:"bindings"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id", errBadRequest)
	}
	if _, errKey := keys.ByID(a.DB, in.KeyID); errKey != nil {
		return nil, errKey
	}
	// Gõ sai một account_ref làm key lặng lẽ không đi tới đâu, nên chặn ở đây.
	// force bỏ qua phép kiểm cho trường hợp credential vừa thêm mà danh mục
	// chưa quét lại.
	if !in.Force {
		for _, b := range in.Bindings {
			known, errKnown := catalog.RefKnown(a.DB, b.AccountRef)
			if errKnown != nil {
				return nil, errKnown
			}
			if !known {
				return nil, fmt.Errorf("%w: credential %q không có trong danh mục",
					errBadRequest, b.AccountRef)
			}
		}
	}
	now := store.Now()
	errTx := a.DB.Tx(func(tx *sql.Tx) error {
		// Thay trọn bộ trong một giao dịch: một key nửa cũ nửa mới sẽ chia lượt
		// theo một cấu hình chưa ai đặt.
		if _, errDel := tx.Exec(`DELETE FROM key_account_bindings WHERE key_id = ?`, in.KeyID); errDel != nil {
			return fmt.Errorf("xoá ràng buộc cũ: %w", errDel)
		}
		for _, b := range in.Bindings {
			enabled := 0
			if b.Enabled {
				enabled = 1
			}
			share := b.SharePercent
			if share <= 0 || share > 100 {
				share = 100
			}
			if _, errIns := tx.Exec(`
				INSERT INTO key_account_bindings
					(key_id, account_ref, share_percent, priority, enabled, created_at)
				VALUES (?,?,?,?,?,?)`,
				in.KeyID, b.AccountRef, share, b.Priority, enabled, now); errIns != nil {
				return fmt.Errorf("ghi ràng buộc %q: %w", b.AccountRef, errIns)
			}
		}
		return nil
	})
	if errTx != nil {
		return nil, errTx
	}
	list, errList := scheduler.ListBindings(a.DB, in.KeyID)
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"bindings": list}, nil
}
