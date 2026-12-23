package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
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
	// Phần hạn mức đi kèm NGAY trong danh sách, không bắt màn hình hỏi từng key:
	// bảng key nói "gói nào đang phục vụ, còn bao nhiêu" trên từng hàng, và một
	// trăm key là một trăm lời gọi nếu để màn hình tự hỏi. serving_plan là gói
	// máy chủ ĐÃ CHỌN, không phải màn hình suy từ thứ tự: chuỗi dự phòng còn xét
	// cửa sổ đã cạn và gói chờ gia hạn, chỉ máy chủ biết gói nào thật sự phục vụ.
	Plans       []plans.PlanView `json:"plans"`
	ServingPlan string           `json:"serving_plan,omitempty"`
	State       string           `json:"state"`
	StateTone   string           `json:"state_tone"`
}

// rowWithPlans gắn phần hạn mức vào một key.
func rowWithPlans(a *App, key keys.Key, now int64) (keyRow, error) {
	view, errView := plans.BuildView(a.DB, plans.KeyFacts{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, now)
	if errView != nil {
		return keyRow{}, errView
	}
	return keyRow{
		Key: key, Masked: key.Masked(),
		Plans: view.Plans, ServingPlan: view.ServingPlan,
		State: view.State, StateTone: view.StateTone,
	}, nil
}

// rowsWithPlans gắn phần hạn mức vào CẢ danh sách bằng đường chỉ đọc.
//
// KHÔNG gọi rowWithPlans trong vòng lặp, và đó là điểm chính: hàm ấy đi qua
// plans.BuildView, mà BuildView mở hai giao dịch GHI cộng một lần quét trọn
// bảng gói cho mỗi key. Một trang chỉ để xem không được ghi, và lượt dọn vẫn
// chạy ở trang chi tiết key, trong refreshLoop, và trong giao dịch của đường
// tính tiền.
func rowsWithPlans(a *App, list []keys.Key) ([]keyRow, error) {
	now := store.Now()
	facts := make([]plans.KeyFacts, 0, len(list))
	for _, k := range list {
		facts = append(facts, plans.KeyFacts{
			ID: k.ID, Status: k.Status, ExpiresAt: k.ExpiresAt,
		})
	}
	views, errViews := plans.ReadViews(a.DB, facts, now)
	if errViews != nil {
		return nil, errViews
	}
	out := make([]keyRow, 0, len(list))
	for _, k := range list {
		view := views[k.ID]
		out = append(out, keyRow{
			Key: k, Masked: k.Masked(),
			Plans: view.Plans, ServingPlan: view.ServingPlan,
			State: view.State, StateTone: view.StateTone,
		})
	}
	return out, nil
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
		rows, errRows := rowsWithPlans(a, list)
		if errRows != nil {
			return nil, errRows
		}
		return map[string]any{"keys": rows}, nil
	}
	if id := c.Str("id"); id != "" {
		key, errRead := keys.ByID(a.DB, id)
		if errRead != nil {
			return nil, errRead
		}
		row, errRow := rowWithPlans(a, key, store.Now())
		if errRow != nil {
			return nil, errRow
		}
		return map[string]any{"keys": []keyRow{row}}, nil
	}
	// CON TRỎ THEO GIÁ TRỊ, KHÔNG PHẢI OFFSET. Một key mới sinh ra giữa hai lần
	// bấm sẽ đẩy cả danh sách xuống một hàng, và OFFSET đọc lại đúng hàng đã
	// xem trong khi bỏ mất hàng kế. Con trỏ mang mốc tạo và mã của hàng cuối
	// nên nó không bị dịch.
	limit, _ := c.limit(100, 500)
	list, tiếp, errList := keys.Page(a.DB, keys.PageOpt{
		Limit: int(limit),
		Cursor: keys.Cursor{
			CreatedAt: c.Int("cursor_at", 0),
			ID:        c.Str("cursor_id"),
		},
	})
	if errList != nil {
		return nil, errList
	}
	rows, errRows := rowsWithPlans(a, list)
	if errRows != nil {
		return nil, errRows
	}
	out := map[string]any{"keys": rows}
	if !tiếp.Empty() {
		out["next_cursor"] = tiếp
	}
	return out, nil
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
	BindingMode      string   `json:"binding_mode"`
	BindingStrategy  string   `json:"binding_strategy"`

	// Attach là phần gắn gói, đi CÙNG lời gọi tạo key.
	//
	// Bắt buộc ở đường tạo key, và đó là luật người vận hành chốt: user không tạo được
	// key, nên gói là điều kiện tiên quyết để có key. Bản trước trang quản trị
	// gọi hai tuyến rời nhau rồi chỉ hiện một câu nhắc khi việc thứ hai hỏng,
	// nên một key trắng nằm lại trong danh sách — và trạng thái ấy còn được
	// đặt tên sẵn là StateNoPackage, tức nó đã xảy ra đủ nhiều để có tên.
	Attach *attachInput `json:"attach"`
}

// attachInput là thân gắn gói dùng chung cho hai đường: gắn thêm vào key có
// sẵn, và gắn ngay lúc tạo key.
type attachInput struct {
	PackageID     string      `json:"package_id"`
	QuotaMode     string      `json:"quota_mode"`
	GroupPriority int         `json:"group_priority"`
	ValidUntil    int64       `json:"valid_until"`
	Lines         []lineInput `json:"lines"`
	// PkgRefs là nguồn được dùng của gói admin tự đặt. Rỗng là mọi nguồn.
	PkgRefs []string `json:"pkg_refs"`
	// ExtraLines là GIỚI HẠN RIÊNG CHO KEY NÀY khi gắn một gói có sẵn: thêm
	// vào cùng grant, chạy theo phép VÀ với các dòng của gói (vd "gói 100M
	// token, riêng opus tối đa 20M"). Gói trong danh mục không đổi.
	ExtraLines []lineInput `json:"extra_lines"`
}

func (in keyInput) toCreate() keys.CreateInput {
	return keys.CreateInput{
		ID: in.ID, UserID: in.UserID, Name: in.Name, ExpiresAt: in.ExpiresAt,
		OverflowToWallet: in.OverflowToWallet, AllowedModels: in.AllowedModels,
		AllowedProviders: in.AllowedProviders, IPAllowlist: in.IPAllowlist,
		RPM: in.RPM, LogMode: in.LogMode,
		BindingMode: in.BindingMode, BindingStrategy: in.BindingStrategy,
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
	// GÓI LÀ ĐIỀU KIỆN TIÊN QUYẾT ĐỂ CÓ KEY.
	//
	// Luật người vận hành chốt: user không tạo được key, nên mọi key đều ra đời cùng một
	// gói. Đường quản trị cũng phải theo, nếu không nó là cái cửa hậu duy nhất
	// sinh ra key trắng — và trạng thái ấy đã xảy ra đủ nhiều để có tên sẵn
	// trong mã (StateNoPackage).
	if in.Attach == nil {
		return nil, fmt.Errorf("%w: tạo key phải kèm gói hoặc dòng hạn mức", errBadRequest)
	}
	in.ID = NewKeyID()
	attach, errBuild := a.lờiGắn(*in.Attach, in.ID, in.UserID)
	if errBuild != nil {
		return nil, errBuild
	}

	// MỘT GIAO DỊCH cho cả hai việc. Bản trước trang quản trị gọi hai tuyến
	// rời nhau rồi chỉ hiện một câu nhắc khi việc thứ hai hỏng, nên key trắng
	// nằm lại trong danh sách.
	var key keys.Key
	var plaintext string
	var group plans.Group
	if errTx := a.DB.Tx(func(tx *sql.Tx) error {
		k, pt, errCreate := keys.CreateTx(tx, a.Secret, in.toCreate())
		if errCreate != nil {
			return errCreate
		}
		key, plaintext = k, pt
		attach.KeyID, attach.UserID = k.ID, k.UserID
		g, errAttach := plans.AttachTx(tx, attach)
		if errAttach != nil {
			return errAttach
		}
		group = g
		return nil
	}); errTx != nil {
		return nil, errTx
	}
	c.auditKeyID, c.auditDetail = key.ID, auditText(key.Name)+", "+góiGắn(attach.PackageID)
	// Chuỗi nguyên văn đi ra ĐÚNG MỘT LẦN, ngay tại đây. Không đường nào đọc
	// lại được nó nếu không có khoá giải mã.
	return map[string]any{
		"key": keyRow{Key: key, Masked: key.Masked()}, "plaintext": plaintext,
		"group": group,
	}, nil
}

func keysDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	// Bộ đếm rate limit trong bộ nhớ giữ dấu vết theo mã key. Xoá key mà
	// không quên dấu vết là để lại một hàng sống mãi trong bộ nhớ, và nếu một
	// key mới trùng mã thì nó thừa hưởng số lần gọi của key đã xoá. Comment
	// của policy.Forget dặn đúng điều này, và trước bản này không ai gọi nó.
	defer policy.Forget(id)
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
	// Chủ mới phải tồn tại. Cùng phép canh mà đường tạo key đã làm: thiếu nó
	// thì một user_id gõ sai biến key thành key không có chủ đọc được.
	if in.UserID != "" {
		if _, errUser := lookupUser(a, in.UserID); errUser != nil {
			return nil, errUser
		}
	}
	cũ, errOld := keys.ByID(a.DB, in.ID)
	if errOld != nil {
		return nil, errOld
	}
	if errUpdate := keys.Update(a.DB, in.ID, in.toCreate()); errUpdate != nil {
		return nil, errUpdate
	}
	key, errRead := keys.ByID(a.DB, in.ID)
	if errRead != nil {
		return nil, errRead
	}
	var đổi sổĐổi
	đổi.key(cũ, key)
	c.auditDetail = đổi.String()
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
	if status != keys.StatusActive {
		// Key bị tắt hoặc bị khoá thì bộ đếm của nó không còn nghĩa gì.
		defer policy.Forget(id)
	}
	cũ, errOld := keys.ByID(a.DB, id)
	if errOld != nil {
		return nil, errOld
	}
	if errSet := keys.SetStatus(a.DB, id, status); errSet != nil {
		return nil, errSet
	}
	var đổi sổĐổi
	đổi.ô("trạng thái", trạngTháiKey(cũ.Status), trạngTháiKey(status))
	c.auditDetail = đổi.String()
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

// keysRegenerate đổi CHUỖI của key mà giữ nguyên key.
//
// Đây là việc cần khi chuỗi bị lộ, và nó KHÁC xoá key rồi tạo key mới: xem
// comment của keys.Regenerate về chỗ lịch sử trỏ tới. Chuỗi nguyên văn trả về
// đúng một lần ở đây; sau đó chỉ còn đường lộ lại key.
func keysRegenerate(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	key, plaintext, errRegen := keys.Regenerate(a.DB, a.Secret, id)
	if errRegen != nil {
		return nil, errRegen
	}
	return map[string]any{"id": key.ID, "plaintext": plaintext,
		"masked": key.Masked()}, nil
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
	return map[string]any{"bindings": bindingViews(a, keyID, list)}, nil
}

// bindingInput là một dòng ràng buộc gửi lên.
type bindingInput struct {
	AccountRef     string `json:"account_ref"`
	SharePercent   int    `json:"share_percent"`
	Priority       int    `json:"priority"`
	Enabled        bool   `json:"enabled"`
	CapKind        string `json:"cap_kind"`
	CapDimension   string `json:"cap_dimension"`
	CapAmount      int64  `json:"cap_amount"`
	CapWindowHours int64  `json:"cap_window_hours"`
}

// normalizeCap kiểm ba trường trần; rỗng là không trần. Chu kỳ 0 giờ của trần tay
// là trần TRỌN ĐỜI, như trần của gói trên credential (scheduler.BindingUsage).
func normalizeCap(b *bindingInput) error {
	switch b.CapKind {
	case "":
		b.CapKind = "none"
	case "none", "manual", "quota_percent":
	default:
		return fmt.Errorf("%w: cap_kind %q không hợp lệ", errBadRequest, b.CapKind)
	}
	switch b.CapDimension {
	case "":
		b.CapDimension = "token"
	case "token", "request", "credit":
	default:
		return fmt.Errorf("%w: cap_dimension %q không hợp lệ", errBadRequest, b.CapDimension)
	}
	if b.CapAmount < 0 || b.CapWindowHours < 0 {
		return fmt.Errorf("%w: trần và cửa sổ phải >= 0", errBadRequest)
	}
	if b.CapKind == "quota_percent" && b.CapAmount > 100 {
		return fmt.Errorf("%w: phần trăm quota tối đa 100", errBadRequest)
	}
	return nil
}

// bindingView là một ràng buộc kèm phần đã dùng trong cửa sổ của nó, để trang
// key vẽ thanh tiến độ mà không phải hỏi thêm.
type bindingView struct {
	scheduler.Binding
	Used int64 `json:"used"`
}

func bindingViews(a *App, keyID string, list []scheduler.Binding) []bindingView {
	out := make([]bindingView, 0, len(list))
	for _, b := range list {
		used, _ := scheduler.BindingUsage(a.DB, keyID, b)
		out = append(out, bindingView{Binding: b, Used: used})
	}
	return out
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
	for i := range in.Bindings {
		if errCap := normalizeCap(&in.Bindings[i]); errCap != nil {
			return nil, errCap
		}
	}
	if !in.Force {
		for _, b := range in.Bindings {
			// Hàng đã tắt không chặn lượt gọi nào, nên credential của nó có đã
			// rời CPA cũng không sao. Đòi nó còn sống thì trạng thái tắt không
			// lưu được đúng lúc cần tắt nhất.
			if !b.Enabled {
				continue
			}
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
					(key_id, account_ref, share_percent, priority, enabled,
					 cap_kind, cap_dimension, cap_amount, cap_window_hours, created_at)
				VALUES (?,?,?,?,?,?,?,?,?,?)`,
				in.KeyID, b.AccountRef, share, b.Priority, enabled,
				b.CapKind, b.CapDimension, b.CapAmount, b.CapWindowHours, now); errIns != nil {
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
	var đangBật []string
	for _, b := range list {
		if b.Enabled {
			đangBật = append(đangBật, b.AccountRef)
		}
	}
	c.auditDetail = fmt.Sprintf("gán %d credential, %d đang bật", len(list), len(đangBật))
	if len(đangBật) > 0 {
		c.auditDetail += ": " + strings.Join(đangBật, ", ")
	}
	return map[string]any{"bindings": bindingViews(a, in.KeyID, list)}, nil
}
