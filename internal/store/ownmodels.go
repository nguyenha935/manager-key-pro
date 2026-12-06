package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

// OwnModel là một model đang được phục vụ bởi nguồn riêng của MKP (Embeddings,
// System One, và sau này là Rerank) — những model CPA không biết qua /v1/models.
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
// Luôn đóng mọi con trỏ đọc trước khi trả về để an toàn với MaxOpenConns(1).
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

	// 1. Model embedding đã kiểm dùng được (ưu tiên nguồn riêng mkp-embed).
	if rows, err := db.SQL().Query(`
		SELECT model, COALESCE(provider, ''), seen_at
		  FROM embed_targets
		 WHERE enabled = 1 AND state = 'ok' AND credential_id LIKE 'mkp-embed:%'`); err == nil {
		for rows.Next() {
			var m, p string
			var at int64
			if rows.Scan(&m, &p, &at) == nil {
				add(m, p, at)
			}
		}
		_ = rows.Close()
	}

	// 2. Model nguồn riêng embedding đang bật (kể cả vừa thêm chưa kịp probe xong).
	if rows, err := db.SQL().Query(`
		SELECT models, updated_at FROM embed_providers WHERE disabled = 0`); err == nil {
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
				add(m.exposed(), "mkp-embed", at)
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

	// 4. Model rerank đã kiểm dùng được từ nguồn riêng mkp-rerank.
	if rows, err := db.SQL().Query(`
		SELECT model, COALESCE(provider, ''), seen_at
		  FROM rerank_targets
		 WHERE enabled = 1 AND state = 'ok' AND credential_id LIKE 'mkp-rerank:%'`); err == nil {
		for rows.Next() {
			var m, p string
			var at int64
			if rows.Scan(&m, &p, &at) == nil {
				add(m, p, at)
			}
		}
		_ = rows.Close()
	}

	// 5. Model nguồn riêng rerank đang bật (kể cả vừa thêm chưa kịp probe xong).
	if rows, err := db.SQL().Query(`
		SELECT models, updated_at FROM rerank_providers WHERE disabled = 0`); err == nil {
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
				add(m.exposed(), "mkp-rerank", at)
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
