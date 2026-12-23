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
func adminPrice(db hàngĐọc, model string) (*priceRow, error) {
	p, err := scanPriceRow(db.QueryRow(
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
	// Giá mỗi lượt bằng 0 là không tính theo lượt, tức ô trống.
	if in.PerCallCredit != nil && *in.PerCallCredit == 0 {
		in.PerCallCredit = nil
	}
	// Con số không dùng được thì chặn ngay ở cửa. Hàng có THÀNH giá hay không thì
	// hỏi chính phép tra giá, sau khi ghi và trước khi kết giao dịch.
	for _, v := range []*float64{in.InputPerMtok, in.OutputPerMtok, in.ReasoningPerMtok,
		in.CacheReadPerMtok, in.CacheWritePerMtok, in.PerCallCredit} {
		if v != nil && *v < 0 {
			return nil, fmt.Errorf("%w: đơn giá không dùng được, không được âm", errBadRequest)
		}
	}
	if in.HoldMultiplier != nil && *in.HoldMultiplier > 1000 {
		return nil, fmt.Errorf("%w: đơn giá không dùng được, hệ số hold tối đa 1000", errBadRequest)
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
	// Ghi, bỏ tên gọi khác và giải lại giá đi trong MỘT giao dịch: lần lưu nào
	// không ra được giá sẽ thu thì hoàn tác trọn. Bản trước ghi xong mới hỏi, nên
	// câu trả lời là lỗi mà dữ liệu đã đổi, và model đi qua tên gọi khác thì mất
	// luôn nơi cấp giá, tức được phục vụ miễn phí.
	var (
		resolved     pricing.Resolved
		aliasRemoved string
		cũ, mới      *priceRow
	)
	errSave := a.DB.Tx(func(tx *sql.Tx) error {
		var errStep error
		if cũ, errStep = adminPrice(tx, model); errStep != nil {
			return errStep
		}
		// origin = 'admin' vì đây là giá người vận hành đặt; giá mồi mang 'seed' và
		// không bao giờ được đè lên quyết định của người vận hành.
		if _, errExec := tx.Exec(`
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
			return fmt.Errorf("ghi giá %s: %w", model, errExec)
		}
		if mới, errStep = adminPrice(tx, model); errStep != nil {
			return errStep
		}
		if aliasRemoved, errStep = pricing.ReleaseAlias(tx, model); errStep != nil {
			return errStep
		}
		if resolved, errStep = pricing.ResolveTx(tx, model); errStep != nil {
			if errors.Is(errStep, pricing.ErrUnpriced) {
				return fmt.Errorf("%w: chưa lưu gì. Không nơi nào có giá để lấp các ô để trống của %s, "+
					"hãy điền cả giá vào lẫn giá ra và không để cả hai bằng 0", errBadRequest, model)
			}
			return errStep
		}
		return checkApplied(in, resolved)
	})
	if errSave != nil {
		return nil, errSave
	}
	if cũ == nil {
		cũ = &priceRow{}
	}
	var đổi sổĐổi
	đổi.giá(*cũ, *mới)
	if aliasRemoved != "" {
		đổi = append(đổi, "bỏ tên gọi khác trỏ về "+aliasRemoved)
	}
	c.auditDetail = model + ": " + đổi.String()
	// Báo ra chứ không dọn lặng lẽ: người vận hành phải thấy hệ vừa bỏ một
	// phép map thay mình.
	out := map[string]any{"pricing": resolved}
	if aliasRemoved != "" {
		out["alias_removed"] = aliasRemoved
	}
	return out, nil
}

// checkApplied từ chối lần lưu mà giá vừa gõ không phải giá sẽ thu, để màn hình
// không bao giờ báo đã đặt một con số không ai bị thu.
func checkApplied(in priceRow, got pricing.Resolved) error {
	for _, cell := range []struct {
		typed   *float64
		charged float64
	}{{in.InputPerMtok, got.InputPerMtok}, {in.OutputPerMtok, got.OutputPerMtok}} {
		if cell.typed == nil {
			continue
		}
		if in.PerCallCredit == nil && got.PerCallCredit > 0 {
			return fmt.Errorf("%w: chưa lưu gì. Model này đang tính tiền theo lượt gọi, "+
				"muốn chuyển sang tính theo token thì điền cả giá vào lẫn giá ra", errBadRequest)
		}
		if *cell.typed != cell.charged {
			return fmt.Errorf("%w: chưa lưu gì. Giá vào và giá ra không thể cùng bằng 0", errBadRequest)
		}
	}
	return nil
}

func pricingDelete(a *App, c *Ctx) (any, error) {
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	canonical := pricing.Canonical(model)
	cũ, errOld := adminPrice(a.DB.SQL(), canonical)
	if errOld != nil {
		return nil, errOld
	}
	if cũ == nil {
		return nil, store.ErrNotFound
	}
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
	var đổi sổĐổi
	đổi.giá(*cũ, priceRow{})
	c.auditDetail = canonical + ": " + đổi.String()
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
	alias, target := pricing.Canonical(in.Alias), pricing.Canonical(in.Target)
	đíchCũ, ghiChúCũ, errOld := aliasCũ(a, alias)
	if errOld != nil {
		return nil, errOld
	}
	if errSet := pricing.SetAlias(a.DB, in.Alias, in.Target, in.Note); errSet != nil {
		return nil, errSet
	}
	var đổi sổĐổi
	đổi.ô("đích", đíchCũ, target)
	đổi.ô("ghi chú", ghiChúCũ, in.Note)
	c.auditDetail = alias + ": " + đổi.String()
	return map[string]any{"alias": alias, "target": target}, nil
}

// aliasCũ đọc một tên gọi khác đang khai. Bia mộ không phải một tên gọi khác, xem aliasList.
func aliasCũ(a *App, alias string) (target, note string, err error) {
	err = đọcCũ(a.DB.SQL(), `SELECT target, note FROM pricing_alias WHERE alias = ? AND origin <> ?`,
		[]any{alias, pricing.AliasBlocked}, &target, &note)
	return target, note, err
}

func aliasDelete(a *App, c *Ctx) (any, error) {
	alias, errAlias := c.Require("alias")
	if errAlias != nil {
		return nil, errAlias
	}
	canonical := pricing.Canonical(alias)
	đíchCũ, _, errOld := aliasCũ(a, canonical)
	if errOld != nil {
		return nil, errOld
	}
	// Hàng lượt quét sẽ dựng lại thì để bia mộ, nếu không thì lượt đồng bộ sau
	// tính ra đúng phép map vừa bị bỏ và dựng lại nó.
	removed, errBlock := pricing.BlockAlias(a.DB, canonical)
	if errBlock != nil {
		return nil, errBlock
	}
	if !removed {
		return nil, store.ErrNotFound
	}
	var đổi sổĐổi
	đổi.ô("đích", đíchCũ, "")
	c.auditDetail = canonical + ": " + đổi.String()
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
	hệSốCũ, ghiChúCũ, errOld := đọcHệSố(a, in.Scope, in.ScopeID)
	if errOld != nil {
		return nil, errOld
	}
	if errSet := pricing.SetMultiplier(a.DB, in.Scope, in.ScopeID, in.Multiplier, in.Note); errSet != nil {
		return nil, errSet
	}
	var đổi sổĐổi
	đổi.ô("hệ số", hệSốCũ, sốSổ(in.Multiplier))
	đổi.ô("ghi chú", ghiChúCũ, in.Note)
	sổHệSố(c, in.Scope, in.ScopeID, đổi)
	return map[string]any{"scope": in.Scope, "scope_id": in.ScopeID, "multiplier": in.Multiplier}, nil
}

// đọcHệSố đọc hệ số đang đặt cho một đối tượng, rỗng khi chưa có.
func đọcHệSố(a *App, scope, scopeID string) (hệSố, ghiChú string, err error) {
	var v sql.NullFloat64
	err = đọcCũ(a.DB.SQL(), `SELECT multiplier, note FROM price_multipliers WHERE scope = ? AND scope_id = ?`,
		[]any{scope, scopeID}, &v, &ghiChú)
	if v.Valid {
		hệSố = sốSổ(v.Float64)
	}
	return hệSố, ghiChú, err
}

// sổHệSố ghi lần đổi hệ số. Hệ số của một key nằm luôn trong sổ của key ấy: nó nhân vào
// mọi lượt của key, nên mở key ra phải thấy ai đặt.
func sổHệSố(c *Ctx, scope, scopeID string, đổi sổĐổi) {
	c.auditDetail = chữSổ(scope) + " " + scopeID + ": " + đổi.String()
	if scope == pricing.ScopeKey {
		c.auditKeyID = scopeID
	}
}
