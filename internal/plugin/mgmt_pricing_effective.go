package plugin

import (
	"net/http"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bảng giá HIỆU LỰC: mỗi model CPA đang phục vụ, giá thật đang dùng, và giá đó
// đến từ đâu.
//
// Vấn đề của bản trước: trang bảng giá bày ba bảng rời (nguồn sync, catalog
// nguồn ngoài, "giá đè theo model") và không bảng nào trả lời câu hỏi duy nhất
// admin cần — "model này đang tính bao nhiêu?". Bộ lọc "model đang phục vụ" thì
// đọc `upstream_accounts.models`, mà cột đó RỖNG với account OAuth cho tới khi
// có traffic → lọc xong ra 0 dòng model gemini/gpt dù host phục vụ 13 cái.
//
// Endpoint này lấy danh sách model từ CHÍNH host (/v1/models qua /cpa/models),
// rồi với mỗi model gọi pricing.Resolve — cùng hàm mà đường tính tiền dùng. Cột
// "nguồn" nói admin | base:<nguồn sync> | default | chưa có giá, nên không còn
// phải đoán vì sao một model đắt hay bị tính 0.

type effectivePriceRow struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	OwnedBy  string `json:"owned_by"`
	// Giá đơn vị, micro-credit cho 1 triệu token.
	InputPerMtok    float64 `json:"input_per_mtok"`
	OutputPerMtok   float64 `json:"output_per_mtok"`
	CacheRead       float64 `json:"cache_read_per_mtok"`
	HoldMult        float64 `json:"hold_multiplier"`
	PricingRevision string  `json:"pricing_revision,omitempty"`
	// Origin: admin | base:<source> | default | unpriced.
	Origin string `json:"origin"`
	// AdminSet đúng khi model có hàng trong bảng `pricing` (giá admin tự đặt).
	AdminSet bool `json:"admin_set"`
	// Served đúng khi host đang thực sự phục vụ model này.
	Served bool `json:"served"`
}

// mgmtPricingEffective phục vụ GET /pricing/effective.
func mgmtPricingEffective(req managementRequest) ([]byte, error) {
	q := strings.ToLower(strings.TrimSpace(queryVal(req, "q")))

	// Read-only endpoint: do not synchronously call host RPC or mutate the
	// catalog. Refresh is handled by the explicit sync action/janitor.

	// Model host đang phục vụ + provider suy ra, dùng chung logic với /cpa/models.
	known := map[string]bool{}
	if accounts, errList := app.db.UpstreamAccounts().List(); errList == nil {
		for _, acc := range accounts {
			if acc.Status == "stale" {
				continue
			}
			known[strings.ToLower(acc.Provider)] = true
		}
	}
	served, errServed := fetchHostServedModels(app.portalCfg.CPAConfigPath)
	hostErr := ""
	if errServed != nil {
		hostErr = errServed.Error()
	}

	// Model admin đã đặt giá — kể cả model host không phục vụ (giá vẫn có hiệu
	// lực nếu sau này host thêm model đó).
	adminModels := map[string]bool{}
	if rows, errRows := app.db.SQL().Query(`SELECT model FROM pricing`); errRows == nil {
		for rows.Next() {
			var m string
			if errScan := rows.Scan(&m); errScan == nil {
				adminModels[pricing.CanonicalModelName(m)] = true
			}
		}
		_ = rows.Close()
	}

	seen := map[string]bool{}
	out := make([]effectivePriceRow, 0, len(served)+len(adminModels))
	add := func(model, ownedBy string, isServed bool) {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			return
		}
		if q != "" && !strings.Contains(strings.ToLower(model), q) {
			return
		}
		seen[model] = true
		row := effectivePriceRow{
			Model: model, OwnedBy: ownedBy,
			Provider: ownedByToProvider(ownedBy, known),
			AdminSet: adminModels[pricing.CanonicalModelName(model)], Served: isServed,
		}
		resolved, errResolve := pricing.Resolve(app.db, model)
		row.Origin = resolved.Origin
		if errResolve == nil {
			row.InputPerMtok = resolved.InputPerMtok
			row.OutputPerMtok = resolved.OutputPerMtok
			row.CacheRead = resolved.CacheReadPerMtok
			row.HoldMult = resolved.HoldMultiplier
			row.PricingRevision = resolved.Revision
		}
		out = append(out, row)
	}
	for _, m := range served {
		add(m.ID, m.OwnedBy, true)
	}
	for model := range adminModels {
		add(model, "", false)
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

	return mgmtJSON(http.StatusOK, map[string]any{
		"rows":           out,
		"served_count":   len(served),
		"unpriced_count": unpriced,
		"host_reachable": errServed == nil,
		"host_state": func() string {
			if errServed != nil {
				return "host_unreachable"
			}
			if len(served) == 0 {
				return "host_empty"
			}
			return "served"
		}(),
		"host_error": hostErr,
		"last_sync":  app.db.Settings().GetInt(store.SettingPricingLastSync, 0),
		"sync_state": app.db.Settings().Get(store.SettingPricingSyncState),
	})
}
