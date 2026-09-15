package quota

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TargetsForCaps liệt kê credential mà người vận hành THẬT SỰ đã đặt trần theo
// phần trăm hạn mức.
//
// Cửa lọc này là lý do vòng làm mới không tốn gì khi không ai dùng. Ba mươi
// chín credential kiro nhân một lời gọi mỗi vòng là ba mươi chín lời gọi mà
// không ai đang cần; hỏi bảng ràng buộc trước thì con số ấy là không.
//
// DISTINCT vì nhiều key có thể trần cùng một credential, và ta chỉ cần dò nó
// một lần.
func TargetsForCaps(db *store.DB) ([]Target, error) {
	if db == nil {
		return nil, fmt.Errorf("thiếu cơ sở dữ liệu")
	}
	rows, errQuery := db.SQL().Query(`
		SELECT DISTINCT b.account_ref,
		       COALESCE(a.auth_index, ''), COALESCE(a.provider, ''), COALESCE(a.base_url, '')
		  FROM key_account_bindings b
		  LEFT JOIN upstream_accounts a ON a.id = b.account_ref
		 WHERE b.cap_kind = 'quota_percent' AND b.enabled = 1
		 ORDER BY b.account_ref`)
	if errQuery != nil {
		return nil, fmt.Errorf("liệt kê credential có trần phần trăm hạn mức: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Target, 0, 8)
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.AuthID, &t.AuthIndex, &t.Provider, &t.BaseURL); err != nil {
			return nil, fmt.Errorf("đọc hàng ràng buộc: %w", err)
		}
		if strings.TrimSpace(t.AuthID) == "" {
			continue
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt hàng ràng buộc: %w", err)
	}
	return out, nil
}

// TargetFor dựng một mục tiêu cho MỘT credential, để dò ngay lúc người vận
// hành vừa thêm nó vào hoặc vừa bấm làm mới.
func TargetFor(db *store.DB, authID string) (Target, error) {
	var t Target
	if db == nil || strings.TrimSpace(authID) == "" {
		return t, fmt.Errorf("thiếu cơ sở dữ liệu hoặc định danh credential")
	}
	err := db.SQL().QueryRow(`
		SELECT id, COALESCE(auth_index, ''), COALESCE(provider, ''), COALESCE(base_url, '')
		  FROM upstream_accounts WHERE id = ?`, authID).
		Scan(&t.AuthID, &t.AuthIndex, &t.Provider, &t.BaseURL)
	if err != nil {
		return Target{}, fmt.Errorf("đọc credential %s: %w", authID, err)
	}
	return t, nil
}
