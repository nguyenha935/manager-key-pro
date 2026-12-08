package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// OwnModel là một model đang được phục vụ bởi nguồn riêng của MKP (Embeddings,
// Rerank, Gemini Live, System One) — những model CPA không biết qua /v1/models.
//
// Đặt ở gói store (bậc 1) để cả pricing (bậc 2), catalog (bậc 3) lẫn api (bậc 5)
// dùng chung một nguồn sự thật mà không vi phạm đồ thị phụ thuộc một chiều.
type OwnModel struct {
	Model    string
	Provider string
	SeenAt   int64
}

type ownModelJSON struct {
	Name  string `json:"name"`
	Alias string `json:"alias"`
}

func (m ownModelJSON) exposed() string {
	if a := strings.TrimSpace(m.Alias); a != "" {
		return a
	}
	return strings.TrimSpace(m.Name)
}

// ownExcluded kiểm một model có khớp danh sách excluded JSON của extra_sources
// không (không phân biệt hoa thường, '*' khớp mọi chuỗi kể cả '/'), khớp 1:1
// với catalog.Excluded nhưng giữ thuần ở bậc 1 không nhập gói bậc trên.
func ownExcluded(rawJSON, name, exposed string) bool {
	rawJSON = strings.TrimSpace(rawJSON)
	if rawJSON == "" || rawJSON == "[]" {
		return false
	}
	var patterns []string
	if json.Unmarshal([]byte(rawJSON), &patterns) != nil || len(patterns) == 0 {
		return false
	}
	n := strings.TrimSpace(name)
	e := strings.TrimSpace(exposed)
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		re, err := regexp.Compile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(p), `\*`, ".*") + "$")
		if err != nil {
			continue
		}
		if (n != "" && re.MatchString(n)) || (e != "" && re.MatchString(e)) {
			return true
		}
	}
	return false
}

// OwnServedModels đọc các model đang bật của bốn đường plugin tự phục vụ từ
// hai bảng hợp nhất extra_targets và extra_sources.
// Quy tắc đồng nhất với cổng Serves: chỉ tính nguồn đang bật (disabled=0), lọc
// excluded-models ở cả hai nhánh; cặp nguồn riêng đã có hàng trong extra_targets
// chỉ được tính khi enabled=1 và state IN ('ok','pending') (kèm <prefix>/<model>
// khi nguồn khai prefix, không để rò dạng có prefix khi target bị tắt/lỗi); cặp
// chưa có hàng trong extra_targets (hoặc thuộc kind='systemone') dự phòng
// tiền-quét từ JSON models của nguồn đang bật.
// Luôn đóng mọi con trỏ đọc trước khi mở truy vấn kế tiếp để an toàn với MaxOpenConns(1).
func OwnServedModels(db *DB) ([]OwnModel, error) {
	if db == nil {
		return nil, nil
	}
	seen := map[string]int{}
	var out []OwnModel
	add := func(model, provider string, seenAt int64) {
		model = strings.TrimSpace(model)
		if model == "" {
			return
		}
		k := strings.ToLower(model)
		if idx, ok := seen[k]; ok {
			if seenAt > out[idx].SeenAt {
				out[idx].SeenAt = seenAt
			}
			return
		}
		seen[k] = len(out)
		out = append(out, OwnModel{Model: model, Provider: provider, SeenAt: seenAt})
	}

	// 1. Model nguồn riêng (mkp-*) đã quét trong extra_targets (embed, rerank, live),
	// JOIN extra_sources để loại bỏ nguồn đã tắt (disabled = 1) và áp prefix/excluded.
	inTargets := map[[2]string]bool{}
	if rows, err := db.SQL().Query(`
		SELECT t.kind, t.unit_id, t.model, COALESCE(t.upstream, ''), COALESCE(t.provider, ''),
		       t.seen_at, t.enabled, t.state, COALESCE(s.prefix, ''), COALESCE(s.excluded, '[]')
		  FROM extra_targets t
		  JOIN extra_sources s ON s.id = t.unit_id
		 WHERE t.unit_id LIKE 'mkp-%' AND s.disabled = 0`); err == nil {
		for rows.Next() {
			var kind, unitID, m, upstream, p, st, sPrefix, rawExcl string
			var at int64
			var en int
			if rows.Scan(&kind, &unitID, &m, &upstream, &p, &at, &en, &st, &sPrefix, &rawExcl) != nil {
				continue
			}
			exp := strings.TrimSpace(m)
			if exp == "" {
				continue
			}
			inTargets[[2]string{kind + "\x00" + unitID, strings.ToLower(exp)}] = true
			if en == 1 && (st == "ok" || st == "pending") && !ownExcluded(rawExcl, upstream, exp) {
				add(exp, p, at)
				if pfx := strings.Trim(strings.TrimSpace(sPrefix), "/"); pfx != "" {
					prefixed := pfx + "/" + exp
					if !ownExcluded(rawExcl, upstream, prefixed) {
						add(prefixed, p, at)
					}
				}
			}
		}
		_ = rows.Close()
	}

	// 2. Model nguồn riêng đang bật trong extra_sources (systemone luôn đọc ở đây;
	// embed/rerank/live dự phòng tiền-quét cho cặp chưa có trong extra_targets).
	if rows, err := db.SQL().Query(`
		SELECT id, kind, provider, prefix, models, COALESCE(excluded, '[]'), updated_at
		  FROM extra_sources
		 WHERE disabled = 0`); err == nil {
		for rows.Next() {
			var id, kind, prov, prefix, raw, rawExcl string
			var at int64
			if rows.Scan(&id, &kind, &prov, &prefix, &raw, &rawExcl, &at) != nil {
				continue
			}
			var ms []ownModelJSON
			if json.Unmarshal([]byte(raw), &ms) != nil {
				continue
			}
			pfx := strings.Trim(strings.TrimSpace(prefix), "/")
			for _, m := range ms {
				exp := m.exposed()
				if exp == "" || ownExcluded(rawExcl, m.Name, exp) {
					continue
				}
				prefixed := ""
				if pfx != "" {
					cand := pfx + "/" + exp
					if !ownExcluded(rawExcl, m.Name, cand) {
						prefixed = cand
					}
				}
				if kind == "systemone" {
					add(exp, prov, at)
					if prefixed != "" {
						add(prefixed, prov, at)
					}
					continue
				}
				// Cặp (kind, id, exp) đã do extra_targets quản lý (kể cả khi bị tắt
				// hoặc lỗi) thì bỏ qua cả exp lẫn <prefix>/<exp>.
				if inTargets[[2]string{kind + "\x00" + id, strings.ToLower(exp)}] {
					continue
				}
				add(exp, prov, at)
				if prefixed != "" {
					add(prefixed, prov, at)
				}
			}
		}
		_ = rows.Close()
	}

	return out, nil
}

// OwnServedModelsErr như OwnServedModels nhưng trả lỗi nếu không truy vấn được
// bất kỳ bảng nguồn nào (dùng cho phép kiểm).
func OwnServedModelsErr(db *DB) ([]OwnModel, error) {
	if db == nil {
		return nil, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	return OwnServedModels(db)
}
