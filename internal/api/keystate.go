package api

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// keysState phục vụ trang của MỘT key bằng một lời gọi: key, hạn mức, ràng
// buộc credential, năm mươi request gần nhất, lịch sử hạn mức, sổ thao tác và
// chủ key. Trang key là màn hình mở nhiều nhất khi có sự cố, và bảy lời gọi
// rời cho một màn hình là bảy chỗ để nó vỡ từng phần mà không ai thấy.
func keysState(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	key, errRead := keys.ByID(a.DB, id)
	if errRead != nil {
		return nil, errRead
	}
	row, errRow := rowWithPlans(a, key, store.Now())
	if errRow != nil {
		return nil, errRow
	}
	bindings, errBindings := scheduler.ListBindings(a.DB, id)
	if errBindings != nil {
		return nil, errBindings
	}
	logs, errLogs := queryLogRows(a, " WHERE v.key_id = ? ORDER BY v.started_at DESC LIMIT 50", []any{id})
	if errLogs != nil {
		return nil, errLogs
	}
	history, errHistory := keyQuotaHistory(a, id)
	if errHistory != nil {
		return nil, errHistory
	}
	audit, errAudit := keyAudit(a, id)
	if errAudit != nil {
		return nil, errAudit
	}

	var username string
	var balance int64
	_ = a.DB.SQL().QueryRow(`SELECT username, balance FROM users WHERE id = ?`, key.UserID).Scan(&username, &balance)

	return map[string]any{
		"id": key.ID, "user_id": key.UserID, "prefix": key.Prefix, "last4": key.Last4,
		"masked": key.Masked(), "name": key.Name, "status": key.Status,
		"expires_at": key.ExpiresAt, "overflow_to_wallet": key.OverflowToWallet,
		"allowed_models": key.AllowedModels, "allowed_providers": key.AllowedProviders,
		"ip_allowlist": key.IPAllowlist, "rpm": key.RPM, "log_mode": key.LogMode,
		"created_at": key.CreatedAt, "updated_at": key.UpdatedAt, "last_used_at": key.LastUsedAt,
		"plans": row.Plans, "serving_plan": row.ServingPlan, "state": row.State, "state_tone": row.StateTone,
		"binding_mode": key.BindingMode, "binding_strategy": key.BindingStrategy,
		"bindings": bindingViews(a, id, bindings), "logs": logs,
		"quota_history": history, "audit": audit, "history_limit": keyHistoryLimit,
		"user":     map[string]any{"id": key.UserID, "username": username, "balance": balance},
		"username": username, "balance": balance,
	}, nil
}

// keyHistoryLimit là số dòng mới nhất của mỗi sổ trên trang một key. Nó đi kèm câu
// trả lời để trang nói ra được khi danh sách bị cắt.
const keyHistoryLimit = 100

type quotaHistoryRow struct {
	ID           int64  `json:"id"`
	KeyPackageID string `json:"key_package_id"`
	RequestID    string `json:"request_id"`
	Action       string `json:"action"`
	Delta        int64  `json:"delta"`
	UsedAfter    int64  `json:"used_after"`
	Actor        string `json:"actor"`
	CreatedAt    int64  `json:"created_at"`
}

// keyQuotaHistory đọc sổ hạn mức của một key, bỏ qua dòng giữ chỗ và hoàn giữ
// chỗ của từng request: chúng là nhịp của mỗi lượt gọi, không phải một thay
// đổi hạn mức, và hai trăm dòng như thế chôn mất năm dòng người vận hành cần.
func keyQuotaHistory(a *App, keyID string) ([]quotaHistoryRow, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, key_package_id, request_id, action, delta, used_after, actor, created_at
		  FROM quota_ledger
		 WHERE key_id = ? AND action NOT IN ('hold', 'release')
		 ORDER BY created_at DESC, id DESC LIMIT ?`, keyID, keyHistoryLimit)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc sổ hạn mức: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]quotaHistoryRow, 0, 16)
	for rows.Next() {
		var r quotaHistoryRow
		if err := rows.Scan(&r.ID, &r.KeyPackageID, &r.RequestID, &r.Action, &r.Delta, &r.UsedAfter, &r.Actor, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("đọc hàng sổ hạn mức: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type keyAuditRow struct {
	ID        int64  `json:"id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"created_at"`
	// RequestedAt trùng CreatedAt: tên mà màn hình cũ đọc, giữ để không vẽ
	// thêm một cột trống.
	RequestedAt int64 `json:"requested_at"`
}

func keyAudit(a *App, keyID string) ([]keyAuditRow, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, actor, action, detail, ip, created_at
		  FROM audit_log WHERE key_id = ?
		 ORDER BY created_at DESC, id DESC LIMIT ?`, keyID, keyHistoryLimit)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc sổ thao tác của key: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]keyAuditRow, 0, 16)
	for rows.Next() {
		var r keyAuditRow
		if err := rows.Scan(&r.ID, &r.Actor, &r.Action, &r.Detail, &r.IP, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("đọc hàng sổ thao tác: %w", err)
		}
		r.RequestedAt = r.CreatedAt
		out = append(out, r)
	}
	return out, rows.Err()
}
