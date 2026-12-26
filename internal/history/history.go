// Package history giữ hạn của lịch sử lượt gọi.
//
// Quá hạn thì chi tiết từng lượt bị xoá, còn phần cộng dồn của nó ở lại trong ba
// bảng purged_*_totals. Cộng và xoá nằm trong CÙNG một giao dịch, nên mọi con số
// "từ trước tới nay" và mọi trần trọn đời không đổi qua một lượt dọn. Số dư ví và
// hạn mức đã dùng không đọc từ các bảng bị xoá.
package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const (
	// Setting là khoá cài đặt giữ số ngày.
	Setting = "history_retention_days"
	// DefaultDays bằng mốc dài nhất của màn thống kê (usage.ranges).
	DefaultDays = 90
	// MinDays bằng khoảng dài nhất mà trang người dùng và bản đồ nguồn model đọc
	// lại. Nó cũng chặn một lần gõ nhầm "9" xoá gần hết lịch sử.
	MinDays = 30
	MaxDays = 3650
)

const (
	hourMs = int64(3600_000)
	dayMs  = 24 * hourMs
)

// ErrBadDays báo hạn giữ nằm ngoài khoảng cho phép.
var ErrBadDays = errors.New("hạn giữ lịch sử phải là 0 (giữ mãi) hoặc từ 30 tới 3650 ngày")

// ParseDays đọc giá trị cài đặt: trống là mặc định, 0 là giữ mãi. Mọi giá trị khác
// ngoài khoảng là LỖI chứ không rơi về mặc định: đoán ở đây là xoá dữ liệu theo một
// con số không ai đặt.
func ParseDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultDays, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n != 0 && (n < MinDays || n > MaxDays) {
		return 0, ErrBadDays
	}
	return n, nil
}

// Cutoff trả mốc mà chi tiết cũ hơn nó được xoá; 0 là không xoá gì.
//
// Trần có cửa sổ cộng lại từ sổ chốt, nên cửa sổ dài hơn hạn giữ thì kéo hạn giữ dài
// theo. Cộng thêm một ngày vì cửa sổ tính theo lúc CHỐT còn mốc ở đây theo lúc bắt đầu.
func Cutoff(db *store.DB, now int64) (int64, error) {
	var raw string
	if err := db.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, Setting).
		Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("đọc hạn giữ lịch sử: %w", err)
	}
	days, err := ParseDays(raw)
	if err != nil || days == 0 {
		return 0, err
	}
	var window int64
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(MAX(h), 0) FROM (
			SELECT MAX(window_hours) AS h FROM source_caps
			UNION ALL SELECT MAX(cap_window_hours) FROM package_credentials
			UNION ALL SELECT MAX(cap_window_hours) FROM key_account_bindings WHERE cap_kind = 'manual')`).
		Scan(&window); err != nil {
		return 0, fmt.Errorf("đọc cửa sổ dài nhất của các trần: %w", err)
	}
	keep := int64(days) * dayMs
	if window > 0 {
		keep = max(keep, window*hourMs+dayMs)
	}
	return now - keep, nil
}

// Report đếm số hàng một lượt dọn đã xoá.
type Report struct{ Requests, Attempts, Ledger int64 }

// Cỡ một mẻ. SQLite chỉ cho một người ghi, nên trong lúc một mẻ chạy thì request của
// khách phải chờ: mẻ nhỏ và có nghỉ giữa hai mẻ.
const (
	requestBatch = 50
	attemptBatch = 500
)

// Sweep xoá mọi chi tiết quá hạn, từng mẻ một. rest chạy giữa hai mẻ và trả false khi
// phải dừng.
//
// Request xoá trước, sổ hạn mức của chúng sau: dòng chốt còn mà dòng sổ đã mất thì đọc
// thành một lượt chưa trừ gói.
func Sweep(ctx context.Context, db *store.DB, now int64, rest func(context.Context) bool) (Report, error) {
	var r Report
	cutoff, err := Cutoff(db, now)
	if err != nil || cutoff <= 0 {
		return r, err
	}
	for _, step := range []struct {
		count *int64
		purge func(*store.DB, int64) (int64, error)
	}{
		{&r.Requests, purgeRequests},
		{&r.Ledger, plans.FoldLedger},
		{&r.Attempts, purgeOrphanAttempts},
	} {
		for {
			n, err := step.purge(db, cutoff)
			if err != nil {
				return r, err
			}
			if n == 0 {
				break
			}
			*step.count += n
			if !rest(ctx) {
				return r, nil
			}
		}
	}
	return r, nil
}

// inBatch lọc theo mẻ, truyền bằng một mảng JSON.
const inBatch = ` IN (SELECT value FROM json_each(?))`

// purgeRequests cộng dồn rồi xoá một mẻ request cũ nhất. Dòng chốt, phần giữ chỗ và bản
// chụp nội dung đi theo hàng requests bằng khoá ngoại; lượt gọi thì không, nên xoá riêng.
//
// Bỏ qua request còn chạy hoặc còn phần giữ chỗ mở: việc đóng chúng là của hàm chốt.
func purgeRequests(db *store.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.Tx(func(tx *sql.Tx) error {
		var ids string
		if err := tx.QueryRow(`
			SELECT COUNT(*), json_group_array(request_id) FROM (
				SELECT r.request_id FROM requests r
				 WHERE r.started_at < ? AND r.finalized_at IS NOT NULL
				   AND NOT EXISTS (SELECT 1 FROM holds h
				                    WHERE h.request_id = r.request_id AND h.status = 'open')
				 ORDER BY r.started_at LIMIT ?)`, cutoff, requestBatch).Scan(&n, &ids); err != nil {
			return fmt.Errorf("tìm request quá hạn: %w", err)
		}
		if n == 0 {
			return nil
		}
		for _, sqlText := range []string{foldRequests, foldSettlements, foldAttempts + `request_id` + inBatch + foldAttemptsEnd,
			`DELETE FROM attempts WHERE request_id` + inBatch,
			`DELETE FROM requests WHERE request_id` + inBatch} {
			if _, err := tx.Exec(sqlText, ids); err != nil {
				return fmt.Errorf("xoá request quá hạn: %w", err)
			}
		}
		return nil
	})
	return n, err
}

// purgeOrphanAttempts xoá một mẻ lượt gọi không thuộc request nào.
func purgeOrphanAttempts(db *store.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.Tx(func(tx *sql.Tx) error {
		var ids string
		if err := tx.QueryRow(`
			SELECT COUNT(*), json_group_array(id) FROM (
				SELECT id FROM attempts WHERE request_id IS NULL AND received_at < ?
				 ORDER BY received_at LIMIT ?)`, cutoff, attemptBatch).Scan(&n, &ids); err != nil {
			return fmt.Errorf("tìm lượt gọi quá hạn: %w", err)
		}
		if n == 0 {
			return nil
		}
		for _, sqlText := range []string{foldAttempts + `id` + inBatch + foldAttemptsEnd,
			`DELETE FROM attempts WHERE id` + inBatch} {
			if _, err := tx.Exec(sqlText, ids); err != nil {
				return fmt.Errorf("xoá lượt gọi quá hạn: %w", err)
			}
		}
		return nil
	})
	return n, err
}

// Ba câu cộng dồn. Mỗi cột cộng đúng biểu thức mà màn hình đọc trên bảng gốc.
const (
	foldRequests = `
		INSERT INTO purged_request_totals (key_id, user_id, requests, ok, failed, canceled,
			served, charged, cache_asked, tokens, cached_tokens, cost_micro, first_at, last_at)
		SELECT key_id, user_id, COUNT(*), SUM(outcome = 'ok'), SUM(outcome = 'failed'), SUM(outcome = 'canceled'),
			SUM(total_tokens > 0), SUM(charged_micro > 0), SUM(has_cache_control = 1),
			SUM(total_tokens), SUM(cache_read + cache_write), SUM(cost_micro), MIN(started_at), MAX(started_at)
		  FROM request_view WHERE request_id` + inBatch + `
		 GROUP BY key_id, user_id
		ON CONFLICT(key_id, user_id) DO UPDATE SET
			requests = requests + excluded.requests, ok = ok + excluded.ok,
			failed = failed + excluded.failed, canceled = canceled + excluded.canceled,
			served = served + excluded.served, charged = charged + excluded.charged,
			cache_asked = cache_asked + excluded.cache_asked, tokens = tokens + excluded.tokens,
			cached_tokens = cached_tokens + excluded.cached_tokens, cost_micro = cost_micro + excluded.cost_micro,
			first_at = MIN(first_at, excluded.first_at), last_at = MAX(last_at, excluded.last_at)`

	foldSettlements = `
		INSERT INTO purged_settlement_totals (key_id, user_id, group_id, auth_id, provider, model, uncovered_reason,
			lines, unmeasured_lines, uncached_input, output, cache_read, cache_write, reasoning, unclassified,
			total_tokens, cost_micro, billed_tokens, billed_requests, charged_wallet_micro, charged_quota_micro_equiv,
			uncovered_micro, uncovered_lines, uncovered_last_at, free_lines, free_tokens)
		SELECT key_id, user_id, group_id, auth_id, provider, model,
			CASE WHEN uncovered_micro > 0 THEN uncovered_reason ELSE '' END AS ly_do,
			COUNT(*), SUM(total_tokens = 0), SUM(uncached_input), SUM(output), SUM(cache_read), SUM(cache_write),
			SUM(reasoning), SUM(unclassified), SUM(total_tokens), SUM(cost_micro), SUM(billed_tokens), SUM(billed_requests),
			SUM(charged_wallet_micro), SUM(charged_quota_micro_equiv),
			SUM(uncovered_micro), SUM(uncovered_micro > 0), MAX(CASE WHEN uncovered_micro > 0 THEN settled_at ELSE 0 END),
			SUM(` + isFree + `), SUM(CASE WHEN ` + isFree + ` THEN total_tokens ELSE 0 END)
		  FROM settlements WHERE request_id` + inBatch + `
		 GROUP BY key_id, user_id, group_id, auth_id, provider, model, ly_do
		ON CONFLICT(key_id, user_id, group_id, auth_id, provider, model, uncovered_reason) DO UPDATE SET
			lines = lines + excluded.lines, unmeasured_lines = unmeasured_lines + excluded.unmeasured_lines,
			uncached_input = uncached_input + excluded.uncached_input, output = output + excluded.output,
			cache_read = cache_read + excluded.cache_read, cache_write = cache_write + excluded.cache_write,
			reasoning = reasoning + excluded.reasoning, unclassified = unclassified + excluded.unclassified,
			total_tokens = total_tokens + excluded.total_tokens, cost_micro = cost_micro + excluded.cost_micro,
			billed_tokens = billed_tokens + excluded.billed_tokens, billed_requests = billed_requests + excluded.billed_requests,
			charged_wallet_micro = charged_wallet_micro + excluded.charged_wallet_micro,
			charged_quota_micro_equiv = charged_quota_micro_equiv + excluded.charged_quota_micro_equiv,
			uncovered_micro = uncovered_micro + excluded.uncovered_micro, uncovered_lines = uncovered_lines + excluded.uncovered_lines,
			uncovered_last_at = MAX(uncovered_last_at, excluded.uncovered_last_at),
			free_lines = free_lines + excluded.free_lines, free_tokens = free_tokens + excluded.free_tokens`

	// isFree là dòng phục vụ không công vì model chưa có giá, đúng dấu hiệu mà
	// pricing.freeServed đọc.
	isFree = `(rate_json LIKE '%"origin":"` + pricing.OriginUnpricedFree + `"%')`

	foldAttempts = `
		INSERT INTO purged_attempt_totals (auth_id, ok, failed)
		SELECT auth_id, SUM(failed = 0), SUM(failed = 1) FROM attempts WHERE auth_id <> '' AND `
	foldAttemptsEnd = ` GROUP BY auth_id
		ON CONFLICT(auth_id) DO UPDATE SET ok = ok + excluded.ok, failed = failed + excluded.failed`
)
