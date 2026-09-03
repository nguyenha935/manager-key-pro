package store

import (
	"fmt"
)

// Sources of catalog rows.
const (
	AccountSourceScheduler = "scheduler"
	AccountSourceConfig    = "config"
)

// UpstreamAccount is one upstream credential CPA may route to, as observed by
// the plugin. IDs are opaque host-side identifiers; base_url and models are
// best-effort metadata for the admin UI, never credentials.
type UpstreamAccount struct {
	ID          string
	Provider    string
	BaseURL     string
	AccountType string
	Models      []string
	Source      string
	Status      string
	FirstSeen   int64
	LastSeen    int64
}

// UpstreamAccountsRepo maintains the discovered-account catalog.
type UpstreamAccountsRepo struct{ db *DB }

// UpstreamAccounts returns the repository handle.
func (d *DB) UpstreamAccounts() *UpstreamAccountsRepo { return &UpstreamAccountsRepo{db: d} }

// Upsert records an observation. Source and identity never change once known;
// metadata fields refresh whenever a richer observation arrives.
func (r *UpstreamAccountsRepo) Upsert(acc UpstreamAccount) error {
	if acc.ID == "" || acc.Provider == "" {
		return fmt.Errorf("upstream account needs id and provider")
	}
	if acc.Source != AccountSourceScheduler && acc.Source != AccountSourceConfig {
		return fmt.Errorf("invalid account source %q", acc.Source)
	}
	now := Now()
	_, errExec := r.db.sql.Exec(`
		INSERT INTO upstream_accounts
			(id, provider, base_url, account_type, models, source, status, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id, provider) DO UPDATE SET
			base_url     = COALESCE(excluded.base_url, upstream_accounts.base_url),
			account_type = COALESCE(excluded.account_type, upstream_accounts.account_type),
			models       = CASE WHEN excluded.models <> '[]'
			                    THEN excluded.models ELSE upstream_accounts.models END,
			status       = COALESCE(excluded.status, upstream_accounts.status),
			last_seen    = CASE WHEN excluded.last_seen > upstream_accounts.last_seen
			                    THEN excluded.last_seen ELSE upstream_accounts.last_seen END`,
		acc.ID, acc.Provider, nullIfEmpty(acc.BaseURL), nullIfEmpty(acc.AccountType),
		encodeJSONList(acc.Models), acc.Source, nullIfEmpty(acc.Status), now, now)
	if errExec != nil {
		return fmt.Errorf("upsert upstream account: %w", errExec)
	}
	return nil
}

// List returns the whole catalog, most recently seen first.
func (r *UpstreamAccountsRepo) List() ([]UpstreamAccount, error) {
	return r.query(`SELECT ` + upstreamAccountColumns + ` FROM upstream_accounts
		ORDER BY last_seen DESC, provider, id`)
}

// ListByProvider filters the catalog to one provider.
func (r *UpstreamAccountsRepo) ListByProvider(provider string) ([]UpstreamAccount, error) {
	return r.query(`SELECT `+upstreamAccountColumns+` FROM upstream_accounts
		WHERE provider = ? ORDER BY last_seen DESC, id`, provider)
}

// ByRef loads the exact (id, provider) pair; nil when unknown. SetBindings uses
// this to reject references to accounts that do not exist upstream.
func (r *UpstreamAccountsRepo) ByRef(id, provider string) (*UpstreamAccount, error) {
	rows, errList := r.query(`SELECT `+upstreamAccountColumns+` FROM upstream_accounts
		WHERE id = ? AND provider = ?`, id, provider)
	if errList != nil {
		return nil, errList
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// ExistsID reports whether any provider knows this account ID.
func (r *UpstreamAccountsRepo) ExistsID(id string) (bool, error) {
	var count int
	if errQuery := r.db.sql.QueryRow(
		`SELECT COUNT(*) FROM upstream_accounts WHERE id = ?`, id).Scan(&count); errQuery != nil {
		return false, fmt.Errorf("count upstream accounts: %w", errQuery)
	}
	return count > 0, nil
}

// Providers lists distinct providers with account counts, for the selector UI.
func (r *UpstreamAccountsRepo) Providers() ([]ProviderCount, error) {
	rows, errQuery := r.db.sql.Query(
		`SELECT provider, COUNT(*) FROM upstream_accounts GROUP BY provider ORDER BY provider`)
	if errQuery != nil {
		return nil, fmt.Errorf("list providers: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]ProviderCount, 0, 4)
	for rows.Next() {
		var item ProviderCount
		if errScan := rows.Scan(&item.Provider, &item.Accounts); errScan != nil {
			return nil, fmt.Errorf("scan provider: %w", errScan)
		}
		out = append(out, item)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate providers: %w", errRows)
	}
	return out, nil
}

// ProviderCount is one row of the provider summary.
type ProviderCount struct {
	Provider string
	Accounts int
}

// Models lists distinct model names seen across the catalog, for the selector
// UI. Models attached to a specific provider come from the account rows.
func (r *UpstreamAccountsRepo) Models() ([]string, error) {
	rows, errQuery := r.db.sql.Query(`SELECT DISTINCT models FROM upstream_accounts WHERE models <> '[]'`)
	if errQuery != nil {
		return nil, fmt.Errorf("list catalog models: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	seen := make(map[string]bool)
	for rows.Next() {
		var raw string
		if errScan := rows.Scan(&raw); errScan != nil {
			return nil, fmt.Errorf("scan models: %w", errScan)
		}
		for _, model := range decodeJSONList(raw) {
			seen[model] = true
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate models: %w", errRows)
	}
	out := make([]string, 0, len(seen))
	for model := range seen {
		out = append(out, model)
	}
	sortStrings(out)
	return out, nil
}

const upstreamAccountColumns = `id, provider, COALESCE(base_url,''), COALESCE(account_type,''),
	models, source, COALESCE(status,''), first_seen, last_seen`

func (r *UpstreamAccountsRepo) query(q string, args ...any) ([]UpstreamAccount, error) {
	rows, errQuery := r.db.sql.Query(q, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("query upstream accounts: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]UpstreamAccount, 0, 8)
	for rows.Next() {
		var acc UpstreamAccount
		var models string
		if errScan := rows.Scan(&acc.ID, &acc.Provider, &acc.BaseURL, &acc.AccountType,
			&models, &acc.Source, &acc.Status, &acc.FirstSeen, &acc.LastSeen); errScan != nil {
			return nil, fmt.Errorf("scan upstream account: %w", errScan)
		}
		acc.Models = decodeJSONList(models)
		out = append(out, acc)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate upstream accounts: %w", errRows)
	}
	return out, nil
}

// DeleteLegacyConfigRows xoá hẳn các hàng catalog có id kiểu "config-*" — id do
// bản cũ tự bịa trước khi biết CPA tính ID bằng hash. Chúng không đại diện
// credential nào thật, nhưng vẫn khiến CÙNG một api-key hiện hai dòng trong mọi
// bảng và picker.
//
// Chỉ xoá hàng KHÔNG còn binding nào trỏ tới. Hàng còn binding được giữ lại (và
// đánh dấu stale ở lớp trên) để admin thấy mà gán lại — xoá nó đi sẽ làm binding
// trỏ vào hư không mà không ai biết.
// DeleteFileShapedNotIn xoá các hàng catalog dạng TÊN FILE mà lần quét auth-dir
// vừa rồi không còn thấy file tương ứng, và không ai xác nhận từ lúc quét
// (since) tới giờ.
//
// Vì sao cần: CPA ĐỔI TÊN file credential khi nó nạp lại — chèn 8 ký tự hex và
// hậu tố "-free", ví dụ "codex-a@b.com.json" thành
// "codex-ab9410db-a@b.com-free.json". ImportFromAuthDir chỉ có vế GHI THÊM, nên
// mỗi lần đổi tên là catalog phình thêm một hàng cho CÙNG một tài khoản.
// SyncHostAuths cố tình không dọn theo "vắng mặt trong host list" (host chỉ trả
// credential CÓ FILE, api-key trong config.yaml không xuất hiện ở đó) nên nó chỉ
// dọn dạng "config-*" thời trước. Kết quả: hàng dạng tên file không bao giờ được
// dọn.
//
// Đo trên DB thật 2026-09-03: 41 hàng catalog cho 26 credential thật — 15 hàng
// là tên file đã bị đổi hoặc đã xoá. 6 hàng trong đó là bản trùng của 6 tài
// khoản codex vẫn đang chạy dưới tên mới, nên panel đếm gấp đôi và picker hiện
// hai dòng cho cùng một tài khoản.
//
// An toàn dựa trên 3 điều kiện, thiếu một là không xoá:
//
//   - CHỈ id dạng tên file (không có ':'). Id dạng băm là của api-key khai trong
//     config.yaml, đã có DeleteSynthesizedNotIn lo, và luật "vắng mặt là chết"
//     KHÔNG đúng với chúng.
//   - last_seen < since: since là mốc TRƯỚC khi quét, nên mọi hàng do lần quét
//     này (hoặc host sync / scheduler.pick chạy song song) ghi vào đều mới hơn.
//     Hàng cũ hơn mốc đó là hàng không ai xác nhận.
//   - không binding nào trỏ tới. Hàng còn binding thì xoá là làm key route vào
//     chỗ trống; giữ lại để admin thấy mà gán lại.
//
// Không đụng tới settings upstream_tail.*: nhận diện của id dạng tên file nằm
// NGAY TRONG id (tên file chứa email), panel bóc ra được mà không cần hàng
// catalog — nên xoá hàng ở đây không làm log mù.
//
// keep RỖNG thì không xoá gì: quét thất bại hoặc thư mục trống không phải bằng
// chứng để dọn.
func (r *UpstreamAccountsRepo) DeleteFileShapedNotIn(keep map[string]bool, since int64) (int64, []string, error) {
	if len(keep) == 0 {
		return 0, nil, nil
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT id FROM upstream_accounts
		  WHERE id NOT LIKE '%:%'
		    AND last_seen < ?
		    AND id NOT IN (SELECT account_ref FROM key_account_bindings)`, since)
	if errQuery != nil {
		return 0, nil, fmt.Errorf("list file-shaped accounts: %w", errQuery)
	}
	stale := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan != nil {
			continue
		}
		if !keep[id] {
			stale = append(stale, id)
		}
	}
	_ = rows.Close()

	var removed int64
	for _, id := range stale {
		res, errDel := r.db.sql.Exec(`DELETE FROM upstream_accounts WHERE id = ?`, id)
		if errDel != nil {
			return removed, stale, fmt.Errorf("delete file-shaped account %s: %w", id, errDel)
		}
		if n, errRows := res.RowsAffected(); errRows == nil {
			removed += n
		}
	}
	return removed, stale, nil
}

func (r *UpstreamAccountsRepo) DeleteLegacyConfigRows() (int64, error) {
	res, errExec := r.db.sql.Exec(
		`DELETE FROM upstream_accounts
		  WHERE id LIKE 'config-%'
		    AND id NOT IN (SELECT account_ref FROM key_account_bindings)`)
	if errExec != nil {
		return 0, fmt.Errorf("delete legacy config accounts: %w", errExec)
	}
	n, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, nil
	}
	return n, nil
}

// DeleteSynthesizedNotIn xoá các credential SUY RA TỪ CONFIG mà lần import gần
// nhất không còn thấy: id của chúng là băm (kind, api-key, base-url), nên khi
// admin bỏ key khỏi config.yaml thì cái id đó không bao giờ phục vụ được nữa —
// giữ lại chỉ làm mọi chỗ đếm credential sai.
//
// Chỉ áp cho id dạng "<provider>:apikey:<hash>" và "openai-compatibility:*" —
// đúng những dạng do config sinh ra. Credential OAuth (id là tên file) và hàng
// do scheduler quan sát ở provider khác không bị đụng tới.
//
// keep RỖNG thì không xoá gì: import thất bại hoặc config trống không phải là
// bằng chứng để dọn.
func (r *UpstreamAccountsRepo) DeleteSynthesizedNotIn(keep map[string]bool) (int64, []string, error) {
	if len(keep) == 0 {
		return 0, nil, nil
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT id FROM upstream_accounts
		  WHERE id LIKE '%:apikey:%' OR id LIKE 'openai-compatibility:%'`)
	if errQuery != nil {
		return 0, nil, fmt.Errorf("list synthesized accounts: %w", errQuery)
	}
	stale := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan != nil {
			continue
		}
		if !keep[id] {
			stale = append(stale, id)
		}
	}
	_ = rows.Close()
	if len(stale) == 0 {
		return 0, nil, nil
	}
	var removed int64
	for _, id := range stale {
		res, errDel := r.db.sql.Exec(`DELETE FROM upstream_accounts WHERE id = ?`, id)
		if errDel != nil {
			return removed, stale, fmt.Errorf("delete stale account %s: %w", id, errDel)
		}
		if n, errRows := res.RowsAffected(); errRows == nil {
			removed += n
		}
		// Đuôi api-key CHỈ được xoá khi KHÔNG hàng log nào còn trỏ tới id này.
		//
		// Bản trước xoá vô điều kiện, với lý do "hàng log cũ vẫn tra ra một cái
		// đuôi không còn thuộc về ai". Lý do đó ngược: đuôi key là thứ DUY NHẤT
		// nhận diện credential trong log đã ghi — id là băm, admin không đối chiếu
		// được với gì cả. Xoá nó không làm log sạch hơn, nó làm log MÙ.
		//
		// Đo được 2026-09-03: 82 credential từng phục vụ, chỉ 25 còn tra ra được;
		// 31.122/42.581 lượt gọi đã ghi hiện "không đọc được nhận diện". Đường đi:
		// admin tắt provider trong config.yaml → import bỏ qua nó → id vắng trong
		// `seen` → tới đây xoá cả hàng lẫn đuôi. Journal ghi cú này nổ 58 lần trong
		// 30 ngày.
		//
		// Nay: credential không còn phục vụ thì hàng catalog vẫn xoá (nó thật sự
		// không route được nữa), nhưng đuôi ở lại chừng nào lịch sử còn nhắc tới
		// nó. Không hàng log nào nhắc thì mới xoá — lúc đó nó đúng là rác.
		var refs int
		_ = r.db.sql.QueryRow(`
			SELECT EXISTS (SELECT 1 FROM usage_records  WHERE upstream_account = ?)
			    OR EXISTS (SELECT 1 FROM request_logs   WHERE upstream_account = ?)
			    OR EXISTS (SELECT 1 FROM request_attempts WHERE upstream_account = ?)`,
			id, id, id).Scan(&refs)
		if refs == 0 {
			_, _ = r.db.sql.Exec(`DELETE FROM settings WHERE key = ?`, "upstream_tail."+id)
		}
	}
	return removed, stale, nil
}

// PruneStale removes scheduler-sourced rows not seen for ttlMillis, so a
// credential removed from CPA eventually disappears from the catalog. Config
// rows survive until the next config import re-asserts or drops them.
func (r *UpstreamAccountsRepo) PruneStale(ttlMillis int64) error {
	if ttlMillis <= 0 {
		return nil
	}
	if _, errExec := r.db.sql.Exec(
		`DELETE FROM upstream_accounts WHERE source = 'scheduler' AND last_seen < ?`,
		Now()-ttlMillis); errExec != nil {
		return fmt.Errorf("prune stale accounts: %w", errExec)
	}
	return nil
}
