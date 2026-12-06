package api

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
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

// priceColumns là các cột của một hàng bảng giá, theo đúng thứ tự scanPriceRow đọc.
const priceColumns = `model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
	cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
	hold_multiplier, origin, updated_at`

// scanPriceRow đọc một hàng bảng giá; ô NULL giữ nguyên nghĩa "chưa đặt".
func scanPriceRow(scan func(...any) error) (priceRow, error) {
	var (
		p                      priceRow
		perCall, cRead, cWrite sql.NullFloat64
		hold                   sql.NullFloat64
	)
	if err := scan(&p.Model, &p.InputPerMtok, &p.OutputPerMtok,
		&p.ReasoningPerMtok, &cRead, &cWrite,
		&perCall, &hold, &p.Origin, &p.UpdatedAt); err != nil {
		return p, err
	}
	p.HoldMultiplier = floatOrNil(hold)
	p.PerCallCredit = floatOrNil(perCall)
	p.CacheReadPerMtok = floatOrNil(cRead)
	p.CacheWritePerMtok = floatOrNil(cWrite)
	return p, nil
}

func pricingList(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(500, 5000)
	rows, errQuery := a.DB.SQL().Query(`
		SELECT `+priceColumns+`
		  FROM pricing
		 ORDER BY model
		 LIMIT ? OFFSET ?`, limit, offset)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc bảng giá: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]priceRow, 0, 64)
	for rows.Next() {
		p, errScan := scanPriceRow(rows.Scan)
		if errScan != nil {
			return nil, fmt.Errorf("đọc hàng giá: %w", errScan)
		}
		out = append(out, p)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt bảng giá: %w", errRows)
	}
	return map[string]any{"pricing": out}, nil
}

// adminPrice đọc hàng giá admin của MỘT model, tra bằng tên đã chuẩn hoá như
// lúc lưu. nil nghĩa model chưa có hàng nào.
func adminPrice(a *App, model string) (*priceRow, error) {
	p, err := scanPriceRow(a.DB.SQL().QueryRow(
		`SELECT `+priceColumns+` FROM pricing WHERE model = ?`, pricing.Canonical(model)).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("đọc giá admin của %s: %w", model, err)
	}
	return &p, nil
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
	chiHeSo := in.InputPerMtok == nil && in.OutputPerMtok == nil && in.PerCallCredit == nil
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
	// Origin: admin | auto. Màn hình cần phân biệt một phép map hệ tự đoán với
	// một quyết định của người vận hành, vì hai thứ đó đáng tin khác nhau.
	Origin string `json:"origin"`
	// AutoReason là lý do của một hàng tự map, dạng JSON.
	AutoReason string `json:"auto_reason,omitempty"`
	UpdatedAt  int64  `json:"updated_at"`
}

// aliasList KHÔNG trả bia mộ. Bia mộ là trí nhớ của lượt quét, không phải một
// tên gọi khác: người vận hành bấm Bỏ là muốn hàng ấy biến mất, và bản trước
// vẫn vẽ nó lại thành một hàng "đã bỏ".
func aliasList(a *App, c *Ctx) (any, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT alias, target, note, origin, auto_reason, updated_at
		   FROM pricing_alias WHERE origin <> ? ORDER BY alias`, pricing.AliasBlocked)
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
	// Hàng lượt quét sẽ dựng lại thì để bia mộ, nếu không thì lượt đồng bộ sau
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
	// Đối tượng của hệ số, đọc lúc liệt kê: tên để hiện, nhà cung cấp của
	// credential, và trạng thái live | gone | missing. Màn hình không phải tự
	// tra trong một danh sách credential mà nó có thể chưa nạp hay đã lọc.
	TargetLabel    string `json:"target_label,omitempty"`
	TargetProvider string `json:"target_provider,omitempty"`
	TargetState    string `json:"target_state,omitempty"`
}

// Ba trạng thái của đối tượng một hệ số.
const (
	targetLive    = "live"
	targetGone    = "gone"
	targetMissing = "missing"
)

// multiplierTarget đọc đối tượng của một hệ số. Nhà cung cấp và credential
// "còn" theo đúng catalog.LiveSQL; key còn khi hàng của nó còn.
func multiplierTarget(a *App, scope, id string) (label, provider, state string, err error) {
	switch scope {
	case pricing.ScopeProvider:
		live, errLive := catalog.ProviderLive(a.DB, id)
		if errLive != nil || live {
			return id, id, targetLive, errLive
		}
		var n int
		if errRow := a.DB.SQL().QueryRow(
			`SELECT COUNT(1) FROM upstream_accounts WHERE provider = ?`, id).Scan(&n); errRow != nil {
			return "", "", "", fmt.Errorf("tra nhà cung cấp %s: %w", id, errRow)
		}
		if n > 0 {
			return id, id, targetGone, nil
		}
		return id, id, targetMissing, nil
	case pricing.ScopeUpstream:
		var status string
		errRow := a.DB.SQL().QueryRow(
			`SELECT label, provider, status FROM upstream_accounts WHERE id = ?`, id).
			Scan(&label, &provider, &status)
		switch {
		case errors.Is(errRow, sql.ErrNoRows):
			return "", "", targetMissing, nil
		case errRow != nil:
			return "", "", "", fmt.Errorf("tra credential %s: %w", id, errRow)
		case status == catalog.StatusGone:
			return label, provider, targetGone, nil
		}
		return label, provider, targetLive, nil
	case pricing.ScopeKey:
		errRow := a.DB.SQL().QueryRow(`SELECT name FROM keys WHERE id = ?`, id).Scan(&label)
		switch {
		case errors.Is(errRow, sql.ErrNoRows):
			return "", "", targetMissing, nil
		case errRow != nil:
			return "", "", "", fmt.Errorf("tra key %s: %w", id, errRow)
		}
		return label, "", targetLive, nil
	}
	return "", "", "", fmt.Errorf("%w: phạm vi hệ số %q", pricing.ErrInvalidValue, scope)
}

func multiplierList(a *App, c *Ctx) (any, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT scope, scope_id, multiplier, note, updated_at
		  FROM price_multipliers ORDER BY scope, scope_id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc hệ số giá: %w", errQuery)
	}
	out := make([]multiplierRow, 0, 16)
	for rows.Next() {
		var r multiplierRow
		if errScan := rows.Scan(&r.Scope, &r.ScopeID, &r.Multiplier, &r.Note, &r.UpdatedAt); errScan != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("đọc hàng hệ số: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("duyệt hệ số giá: %w", errRows)
	}
	_ = rows.Close()
	// Tra đối tượng SAU khi đóng con trỏ: đọc lồng trong lúc con trỏ còn mở
	// giữ hai kết nối cùng lúc.
	for i := range out {
		label, provider, state, errTarget := multiplierTarget(a, out[i].Scope, out[i].ScopeID)
		if errTarget != nil {
			return nil, errTarget
		}
		out[i].TargetLabel, out[i].TargetProvider, out[i].TargetState = label, provider, state
	}
	return map[string]any{"multipliers": out}, nil
}

// multiplierSet đặt một hệ số, và chỉ cho đặt lên đối tượng ĐANG CÓ.
//
// Bản trước nhận mọi thứ: đối tượng rỗng, credential đã gỡ khỏi CPA, mã gõ
// sai. Hệ số khi đó nằm trong bảng mà không bao giờ nhân vào lượt nào, và màn
// hình vẫn báo đã đặt. Lỗi của người nhập ra 400, không ra 500.
func multiplierSet(a *App, c *Ctx) (any, error) {
	var in multiplierRow
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	in.ScopeID = strings.TrimSpace(in.ScopeID)
	if in.ScopeID == "" {
		return nil, fmt.Errorf("%w: chưa chọn đối tượng của hệ số", errBadRequest)
	}
	_, _, state, errTarget := multiplierTarget(a, in.Scope, in.ScopeID)
	if errTarget != nil {
		return nil, errTarget
	}
	switch state {
	case targetGone:
		return nil, fmt.Errorf("%w: %s đã gỡ khỏi CPA", errBadRequest, in.ScopeID)
	case targetMissing:
		return nil, fmt.Errorf("%w: không có %s nào mang mã %s", errBadRequest, in.Scope, in.ScopeID)
	}
	if errSet := pricing.SetMultiplier(a.DB, in.Scope, in.ScopeID, in.Multiplier, in.Note); errSet != nil {
		return nil, errSet
	}
	return map[string]any{"scope": in.Scope, "scope_id": in.ScopeID, "multiplier": in.Multiplier}, nil
}
