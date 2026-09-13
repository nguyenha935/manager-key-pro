package api

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// upstreamKeyRow là một credential của máy chủ, đã giải nghĩa cho người đọc.
//
// Cột sources trong bảng là cờ bit, và một con số như 7 không nói được gì trên
// màn hình. SourceNames dịch nó ra tên nguồn, để câu hỏi "vì sao hàng này còn
// ở đây" trả lời được ngay tại chỗ nhìn.
type upstreamKeyRow struct {
	ID          string   `json:"id"`
	Provider    string   `json:"provider"`
	Kind        string   `json:"kind"`
	Label       string   `json:"label"`
	BaseURL     string   `json:"base_url"`
	Status      string   `json:"status"`
	Disabled    bool     `json:"disabled"`
	Sources     int64    `json:"sources"`
	SourceNames []string `json:"source_names"`
	// ModelCount là số model máy chủ đang phục vụ thuộc nhà cung cấp của hàng
	// này. Nó là con số của NHÀ CUNG CẤP chứ không của riêng credential: máy
	// chủ không nói model nào đi qua credential nào.
	ModelCount   int   `json:"model_count"`
	FirstSeen    int64 `json:"first_seen"`
	LastSeen     int64 `json:"last_seen"`
	HostSeenAt   int64 `json:"host_seen_at"`
	ConfigSeenAt int64 `json:"config_seen_at"`
	// Tail là bốn ký tự cuối của mã băm, để màn hình gọi credential bằng đuôi
	// đó thay vì cả chuỗi băm.
	Tail string `json:"tail"`
}

func upstreamKeys(a *App, c *Ctx) (any, error) {
	counts, errCounts := modelCountByProvider(a)
	if errCounts != nil {
		return nil, errCounts
	}

	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, provider, kind, label, base_url, status, disabled, sources,
			first_seen, last_seen, host_seen_at, config_seen_at
		  FROM upstream_accounts
		 ORDER BY provider, id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh mục credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]upstreamKeyRow, 0, 64)
	for rows.Next() {
		var (
			r        upstreamKeyRow
			disabled int
		)
		if errScan := rows.Scan(&r.ID, &r.Provider, &r.Kind, &r.Label, &r.BaseURL,
			&r.Status, &disabled, &r.Sources, &r.FirstSeen, &r.LastSeen,
			&r.HostSeenAt, &r.ConfigSeenAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng credential: %w", errScan)
		}
		r.Disabled = disabled != 0
		r.Tail = credentialTail(r.ID)
		r.SourceNames = sourceNames(r.Sources)
		r.ModelCount = counts[r.Provider]
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh mục credential: %w", errRows)
	}
	return map[string]any{"keys": out, "model_counts": counts}, nil
}

// sourceNames dịch cờ bit của cột sources ra tên đọc được. Cờ bằng 0 nghĩa là
// không nguồn nào còn thấy credential này, và danh sách rỗng nói đúng điều đó.
func sourceNames(bits int64) []string {
	out := make([]string, 0, 4)
	for _, pair := range []struct {
		bit  int64
		name string
	}{
		{catalog.SourceHost, "host"},
		{catalog.SourceConfig, "config"},
		{catalog.SourceAuthDir, "authdir"},
		{catalog.SourcePick, "pick"},
	} {
		if bits&pair.bit != 0 {
			out = append(out, pair.name)
		}
	}
	return out
}

// modelCountByProvider đếm model đang phục vụ theo gợi ý nhà cung cấp.
func modelCountByProvider(a *App) (map[string]int, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT provider_hint, COUNT(*) FROM host_models
		 WHERE provider_hint <> '' GROUP BY provider_hint`)
	if errQuery != nil {
		return nil, fmt.Errorf("đếm model theo nhà cung cấp: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]int{}
	for rows.Next() {
		var (
			provider string
			count    int
		)
		if errScan := rows.Scan(&provider, &count); errScan != nil {
			return nil, fmt.Errorf("đọc số model của một nhà cung cấp: %w", errScan)
		}
		out[provider] = count
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt số model theo nhà cung cấp: %w", errRows)
	}
	return out, nil
}
