package api

import (
	"context"
	"database/sql"
	"fmt"
	"time"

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

// pricingEffective trả giá HIỆU LỰC của một model: đúng con số đường tính tiền
// sẽ dùng, kèm tên đã thật sự khớp và cả danh sách tên đã tra.
//
// Danh sách tên đi kèm vì câu hỏi tiếp theo của người vận hành luôn là "nó đã
// tìm dưới những tên nào", và không có nó thì một model bị từ chối chỉ còn là
// một lời từ chối không giải thích được.
func pricingEffective(a *App, c *Ctx) (any, error) {
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	resolved, errResolve := pricing.Resolve(a.DB, model)
	if errResolve != nil {
		return nil, errResolve
	}
	return map[string]any{
		"model":        model,
		"resolved":     resolved,
		"lookup_names": pricing.Candidates(model),
	}, nil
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
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at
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
			r                       baseRow
			in, output, cRead, cNew sql.NullFloat64
			isPublisher             int
		)
		if errScan := rows.Scan(&r.Source, &r.Model, &in, &output, &cRead, &cNew,
			&isPublisher, &r.SyncedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng giá đã đồng bộ: %w", errScan)
		}
		r.InputPerMtok = floatOrNil(in)
		r.OutputPerMtok = floatOrNil(output)
		r.CachedPerMtok = floatOrNil(cRead)
		r.CacheCreationPerMtok = floatOrNil(cNew)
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
	return map[string]any{"scope": scope, "scope_id": scopeID}, nil
}

// fxGet đọc tỷ giá. rate = 0 nghĩa là CHƯA ĐẶT, và màn hình phải nói đúng như
// vậy thay vì quy đổi theo một con số bịa.
func fxGet(a *App, c *Ctx) (any, error) {
	return map[string]any{"rate": pricing.FXRate(a.DB)}, nil
}

func fxSet(a *App, c *Ctx) (any, error) {
	var in struct {
		Rate float64 `json:"rate"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if errSet := pricing.SetFXRate(a.DB, in.Rate); errSet != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errSet)
	}
	return map[string]any{"rate": in.Rate}, nil
}
