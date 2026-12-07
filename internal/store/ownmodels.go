package store

import (
	"encoding/json"
	"fmt"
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

// OwnServedModels đọc các model đang bật của bốn đường plugin tự phục vụ từ
// hai bảng hợp nhất extra_targets và extra_sources.
// Quy tắc đồng nhất với cổng Serves: cặp nguồn riêng đã có hàng trong
// extra_targets chỉ được tính khi enabled=1 và state IN ('ok','pending'); cặp
// chưa có hàng trong extra_targets (hoặc thuộc kind='systemone') dự phòng
// tiền-quét từ JSON models của nguồn đang bật, kèm cả dạng <prefix>/<exposed>
// khi nguồn khai prefix.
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

	// 1. Model nguồn riêng (mkp-*) đã quét trong extra_targets (embed, rerank, live).
	inTargets := map[[2]string]bool{}
	if rows, err := db.SQL().Query(`
		SELECT kind, unit_id, model, COALESCE(provider, ''), seen_at, enabled, state
		  FROM extra_targets
		 WHERE unit_id LIKE 'mkp-%'`); err == nil {
		for rows.Next() {
			var kind, unitID, m, p, st string
			var at int64
			var en int
			if rows.Scan(&kind, &unitID, &m, &p, &at, &en, &st) != nil {
				continue
			}
			inTargets[[2]string{kind + "\x00" + unitID, strings.ToLower(m)}] = true
			if en == 1 && (st == "ok" || st == "pending") {
				add(m, p, at)
			}
		}
		_ = rows.Close()
	}

	// 2. Model nguồn riêng đang bật trong extra_sources (systemone luôn đọc ở đây;
	// embed/rerank/live dự phòng tiền-quét cho cặp chưa có trong extra_targets).
	if rows, err := db.SQL().Query(`
		SELECT id, kind, provider, prefix, models, updated_at
		  FROM extra_sources
		 WHERE disabled = 0`); err == nil {
		for rows.Next() {
			var id, kind, prov, prefix, raw string
			var at int64
			if rows.Scan(&id, &kind, &prov, &prefix, &raw, &at) != nil {
				continue
			}
			var ms []ownModelJSON
			if json.Unmarshal([]byte(raw), &ms) != nil {
				continue
			}
			pfx := strings.TrimSpace(prefix)
			for _, m := range ms {
				exp := m.exposed()
				if exp == "" {
					continue
				}
				prefixed := ""
				if pfx != "" {
					prefixed = pfx + "/" + exp
				}
				if kind == "systemone" {
					add(exp, prov, at)
					if prefixed != "" {
						add(prefixed, prov, at)
					}
					continue
				}
				if !inTargets[[2]string{kind + "\x00" + id, strings.ToLower(exp)}] {
					add(exp, prov, at)
				}
				if prefixed != "" && !inTargets[[2]string{kind + "\x00" + id, strings.ToLower(prefixed)}] {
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
