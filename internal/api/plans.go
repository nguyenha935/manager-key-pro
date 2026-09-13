package api

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// lineInput là một dòng hạn mức gửi lên. TotalAmount là con trỏ vì "không giới
// hạn" và "chặn hẳn" là hai chuyện khác nhau, và cả hai phải đi qua được JSON
// mà không lẫn: null là không giới hạn, 0 là chặn hẳn.
type lineInput struct {
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
	WindowHours int64  `json:"window_hours"`
}

func keyPlansList(a *App, c *Ctx) (any, error) {
	keyID, errKey := c.Require("key_id")
	if errKey != nil {
		return nil, errKey
	}
	key, errRead := keys.ByID(a.DB, keyID)
	if errRead != nil {
		return nil, errRead
	}
	view, errView := plans.BuildView(a.DB, plans.KeyFacts{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, store.Now())
	if errView != nil {
		return nil, errView
	}
	return view, nil
}

func keyPlansAttach(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID         string      `json:"key_id"`
		PackageID     string      `json:"package_id"`
		QuotaMode     string      `json:"quota_mode"`
		GroupPriority int         `json:"group_priority"`
		ValidUntil    int64       `json:"valid_until"`
		Lines         []lineInput `json:"lines"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" || len(in.Lines) == 0 {
		return nil, fmt.Errorf("%w: thiếu key_id hoặc dòng hạn mức", errBadRequest)
	}
	key, errKey := keys.ByID(a.DB, in.KeyID)
	if errKey != nil {
		return nil, errKey
	}
	lines := make([]plans.Line, 0, len(in.Lines))
	for _, l := range in.Lines {
		lines = append(lines, plans.Line{
			Dimension: l.Dimension, TotalAmount: l.TotalAmount, WindowHours: l.WindowHours,
		})
	}
	if in.QuotaMode == "" {
		in.QuotaMode = plans.ModeLifetime
	}
	if in.GroupPriority == 0 {
		in.GroupPriority = plans.DefaultPriority
	}
	// Chủ gói lấy từ CHÍNH key chứ không nhận từ thân yêu cầu: gắn hạn mức của
	// người này lên key của người kia là một lỗi không ai đọc ra được về sau.
	group, errAttach := plans.Attach(a.DB, plans.AttachInput{
		KeyID:         key.ID,
		UserID:        key.UserID,
		PackageID:     in.PackageID,
		QuotaMode:     in.QuotaMode,
		GroupPriority: in.GroupPriority,
		ValidUntil:    in.ValidUntil,
		Lines:         lines,
		CreatedBy:     "management",
	})
	if errAttach != nil {
		return nil, errAttach
	}
	return map[string]any{"group": group}, nil
}

func keyPlansRemove(a *App, c *Ctx) (any, error) {
	keyID, errKey := c.Require("key_id")
	if errKey != nil {
		return nil, errKey
	}
	groupID, errGroup := c.Require("group_id")
	if errGroup != nil {
		return nil, errGroup
	}
	if errRemove := plans.Remove(a.DB, keyID, groupID); errRemove != nil {
		return nil, errRemove
	}
	return map[string]any{"key_id": keyID, "group_id": groupID, "removed": true}, nil
}

// keyPlansUpdate gom bốn việc admin làm với một dòng hạn mức. Chúng đi chung
// một tuyến vì chúng cùng sửa một dòng, và tách bốn tuyến sẽ là bốn chỗ phải
// giữ đồng bộ với nhau.
func keyPlansUpdate(a *App, c *Ctx) (any, error) {
	var in struct {
		ID         string `json:"id"`
		Action     string `json:"action"`
		Amount     int64  `json:"amount"`
		ValidUntil int64  `json:"valid_until"`
		Status     string `json:"status"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id dòng hạn mức", errBadRequest)
	}
	var errAction error
	switch in.Action {
	case "replenish":
		errAction = plans.Replenish(a.DB, in.ID, in.Amount, "management")
	case "reset":
		errAction = plans.Reset(a.DB, in.ID, "management")
	case "extend":
		errAction = plans.ExtendDeadline(a.DB, in.ID, in.ValidUntil, "management")
	case "status":
		errAction = plans.SetStatus(a.DB, in.ID, in.Status)
	default:
		return nil, fmt.Errorf("%w: action %q không có", errBadRequest, in.Action)
	}
	if errAction != nil {
		return nil, errAction
	}
	line, errRead := plans.ByID(a.DB, in.ID)
	if errRead != nil {
		return nil, errRead
	}
	return map[string]any{"line": line}, nil
}

func keyPlansPriority(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID    string `json:"key_id"`
		GroupID  string `json:"group_id"`
		Priority int    `json:"priority"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" || in.GroupID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id hoặc group_id", errBadRequest)
	}
	if errSet := plans.SetGroupPriority(a.DB, in.KeyID, in.GroupID, in.Priority); errSet != nil {
		return nil, errSet
	}
	return map[string]any{"key_id": in.KeyID, "group_id": in.GroupID, "priority": in.Priority}, nil
}

// ------------------------------------------------------------- danh mục gói

// packageRow là một gói rao bán kèm trọn các dòng hạn mức của nó. Hai thứ luôn
// hiện cùng nhau, và tách chúng thành hai lời gọi là mời chúng lệch nhau.
type packageRow struct {
	plans.Package
	Windows []plans.Window `json:"windows"`
}

func packagesList(a *App, c *Ctx) (any, error) {
	list, errList := plans.ListPackages(a.DB, c.Bool("visible_only"))
	if errList != nil {
		return nil, errList
	}
	rows := make([]packageRow, 0, len(list))
	for _, p := range list {
		windows, errWindows := plans.ListWindows(a.DB, p.ID)
		if errWindows != nil {
			return nil, errWindows
		}
		rows = append(rows, packageRow{Package: p, Windows: windows})
	}
	return map[string]any{"packages": rows}, nil
}

// packageInput là thân của tạo và sửa gói.
type packageInput struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	PriceCredit   int64       `json:"price_credit"`
	DurationDays  int64       `json:"duration_days"`
	AllowedModels []string    `json:"allowed_models"`
	RPM           int         `json:"rpm"`
	Visible       bool        `json:"visible"`
	Windows       []lineInput `json:"windows"`
}

func (in packageInput) toPackage() plans.Package {
	return plans.Package{
		ID: in.ID, Name: in.Name, Description: in.Description,
		PriceCredit: in.PriceCredit, DurationDays: in.DurationDays,
		AllowedModels: in.AllowedModels, RPM: in.RPM, Visible: in.Visible,
	}
}

func (in packageInput) toWindows(packageID string) []plans.Window {
	out := make([]plans.Window, 0, len(in.Windows))
	for _, w := range in.Windows {
		out = append(out, plans.Window{
			PackageID: packageID, WindowHours: w.WindowHours,
			Dimension: w.Dimension, TotalAmount: w.TotalAmount,
		})
	}
	return out
}

func packagesCreate(a *App, c *Ctx) (any, error) {
	var in packageInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	created, errCreate := plans.CreatePackage(a.DB, in.toPackage())
	if errCreate != nil {
		return nil, errCreate
	}
	if len(in.Windows) > 0 {
		if errWindows := plans.ReplaceWindows(a.DB, created.ID, in.toWindows(created.ID)); errWindows != nil {
			return nil, errWindows
		}
	}
	return readPackage(a, created.ID)
}

func packagesUpdate(a *App, c *Ctx) (any, error) {
	var in packageInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id", errBadRequest)
	}
	if errUpdate := plans.UpdatePackage(a.DB, in.toPackage()); errUpdate != nil {
		return nil, errUpdate
	}
	// Dòng hạn mức chỉ bị thay khi thân yêu cầu CÓ khai chúng: gói đang bán
	// không được mất hạn mức chỉ vì ai đó sửa mỗi cái tên.
	if in.Windows != nil {
		if errWindows := plans.ReplaceWindows(a.DB, in.ID, in.toWindows(in.ID)); errWindows != nil {
			return nil, errWindows
		}
	}
	return readPackage(a, in.ID)
}

func packagesDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if errDelete := plans.DeletePackage(a.DB, id); errDelete != nil {
		return nil, errDelete
	}
	return map[string]any{"deleted": id}, nil
}

func readPackage(a *App, id string) (any, error) {
	p, errGet := plans.GetPackage(a.DB, id)
	if errGet != nil {
		return nil, errGet
	}
	windows, errWindows := plans.ListWindows(a.DB, id)
	if errWindows != nil {
		return nil, errWindows
	}
	return map[string]any{"package": packageRow{Package: p, Windows: windows}}, nil
}
