package api

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// comboRoutes là các tuyến của trang Combo.
func comboRoutes(app *App) []Route {
	return []Route{
		{"GET", "/combos", bind(app, combosList), ""},
		{"POST", "/combos", bind(app, combosSave), "combo.set"},
		{"POST", "/combos/enabled", bind(app, combosEnabled), "combo.enabled"},
		{"GET", "/combos/usage", bind(app, combosUsage), ""},
		{"POST", "/combos/delete", bind(app, combosDelete), "combo.delete"},
		{"GET", "/combos/import", bind(app, combosImportPreview), ""},
		{"POST", "/combos/import", bind(app, combosImport), "combo.import"},
	}
}

// comboDays là số ngày số lượt trên trang Combo cộng lại, kể cả hôm nay.
const comboDays = 7

// Hai chủ của tên combo trong danh sách model của CPA: MKP và plugin model-router.
const (
	ownerSelf   = "manager-key-pro"
	ownerRouter = "model-router"
)

type comboTargetView struct {
	combo.TargetView
	// Missing nói CPA không phục vụ model này nữa, nên nó luôn hỏng.
	Missing bool `json:"missing"`
}

type comboView struct {
	combo.View
	Targets []comboTargetView `json:"targets"`
	// Shadowed nói plugin model-router đang khai cùng tên.
	Shadowed bool `json:"shadowed"`
}

func (a *App) combos() (*combo.Store, error) {
	if a.Combo == nil {
		return nil, fmt.Errorf("%w: kho combo chưa mở", errUnavailable)
	}
	return a.Combo, nil
}

func combosList(a *App, _ *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	views, err := kho.Views(store.Now() - (comboDays-1)*24*time.Hour.Milliseconds())
	if err != nil {
		return nil, err
	}
	models, err := catalog.ServedModels(a.DB)
	if err != nil {
		return nil, err
	}
	served := map[string]bool{}
	for _, m := range models {
		served[strings.ToLower(strings.TrimSpace(m.Model))] = true
	}
	out := make([]comboView, 0, len(views))
	for _, v := range views {
		row := comboView{View: v, Shadowed: len(a.Router.Targets(v.Alias)) > 0, Targets: []comboTargetView{}}
		for _, t := range v.Targets {
			missing := t.Kind == combo.KindModel && len(served) > 0 && !served[strings.ToLower(combo.BaseName(t.Model))]
			row.Targets = append(row.Targets, comboTargetView{TargetView: t, Missing: missing})
		}
		out = append(out, row)
	}
	return map[string]any{"combos": out, "days": comboDays}, nil
}

func combosSave(a *App, c *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	var in combo.Combo
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := a.canhTênCombo(in); err != nil {
		return nil, err
	}
	old := comboCũ(kho, in.ID)
	saved, err := kho.Save(in)
	if err != nil {
		return nil, lỗiLưuCombo(err)
	}
	c.auditDetail = saved.Alias + ": " + đổiCombo(old, *saved)
	return combosList(a, c)
}

// canhTênCombo chặn hai cách làm một tên trỏ sang chỗ khác mà không ai thấy: combo mới trùng tên
// một model thật, và một dòng model là tên combo của model-router.
func (a *App) canhTênCombo(in combo.Combo) error {
	if in.ID == "" {
		if err := a.canhTênModelThật(in.Alias); err != nil {
			return err
		}
	}
	for _, t := range in.Targets {
		if _, ok := a.Combo.Book().Find(t.Model); !ok && len(a.Router.Targets(t.Model)) > 0 {
			return fmt.Errorf("%w: %s là combo của model-router; nhập nó vào MKP trước rồi hãy lồng",
				errBadRequest, t.Model)
		}
	}
	return nil
}

// canhTênModelThật chặn combo chiếm tên một model thật, lúc tạo và lúc bật.
func (a *App) canhTênModelThật(alias string) error {
	switch owner := catalog.OwnerOf(a.DB, alias); owner {
	case "", ownerSelf, ownerRouter:
	default:
		return fmt.Errorf("%w: CPA đang phục vụ một model tên %s; combo cùng tên sẽ chiếm mất model ấy",
			errBadRequest, alias)
	}
	own, err := store.OwnServedModels(a.DB)
	if err != nil {
		return err
	}
	for _, m := range own {
		if strings.EqualFold(m.Model, strings.TrimSpace(alias)) {
			return fmt.Errorf("%w: %s là tên một model ở trang API bổ sung", errBadRequest, m.Model)
		}
	}
	return nil
}

func bậtTắt(on bool) string {
	if on {
		return "đang bật"
	}
	return "đang tắt"
}

func lỗiLưuCombo(err error) error {
	if errors.Is(err, combo.ErrInvalid) || errors.Is(err, combo.ErrNoRouter) {
		return fmt.Errorf("%w: %w", errBadRequest, err)
	}
	return err
}

func comboCũ(kho *combo.Store, id string) combo.Combo {
	for _, c := range kho.Book().All() {
		if c.ID == id && id != "" {
			return *c
		}
	}
	return combo.Combo{}
}

// đíchSổ viết các đích theo ĐÚNG thứ tự: với combo, đổi thứ tự là đổi nghĩa.
func đíchSổ(c combo.Combo) string {
	tên := make([]string, 0, len(c.Targets))
	for _, t := range c.Targets {
		m := t.Model
		if c.Strategy == combo.RoundRobin {
			m += " ×" + strconv.FormatInt(t.Weight, 10)
		}
		tên = append(tên, m)
	}
	return strings.Join(tên, ", ")
}

func đổiCombo(cũ, mới combo.Combo) string {
	giây := func(c combo.Combo) string {
		if c.CooldownSeconds == 0 {
			return ""
		}
		return sốSổ(float64(c.CooldownSeconds)) + " giây"
	}
	var đổi sổĐổi
	// Không cắt như các ô khác: model bị giấu có thể chính là model vừa đổi chỗ.
	if a, b := đíchSổ(cũ), đíchSổ(mới); a != b {
		đổi = append(đổi, "model đích "+cmp.Or(a, auditText(""))+" → "+b)
	}
	đổi.ô("cách chọn", chữSổ(cũ.Strategy), chữSổ(mới.Strategy))
	đổi.ô("cooldown", giây(cũ), giây(mới))
	if cũ.ID != "" {
		đổi.ô("trạng thái", bậtTắt(cũ.Enabled), bậtTắt(mới.Enabled))
	}
	đổi.ô("ghi chú", cũ.Description, mới.Description)
	return đổi.String()
}

func combosEnabled(a *App, c *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	var in struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.ID == "" || in.Enabled == nil {
		return nil, fmt.Errorf("%w: thiếu id hoặc enabled", errBadRequest)
	}
	old := comboCũ(kho, in.ID)
	if *in.Enabled && old.Alias != "" {
		if err := a.canhTênModelThật(old.Alias); err != nil {
			return nil, err
		}
	}
	saved, err := kho.SetEnabled(in.ID, *in.Enabled)
	if err != nil {
		return nil, err
	}
	var đổi sổĐổi
	đổi.ô("trạng thái", bậtTắt(old.Enabled), bậtTắt(saved.Enabled))
	c.auditDetail = saved.Alias + ": " + đổi.String()
	return combosList(a, c)
}

// combosUsage đếm những nơi nhắc tên combo, để người xoá biết ai sẽ mất nó.
func combosUsage(a *App, c *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	id, err := c.Require("id")
	if err != nil {
		return nil, err
	}
	old := comboCũ(kho, id)
	if old.ID == "" {
		return nil, store.ErrNotFound
	}
	nêuTên := strconv.Quote(strings.ToLower(old.Alias))
	out := map[string]any{"alias": old.Alias, "parents": kho.Book().Parents(id)}
	for tên, truyVấn := range map[string]string{
		"keys": `SELECT COUNT(*) FROM keys WHERE instr(lower(allowed_models), ?1) > 0`,
		"packages": `SELECT COUNT(DISTINCT p.id) FROM packages p LEFT JOIN package_windows w ON w.package_id = p.id
			WHERE instr(lower(p.allowed_models), ?1) > 0 OR instr(lower(w.scope_models), ?1) > 0`,
		"key_packages": `SELECT COUNT(DISTINCT group_id) FROM key_packages
			WHERE instr(lower(pkg_models), ?1) > 0 OR instr(lower(scope_models), ?1) > 0`,
	} {
		var n int
		if err := a.DB.SQL().QueryRow(truyVấn, nêuTên).Scan(&n); err != nil {
			return nil, fmt.Errorf("đếm nơi dùng combo: %w", err)
		}
		out[tên] = n
	}
	return out, nil
}

func combosDelete(a *App, c *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	id, err := c.Require("id")
	if err != nil {
		return nil, err
	}
	gone, err := kho.Delete(id)
	if err != nil {
		return nil, lỗiLưuCombo(err)
	}
	c.auditDetail = gone.Alias + ": " + đíchSổ(*gone)
	return combosList(a, c)
}

func combosImportPreview(a *App, _ *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	out, err := kho.Preview(hostpath.Path())
	return out, lỗiLưuCombo(err)
}

func combosImport(a *App, c *Ctx) (any, error) {
	kho, err := a.combos()
	if err != nil {
		return nil, err
	}
	var in struct {
		Aliases []string `json:"aliases"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if len(in.Aliases) == 0 {
		return nil, fmt.Errorf("%w: chưa chọn combo nào để nhập", errBadRequest)
	}
	made, err := kho.Import(hostpath.Path(), in.Aliases)
	if err != nil {
		return nil, lỗiLưuCombo(err)
	}
	tên := make([]string, 0, len(made))
	for _, m := range made {
		tên = append(tên, m.Alias)
	}
	c.auditDetail = strings.Join(tên, ", ")
	return combosList(a, c)
}
