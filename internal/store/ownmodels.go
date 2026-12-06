package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

// OwnModel là một model đang được phục vụ bởi nguồn riêng của MKP (Embeddings,
// System One, Rerank) — những model CPA không biết qua /v1/models.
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

// OwnServedModels đọc các model đang bật của những đường plugin tự phục vụ.
// Quy tắc đồng nhất với cổng Serves: cặp nguồn riêng đã có hàng trong *_targets
// chỉ được tính khi enabled=1 và state IN ('ok','pending'); cặp chưa có hàng
// trong *_targets mới dự phòng tiền-quét từ JSON models của nguồn đang bật.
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

	// 1. Model embedding của nguồn riêng mkp-embed đã quét trong embed_targets.
	inEmbed := map[[2]string]bool{}
	if rows, err := db.SQL().Query(`
		SELECT credential_id, model, COALESCE(provider, ''), seen_at, enabled, state
		  FROM embed_targets
		 WHERE credential_id LIKE 'mkp-embed:%'`); err == nil {
		for rows.Next() {
			var credID, m, p, st string
			var at int64
			var en int
			if rows.Scan(&credID, &m, &p, &at, &en, &st) != nil {
				continue
			}
			inEmbed[[2]string{credID, strings.ToLower(m)}] = true
			if en == 1 && (st == "ok" || st == "pending") {
				add(m, p, at)
			}
		}
		_ = rows.Close()
	}

	// 2. Dự phòng tiền-quét cho nguồn riêng embedding đang bật mà cặp chưa có trong embed_targets.
	if rows, err := db.SQL().Query(`
		SELECT id, models, updated_at FROM embed_providers WHERE disabled = 0`); err == nil {
		for rows.Next() {
			var id, raw string
			var at int64
			if rows.Scan(&id, &raw, &at) != nil {
				continue
			}
			var ms []ownModelJSON
			if json.Unmarshal([]byte(raw), &ms) != nil {
				continue
			}
			for _, m := range ms {
				exp := m.exposed()
				if exp == "" || inEmbed[[2]string{id, strings.ToLower(exp)}] {
					continue
				}
				add(exp, "mkp-embed", at)
			}
		}
		_ = rows.Close()
	}

	// 3. Model nguồn System One đang bật.
	if rows, err := db.SQL().Query(`
		SELECT models, updated_at FROM systemone_sources WHERE disabled = 0`); err == nil {
		for rows.Next() {
			var raw string
			var at int64
			if rows.Scan(&raw, &at) != nil {
				continue
			}
			var ms []ownModelJSON
			if json.Unmarshal([]byte(raw), &ms) != nil {
				continue
			}
			for _, m := range ms {
				add(m.exposed(), "mkp-systemone", at)
			}
		}
		_ = rows.Close()
	}

	// 4. Model rerank của nguồn riêng mkp-rerank đã quét trong rerank_targets.
	inRerank := map[[2]string]bool{}
	if rows, err := db.SQL().Query(`
		SELECT credential_id, model, COALESCE(provider, ''), seen_at, enabled, state
		  FROM rerank_targets
		 WHERE credential_id LIKE 'mkp-rerank:%'`); err == nil {
		for rows.Next() {
			var credID, m, p, st string
			var at int64
			var en int
			if rows.Scan(&credID, &m, &p, &at, &en, &st) != nil {
				continue
			}
			inRerank[[2]string{credID, strings.ToLower(m)}] = true
			if en == 1 && (st == "ok" || st == "pending") {
				add(m, p, at)
			}
		}
		_ = rows.Close()
	}

	// 5. Dự phòng tiền-quét cho nguồn riêng rerank đang bật mà cặp chưa có trong rerank_targets.
	if rows, err := db.SQL().Query(`
		SELECT id, models, updated_at FROM rerank_providers WHERE disabled = 0`); err == nil {
		for rows.Next() {
			var id, raw string
			var at int64
			if rows.Scan(&id, &raw, &at) != nil {
				continue
			}
			var ms []ownModelJSON
			if json.Unmarshal([]byte(raw), &ms) != nil {
				continue
			}
			for _, m := range ms {
				exp := m.exposed()
				if exp == "" || inRerank[[2]string{id, strings.ToLower(exp)}] {
					continue
				}
				add(exp, "mkp-rerank", at)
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
