package api

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// priceRow là một hàng bảng giá. PerCallCredit là con trỏ vì khác NULL nghĩa là
// tính theo lượt gọi thay vì theo token, và 0 không nói được điều đó.
type priceRow struct {
	Model string `json:"model"`
	// Ba ô giá cũng là con trỏ, cùng lý do như hai ô cache: để trống nghĩa là
	// "chưa đặt", và khi đó hàng này CHỈ mang hệ số, phần giá vẫn lấy từ bảng
	// giá nền. Trước đây để trống thành 0, nên muốn đổi riêng hệ số hold thì
	// buộc phải điền lại cả đơn giá, và quên điền là biến model thành miễn phí.
	InputPerMtok     *float64 `json:"input_per_mtok"`
	OutputPerMtok    *float64 `json:"output_per_mtok"`
	ReasoningPerMtok *float64 `json:"reasoning_per_mtok"`
	// Con trỏ để phân biệt "chưa đặt" (không gửi, hoặc null) với "cố ý miễn
	// phí" (gửi số 0). Hai nghĩa này quyết định hai hành vi khác hẳn nhau ở
	// đường tra giá, nên chúng không được gộp làm một.
	CacheReadPerMtok  *float64 `json:"cache_read_per_mtok"`
	CacheWritePerMtok *float64 `json:"cache_write_per_mtok"`
	PerCallCredit     *float64 `json:"per_call_credit"`
	// Con trỏ vì cùng lý do: nil là "theo hệ số hold mặc định của cả hệ", một
	// con số là "model này đặt riêng, thay hẳn mặc định".
	HoldMultiplier *float64 `json:"hold_multiplier"`
	Origin         string   `json:"origin"`
	UpdatedAt      int64    `json:"updated_at"`
}

func pricingList(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(500, 5000)
	rows, errQuery := a.DB.SQL().Query(`
		SELECT model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
			hold_multiplier, origin, updated_at
		  FROM pricing
		 ORDER BY model
		 LIMIT ? OFFSET ?`, limit, offset)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc bảng giá: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]priceRow, 0, 64)
	for rows.Next() {
		var (
			p                      priceRow
			perCall, cRead, cWrite sql.NullFloat64
			hold                   sql.NullFloat64
		)
		if errScan := rows.Scan(&p.Model, &p.InputPerMtok, &p.OutputPerMtok,
			&p.ReasoningPerMtok, &cRead, &cWrite,
			&perCall, &hold, &p.Origin, &p.UpdatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng giá: %w", errScan)
		}
		if hold.Valid {
			value := hold.Float64
			p.HoldMultiplier = &value
		}
		if perCall.Valid {
			value := perCall.Float64
			p.PerCallCredit = &value
		}
		if cRead.Valid {
			value := cRead.Float64
			p.CacheReadPerMtok = &value
		}
		if cWrite.Valid {
			value := cWrite.Float64
			p.CacheWritePerMtok = &value
		}
		out = append(out, p)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt bảng giá: %w", errRows)
	}
	return map[string]any{"pricing": out}, nil
}

func pricingSet(a *App, c *Ctx) (any, error) {
	var in priceRow
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	model := pricing.Canonical(in.Model)
	if model == "" {
		return nil, fmt.Errorf("%w: thiếu tên model", errBadRequest)
	}
	// Hệ số hold âm là vô nghĩa, coi như chưa đặt. Số 0 thì KHÔNG: nó nghĩa là
	// tắt hold cho riêng model này, một quyết định hợp lệ.
	if in.HoldMultiplier != nil && *in.HoldMultiplier < 0 {
		in.HoldMultiplier = nil
	}
	// Hàng chỉ mang hệ số: không có giá vào lẫn giá ra. Nó hợp lệ, và phép canh
	// đơn giá bên dưới không áp cho nó vì không có đơn giá nào để canh.
	chiHeSo := in.InputPerMtok == nil && in.OutputPerMtok == nil
	// Phép canh phải nhìn hệ số SẼ THẬT SỰ ÁP, nên ô trống lấp bằng mặc định
	// của cả hệ. Con số lưu xuống vẫn là NULL.
	rate := pricing.Rate{HoldMultiplier: pricing.HoldDefault(a.DB)}
	if in.HoldMultiplier != nil {
		rate.HoldMultiplier = *in.HoldMultiplier
	}
	if in.InputPerMtok != nil {
		rate.InputPerMtok = *in.InputPerMtok
	}
	if in.OutputPerMtok != nil {
		rate.OutputPerMtok = *in.OutputPerMtok
	}
	if in.ReasoningPerMtok != nil {
		rate.ReasoningPerMtok = *in.ReasoningPerMtok
	} else if in.OutputPerMtok != nil {
		rate.ReasoningPerMtok = *in.OutputPerMtok
	}
	if in.PerCallCredit != nil {
		rate.PerCallCredit = *in.PerCallCredit
	}
	// Ô cache bỏ trống được lấp bằng giá sẽ THẬT SỰ áp, chỉ để phép canh dưới
	// nhìn đúng thứ nó phải canh. Con số lưu xuống vẫn là NULL.
	if in.CacheReadPerMtok != nil {
		rate.CacheReadPerMtok = *in.CacheReadPerMtok
	} else {
		rate.CacheReadPerMtok = rate.InputPerMtok
	}
	if in.CacheWritePerMtok != nil {
		rate.CacheWritePerMtok = *in.CacheWritePerMtok
	} else {
		rate.CacheWritePerMtok = rate.InputPerMtok
	}
	// Giá không dùng được thì chặn ngay ở cửa: một hàng giá âm hay toàn số 0 sẽ
	// đi thẳng vào đường tính tiền và không ai thấy nó cho tới lúc đối soát.
	if !chiHeSo && !pricing.Valid(rate) {
		return nil, fmt.Errorf("%w: đơn giá không dùng được", errBadRequest)
	}
	if chiHeSo {
		// Hàng chỉ mang hệ số phải có chỗ để sửa: không có giá nền thì nó không
		// thành giá, và model sẽ rơi xuống chưa có giá mà người vận hành không
		// hiểu vì sao.
		if _, errBase := pricing.Resolve(a.DB, model); errBase != nil {
			return nil, fmt.Errorf(
				"%w: model này chưa có giá nền nào, phải đặt cả đơn giá", errBadRequest)
		}
	}
	var perCall, cacheRead, cacheWrite, inVal, outVal, reasonVal any
	if in.PerCallCredit != nil {
		perCall = *in.PerCallCredit
	}
	if in.CacheReadPerMtok != nil {
		cacheRead = *in.CacheReadPerMtok
	}
	if in.CacheWritePerMtok != nil {
		cacheWrite = *in.CacheWritePerMtok
	}
	if in.InputPerMtok != nil {
		inVal = *in.InputPerMtok
	}
	if in.OutputPerMtok != nil {
		outVal = *in.OutputPerMtok
		reasonVal = *in.OutputPerMtok
	}
	if in.ReasoningPerMtok != nil {
		reasonVal = *in.ReasoningPerMtok
	}
	// Hệ số hold: ô trống ghi NULL, tức "theo mặc định". Ghi một con số vào đó
	// là ghim model lại, và ghim bằng giá trị form mang theo chính là lỗi bản
	// trước: model nào lưu giá một lần là không đi theo mặc định nữa.
	var hold any
	if in.HoldMultiplier != nil {
		hold = *in.HoldMultiplier
	}
	// origin = 'admin' vì đây là giá người vận hành đặt; giá mồi mang 'seed' và
	// không bao giờ được đè lên quyết định của người vận hành.
	if _, errExec := a.DB.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier,
			origin, updated_at)
		VALUES (?,?,?,?,?,?,?,?,'admin',?)
		ON CONFLICT(model) DO UPDATE SET
			input_per_mtok = excluded.input_per_mtok,
			output_per_mtok = excluded.output_per_mtok,
			reasoning_per_mtok = excluded.reasoning_per_mtok,
			cache_read_per_mtok = excluded.cache_read_per_mtok,
			cache_write_per_mtok = excluded.cache_write_per_mtok,
			per_call_credit = excluded.per_call_credit,
			hold_multiplier = excluded.hold_multiplier,
			origin = 'admin',
			updated_at = excluded.updated_at`,
		model, inVal, outVal, reasonVal,
		cacheRead, cacheWrite, perCall, hold,
		store.Now()); errExec != nil {
		return nil, fmt.Errorf("ghi giá %s: %w", model, errExec)
	}
	// ĐẶT GIÁ CHO MỘT MODEL THÌ DỌN TÊN GỌI KHÁC CỦA CHÍNH NÓ.
	//
	// Bảng tên gọi khác được hỏi TRƯỚC bảng giá admin, nên một hàng alias còn
	// sót lại sẽ che đúng cái giá vừa lưu: phép tra đi tiếp sang model đích và
	// trả giá của model kia. Một model hai loại giá, và cái thắng là cái admin
	// không chọn.
	//
	// Lượt quét đã có bước dọn cho chuyện này, nhưng nó chỉ chạy lúc đồng bộ
	// giá, tức mỗi 6 giờ. Giữa hai lượt, giá vừa đặt không có hiệu lực mà màn
	// hình vẫn báo đã lưu.
	//
	// Xoá thẳng chứ không để bia mộ: bia mộ để chặn lượt quét dựng lại hàng vừa
	// bỏ, mà model đã có giá riêng thì nó không còn nằm trong danh sách model
	// cần map nữa. Để bia mộ sẽ chặn luôn phép tự map về sau nếu admin bỏ giá.
	var boAlias string
	if err := a.DB.SQL().QueryRow(
		`SELECT target FROM pricing_alias WHERE alias = ?`, model).Scan(&boAlias); err == nil {
		if _, errDel := a.DB.SQL().Exec(
			`DELETE FROM pricing_alias WHERE alias = ?`, model); errDel != nil {
			return nil, fmt.Errorf("bỏ tên gọi khác của %s: %w", model, errDel)
		}
	}
	resolved, errResolve := pricing.Resolve(a.DB, model)
	if errResolve != nil {
		return nil, errResolve
	}
	// Báo ra chứ không dọn lặng lẽ: người vận hành phải thấy hệ vừa bỏ một
	// phép map thay mình.
	out := map[string]any{"pricing": resolved}
	if boAlias != "" {
		out["alias_removed"] = boAlias
	}
	return out, nil
}

func pricingDelete(a *App, c *Ctx) (any, error) {
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	canonical := pricing.Canonical(model)
	result, errExec := a.DB.SQL().Exec(`DELETE FROM pricing WHERE model = ?`, canonical)
	if errExec != nil {
		return nil, fmt.Errorf("xoá giá %s: %w", canonical, errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return nil, fmt.Errorf("đếm hàng đã xoá: %w", errRows)
	}
	if affected == 0 {
		return nil, store.ErrNotFound
	}
	return map[string]any{"deleted": canonical}, nil
}

func pricingUnpriced(a *App, c *Ctx) (any, error) {
	rows, errUnpriced := pricing.Unpriced(a.DB)
	if errUnpriced != nil {
		return nil, errUnpriced
	}
	return map[string]any{"unpriced": rows}, nil
}

// aliasRow là một tên gọi khác trỏ về model đã có giá.
type aliasRow struct {
	Alias  string `json:"alias"`
	Target string `json:"target"`
	Note   string `json:"note"`
	// Origin: admin | auto | blocked. Màn hình cần phân biệt một phép map hệ tự
	// đoán với một quyết định của người vận hành, vì hai thứ đó đáng tin khác
	// nhau và sửa được theo hai cách khác nhau.
	Origin string `json:"origin"`
	// AutoReason là lý do của một hàng tự map, dạng JSON.
	AutoReason string `json:"auto_reason,omitempty"`
	UpdatedAt  int64  `json:"updated_at"`
}

func aliasList(a *App, c *Ctx) (any, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT alias, target, note, origin, auto_reason, updated_at
		   FROM pricing_alias ORDER BY alias`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc tên gọi khác: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]aliasRow, 0, 32)
	for rows.Next() {
		var r aliasRow
		if errScan := rows.Scan(&r.Alias, &r.Target, &r.Note, &r.Origin,
			&r.AutoReason, &r.UpdatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng tên gọi khác: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt tên gọi khác: %w", errRows)
	}
	return map[string]any{"alias": out}, nil
}

func aliasSet(a *App, c *Ctx) (any, error) {
	var in aliasRow
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if errSet := pricing.SetAlias(a.DB, in.Alias, in.Target, in.Note); errSet != nil {
		return nil, errSet
	}
	return map[string]any{"alias": pricing.Canonical(in.Alias), "target": pricing.Canonical(in.Target)}, nil
}

func aliasDelete(a *App, c *Ctx) (any, error) {
	alias, errAlias := c.Require("alias")
	if errAlias != nil {
		return nil, errAlias
	}
	canonical := pricing.Canonical(alias)
	// Hàng tự map để lại bia mộ chứ không biến mất, nếu không thì lượt quét sau
	// tính ra đúng phép map vừa bị bỏ và dựng lại nó.
	removed, errBlock := pricing.BlockAlias(a.DB, canonical)
	if errBlock != nil {
		return nil, errBlock
	}
	if !removed {
		return nil, store.ErrNotFound
	}
	return map[string]any{"deleted": canonical}, nil
}

// multiplierRow là một hệ số giá.
type multiplierRow struct {
	Scope      string  `json:"scope"`
	ScopeID    string  `json:"scope_id"`
	Multiplier float64 `json:"multiplier"`
	Note       string  `json:"note"`
	UpdatedAt  int64   `json:"updated_at"`
}

func multiplierList(a *App, c *Ctx) (any, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT scope, scope_id, multiplier, note, updated_at
		  FROM price_multipliers ORDER BY scope, scope_id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc hệ số giá: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]multiplierRow, 0, 16)
	for rows.Next() {
		var r multiplierRow
		if errScan := rows.Scan(&r.Scope, &r.ScopeID, &r.Multiplier, &r.Note, &r.UpdatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng hệ số: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt hệ số giá: %w", errRows)
	}
	return map[string]any{"multipliers": out}, nil
}

func multiplierSet(a *App, c *Ctx) (any, error) {
	var in multiplierRow
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if errSet := pricing.SetMultiplier(a.DB, in.Scope, in.ScopeID, in.Multiplier, in.Note); errSet != nil {
		return nil, errSet
	}
	return map[string]any{"scope": in.Scope, "scope_id": in.ScopeID, "multiplier": in.Multiplier}, nil
}
