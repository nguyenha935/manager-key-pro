package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// syncTimeout là hạn của một lần bấm nút đồng bộ. Ba danh mục công khai, mỗi
// cái vài chục megabyte, nên hạn phải rộng hơn một lời gọi quản trị thường.
const syncTimeout = 5 * time.Minute

// syncPricing là chỗ nối tới phép đồng bộ giá.
//
// Là BIẾN chứ không phải lời gọi thẳng vì phép kiểm bảng tuyến gọi thật mọi
// tuyến đã khai. Không có chỗ nối này thì mỗi lần chạy phép kiểm là một lần
// tải ba danh mục công khai về thật, tức phép kiểm phụ thuộc vào mạng và vào
// việc ba máy chủ ngoài kia có sống hay không.
var syncPricing = pricing.SyncAll

// effectivePriceRow là MỘT model trên bảng giá hiệu lực: giá thật đang dùng, và
// giá đó đến từ đâu.
//
// Trang giá từng bày ba bảng rời — nguồn đã đồng bộ, danh mục nguồn ngoài, và
// giá admin đặt đè — mà không bảng nào trả lời câu hỏi duy nhất người vận hành
// cần: "model này đang tính bao nhiêu". Bảng này gọi chính pricing.Resolve, tức
// đúng hàm mà đường tính tiền dùng, nên con số trên màn hình là con số sẽ thu.
type effectivePriceRow struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	OwnedBy  string `json:"owned_by"`
	// Đơn giá tính bằng micro-credit cho một triệu token.
	InputPerMtok  float64 `json:"input_per_mtok"`
	OutputPerMtok float64 `json:"output_per_mtok"`
	CacheRead     float64 `json:"cache_read_per_mtok"`
	// CacheWrite từng KHÔNG BAO GIỜ được gán, nên màn hình không có cách nào
	// thấy giá ghi cache. Ba lỗi của bản trước sống lặng lẽ đúng vì vậy.
	CacheWrite float64 `json:"cache_write_per_mtok"`
	// Xuất xứ của từng ô cache khi nó không đến từ nguồn thắng.
	CacheReadFrom  string  `json:"cache_read_from,omitempty"`
	CacheWriteFrom string  `json:"cache_write_from,omitempty"`
	PerCallCredit  float64 `json:"per_call_credit,omitempty"`
	// Tiers là giá của request dài, xem pricing.PriceTier.
	Tiers []pricing.PriceTier `json:"tiers,omitempty"`
	// HoldMult là hệ số hold HIỆU LỰC, tức con số thật sự nhân vào phần thu
	// trước. HoldOwn khác nil khi model đặt riêng, HoldFrom là model khác đã cho
	// con số ấy (tên đã cắt hậu tố, đích của tên gọi khác); cả hai rỗng là đi theo
	// mặc định của cả hệ. Thiếu hai vế sau thì màn hình không nói được con số ấy
	// từ đâu ra, và đó chính là chỗ bản trước phải đẻ thêm một hệ số ở trang khác.
	HoldMult        float64  `json:"hold_multiplier"`
	HoldOwn         *float64 `json:"hold_own,omitempty"`
	HoldFrom        string   `json:"hold_from,omitempty"`
	PricingRevision string   `json:"pricing_revision,omitempty"`
	// Origin: như pricing.Resolved, cộng "unpriced" khi chưa nơi nào có giá.
	Origin string `json:"origin"`
	// AdminSet đúng khi model có hàng trong bảng giá của admin.
	//
	// Bảng này KHÔNG nhân hệ số nhà cung cấp hay credential nào: một model đi
	// qua nhiều credential, và hệ số chỉ nhân vào lượt đi qua đúng credential
	// mang nó. Bản trước nhân giá model với hệ số của nhà cung cấp ở cột Provider,
	// nên deepseek-v4.1-flash hiện ×14 dù có lượt đi qua relay box không đặt hệ số.
	AdminSet bool `json:"admin_set"`
	// Served đúng khi máy chủ đang thật sự phục vụ model này.
	Served bool `json:"served"`
}

// pricingEffective trả giá HIỆU LỰC.
//
// Không tham số: cả bảng — mọi model máy chủ đang phục vụ, cộng mọi model admin
// đã đặt giá kể cả khi máy chủ chưa phục vụ (giá vẫn có hiệu lực nếu sau này
// thêm). Tham số q lọc theo tên.
//
// Có tham số model: đúng một model, kèm tên đã thật sự khớp và cả danh sách tên
// đã tra. Danh sách tên đi kèm vì câu hỏi tiếp theo của người vận hành luôn là
// "nó đã tìm dưới những tên nào". Model chưa có giá trả resolved null chứ không
// trả lỗi: hộp sửa giá phải phân biệt được "chưa có giá" với "không đọc được".
func pricingEffective(a *App, c *Ctx) (any, error) {
	if model := c.Str("model"); model != "" {
		var resolved *pricing.Resolved
		switch got, errResolve := pricing.Resolve(a.DB, model); {
		case errResolve == nil:
			resolved = &got
		case !errors.Is(errResolve, pricing.ErrUnpriced):
			return nil, errResolve
		}
		// Giá admin ĐÃ LƯU đi kèm, tra bằng tên đã chuẩn hoá như lúc lưu. Hộp
		// sửa giá đổ đúng hàng này vào ô nhập; bản trước tự tìm trong danh sách
		// bằng tên thô, nên model viết hoa khác đi mở ra hộp trống dù giá vẫn
		// đang áp.
		own, errOwn := adminPrice(a.DB.SQL(), model)
		if errOwn != nil {
			return nil, errOwn
		}
		return map[string]any{
			"model":        model,
			"resolved":     resolved,
			"lookup_names": pricing.Candidates(model),
			"admin":        own,
		}, nil
	}

	needle := strings.ToLower(strings.TrimSpace(c.Str("q")))

	// Model admin đã đặt giá. Tra bằng tên đã chuẩn hoá, cùng phép chuẩn hoá mà
	// đường tính tiền dùng, nếu không thì một model viết hoa khác đi sẽ hiện là
	// "chưa ai đặt giá" trong khi giá vẫn đang áp.
	adminModels := map[string]bool{}
	adminRows, errAdmin := a.DB.SQL().Query(
		`SELECT model FROM pricing WHERE origin = 'admin'`)
	if errAdmin != nil {
		return nil, fmt.Errorf("đọc giá admin: %w", errAdmin)
	}
	for adminRows.Next() {
		var m string
		if errScan := adminRows.Scan(&m); errScan != nil {
			_ = adminRows.Close()
			return nil, fmt.Errorf("đọc hàng giá admin: %w", errScan)
		}
		adminModels[pricing.Canonical(m)] = true
	}
	if errRows := adminRows.Err(); errRows != nil {
		_ = adminRows.Close()
		return nil, fmt.Errorf("duyệt giá admin: %w", errRows)
	}
	_ = adminRows.Close()

	// Model máy chủ đang phục vụ, đọc từ danh mục đã quét. Đây là tuyến CHỈ ĐỌC:
	// nó không gọi máy chủ và không sửa danh mục, vì một trang bảng giá mở ra là
	// một lần quét lại thì mỗi lần mở trang là một lần chờ.
	servedRows, errServed := a.DB.SQL().Query(
		`SELECT model, COALESCE(owned_by, ''), COALESCE(provider_hint, '') FROM host_models`)
	if errServed != nil {
		return nil, fmt.Errorf("đọc model máy chủ phục vụ: %w", errServed)
	}
	type hostModel struct{ model, ownedBy, provider string }
	served := make([]hostModel, 0, 64)
	for servedRows.Next() {
		var h hostModel
		if errScan := servedRows.Scan(&h.model, &h.ownedBy, &h.provider); errScan != nil {
			_ = servedRows.Close()
			return nil, fmt.Errorf("đọc hàng model máy chủ: %w", errScan)
		}
		served = append(served, h)
	}
	if errRows := servedRows.Err(); errRows != nil {
		_ = servedRows.Close()
		return nil, fmt.Errorf("duyệt model máy chủ: %w", errRows)
	}
	_ = servedRows.Close()
	// Tên nhà cung cấp theo đúng hệ tên của hệ số và dòng chốt, tính lúc đọc.
	tenNhaCC, errMap := catalog.ProviderMapper(a.DB)
	if errMap != nil {
		return nil, errMap
	}
	for i := range served {
		served[i].provider = tenNhaCC(served[i].ownedBy, served[i].provider)
	}
	// Gộp model nguồn riêng đang bật (mkp-embed, mkp-systemone...) để hiện trên
	// Bảng giá hiệu lực và được đếm vào unpriced_count trước khi khách gọi.
	if own, errOwn := store.OwnServedModels(a.DB); errOwn == nil {
		for _, om := range own {
			served = append(served, hostModel{model: om.Model, ownedBy: om.Provider, provider: om.Provider})
		}
	}

	seen := map[string]bool{}
	out := make([]effectivePriceRow, 0, len(served)+len(adminModels))
	add := func(model, ownedBy, provider string, isServed bool) {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			return
		}
		if needle != "" && !strings.Contains(strings.ToLower(model), needle) {
			return
		}
		seen[model] = true
		row := effectivePriceRow{
			Model: model, OwnedBy: ownedBy, Provider: provider,
			AdminSet: adminModels[pricing.Canonical(model)], Served: isServed,
			Origin: "unpriced",
		}
		if resolved, errResolve := pricing.Resolve(a.DB, model); errResolve == nil {
			row.Origin = resolved.Origin
			row.InputPerMtok = resolved.InputPerMtok
			row.OutputPerMtok = resolved.OutputPerMtok
			row.CacheRead = resolved.CacheReadPerMtok
			row.CacheWrite = resolved.CacheWritePerMtok
			row.CacheReadFrom = resolved.CacheReadFrom
			row.CacheWriteFrom = resolved.CacheWriteFrom
			row.PerCallCredit = resolved.PerCallCredit
			row.Tiers = resolved.Tiers
			row.HoldMult = resolved.HoldMultiplier
			if resolved.HoldFrom == pricing.Canonical(model) {
				row.HoldOwn = &row.HoldMult
			} else {
				row.HoldFrom = resolved.HoldFrom
			}
			row.PricingRevision = resolved.Revision
		}
		out = append(out, row)
	}
	for _, h := range served {
		add(h.model, h.ownedBy, h.provider, true)
	}
	for model := range adminModels {
		add(model, "", "", false)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Model < out[j].Model
	})

	// Đếm để dòng tóm tắt nói thật: bao nhiêu model chưa có giá nào.
	unpriced := 0
	for _, r := range out {
		if r.Origin == "unpriced" {
			unpriced++
		}
	}

	settings, errSettings := readSettings(a)
	if errSettings != nil {
		return nil, errSettings
	}
	return map[string]any{
		"rows":           out,
		"served_count":   len(served),
		"unpriced_count": unpriced,
		"host_reachable": len(served) > 0,
		"host_state":     hostState(len(served)),
		// Báo cáo lần đồng bộ gần nhất đi kèm ở đây thay vì ở một tuyến riêng:
		// câu hỏi "vì sao model này chưa có giá" và câu trả lời "nguồn giá hỏng
		// từ hôm kia" luôn đi cùng nhau.
		// Hệ số hold MẶC ĐỊNH đi kèm bảng giá vì nó được đặt ngay tại đó: đây
		// là con số áp cho mọi model không đặt riêng, chứ không phải một hệ số
		// thứ hai nhân chồng lên như bản trước.
		"hold_default": pricing.HoldDefault(a.DB),
		"sync_state":   settings[pricing.SettingSyncState],
	}, nil
}

// hostState nói bằng một chữ vì sao bảng có thể trống, để màn hình khỏi phải
// đoán: không model nào không có nghĩa là không có giá nào.
func hostState(servedCount int) string {
	if servedCount == 0 {
		return "host_empty"
	}
	return "served"
}

// baseRow là một hàng giá đã đồng bộ.
//
// Bốn đơn giá là con trỏ vì cột trong bảng cho phép rỗng, và rỗng nghĩa là
// nguồn KHÔNG NÊU. Đổ về 0 ở đây sẽ vẽ ra màn hình một giá đệm miễn phí mà
// không nguồn nào từng nói.
type baseRow struct {
	Source               string   `json:"source"`
	Model                string   `json:"model"`
	InputPerMtok         *float64 `json:"input_per_mtok"`
	OutputPerMtok        *float64 `json:"output_per_mtok"`
	CachedPerMtok        *float64 `json:"cached_per_mtok"`
	CacheCreationPerMtok *float64 `json:"cache_creation_per_mtok"`
	PerCallCredit        *float64 `json:"per_call_credit,omitempty"`
	IsPublisher          bool     `json:"is_publisher"`
	SyncedAt             int64    `json:"synced_at"`
}

func pricingBase(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(200, 5000)
	where := ""
	args := make([]any, 0, 4)
	if model := pricing.Canonical(c.Str("model")); model != "" {
		where += " AND model = ?"
		args = append(args, model)
	}
	if source := c.Str("source"); source != "" {
		where += " AND source = ?"
		args = append(args, source)
	}
	args = append(args, limit, offset)

	rows, errQuery := a.DB.SQL().Query(`
		SELECT source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, per_call_credit, is_publisher, synced_at
		  FROM pricing_base
		 WHERE 1 = 1`+where+`
		 ORDER BY model, source
		 LIMIT ? OFFSET ?`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc giá đã đồng bộ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]baseRow, 0, 64)
	for rows.Next() {
		var (
			r                                baseRow
			in, output, cRead, cNew, perCall sql.NullFloat64
			isPublisher                      int
		)
		if errScan := rows.Scan(&r.Source, &r.Model, &in, &output, &cRead, &cNew,
			&perCall, &isPublisher, &r.SyncedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng giá đã đồng bộ: %w", errScan)
		}
		r.InputPerMtok = floatOrNil(in)
		r.OutputPerMtok = floatOrNil(output)
		r.CachedPerMtok = floatOrNil(cRead)
		r.CacheCreationPerMtok = floatOrNil(cNew)
		r.PerCallCredit = floatOrNil(perCall)
		r.IsPublisher = isPublisher != 0
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt giá đã đồng bộ: %w", errRows)
	}
	return map[string]any{"base": out, "limit": limit, "offset": offset}, nil
}

func floatOrNil(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	value := v.Float64
	return &value
}

// pricingSync chạy cả ba nguồn và trả báo cáo.
//
// Lỗi của từng nguồn nằm TRONG báo cáo chứ không làm hỏng lời gọi: hai nguồn
// sống vẫn là một lần đồng bộ có ích, và người vận hành phải thấy nguồn thứ ba
// hỏng vì sao.
func pricingSync(a *App, c *Ctx) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	report, errSync := syncPricing(ctx, a.DB)
	if errSync != nil {
		return nil, errSync
	}
	return map[string]any{"report": report}, nil
}

func multiplierDelete(a *App, c *Ctx) (any, error) {
	scope, errScope := c.Require("scope")
	if errScope != nil {
		return nil, errScope
	}
	scopeID, errScopeID := c.Require("scope_id")
	if errScopeID != nil {
		return nil, errScopeID
	}
	cũ, _, errOld := đọcHệSố(a, scope, scopeID)
	if errOld != nil {
		return nil, errOld
	}
	result, errExec := a.DB.SQL().Exec(
		`DELETE FROM price_multipliers WHERE scope = ? AND scope_id = ?`, scope, scopeID)
	if errExec != nil {
		return nil, fmt.Errorf("xoá hệ số %s/%s: %w", scope, scopeID, errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return nil, fmt.Errorf("đếm hàng đã xoá: %w", errRows)
	}
	if affected == 0 {
		return nil, store.ErrNotFound
	}
	var đổi sổĐổi
	đổi.ô("hệ số", cũ, "")
	sổHệSố(c, scope, scopeID, đổi)
	return map[string]any{"scope": scope, "scope_id": scopeID}, nil
}

// fxGet đọc tỷ giá. rate = 0 nghĩa là CHƯA ĐẶT, và màn hình phải nói đúng như
// vậy thay vì quy đổi theo một con số bịa.
func fxGet(a *App, c *Ctx) (any, error) {
	state := pricing.LoadFXState(a.DB)
	return map[string]any{
		"rate": pricing.FXRate(a.DB),
		"mode": pricing.FXMode(a.DB),
		// Mốc của chính dữ liệu, nguồn, và lỗi lần cuối. Không có ba thứ này
		// thì không cách nào biết tỷ giá đang hiện già bao nhiêu.
		"source":     state.Source,
		"as_of":      state.AsOf,
		"fetched_at": state.FetchedAt,
		"next_at":    state.NextAt,
		"last_error": state.Error,
	}, nil
}

// fxSet đặt chế độ và, ở chế độ thủ công, đặt luôn con số.
//
// Chế độ auto KHÔNG đòi một con số: người vận hành chọn tự động là giao việc
// cho lượt đồng bộ, và bắt họ gõ một tỷ giá rồi ghi đè ngay sau đó là vô nghĩa.
func fxSet(a *App, c *Ctx) (any, error) {
	var in struct {
		Rate float64 `json:"rate"`
		Mode string  `json:"mode"`
		// SyncNow bấm lấy ngay, không chờ lần khởi động sau.
		SyncNow bool `json:"sync_now"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}

	modeCũ, tỷGiáCũ := pricing.FXMode(a.DB), pricing.FXRate(a.DB)
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != "manual" && mode != "auto" && mode != "" {
		return nil, fmt.Errorf("%w: chế độ tỷ giá phải là manual hoặc auto", errBadRequest)
	}
	if mode != "" {
		if _, errExec := a.DB.SQL().Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			pricing.SettingFXMode, mode); errExec != nil {
			return nil, fmt.Errorf("ghi chế độ tỷ giá: %w", errExec)
		}
	}

	if mode != "auto" && in.Rate != 0 {
		if errSet := pricing.SetFXRate(a.DB, in.Rate); errSet != nil {
			return nil, fmt.Errorf("%w: %v", errBadRequest, errSet)
		}
	}

	state := pricing.LoadFXState(a.DB)
	if in.SyncNow || mode == "auto" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		state = pricing.SyncFX(ctx, a.DB)
	}
	modeMới, tỷGiáMới := pricing.FXMode(a.DB), pricing.FXRate(a.DB)
	đồng := func(v float64) string {
		if v == 0 {
			return ""
		}
		return sốSổ(v) + " đ"
	}
	var đổi sổĐổi
	đổi.ô("chế độ tỷ giá", chữSổ(modeCũ), chữSổ(modeMới))
	đổi.ô("tỷ giá", đồng(tỷGiáCũ), đồng(tỷGiáMới))
	c.auditDetail = đổi.String()
	return map[string]any{
		"rate": tỷGiáMới, "mode": modeMới,
		"source": state.Source, "as_of": state.AsOf,
		"fetched_at": state.FetchedAt, "last_error": state.Error,
	}, nil
}
