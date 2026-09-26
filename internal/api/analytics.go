package api

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

// Khối Lượng dùng của trang Tổng quan trả lời bốn câu hỏi bằng MỘT lời gọi:
// lúc nào nhiều, nhóm nào tốn, hệ đang chạy nhịp nào, và hai mươi request vừa
// rồi ra sao. Tách thành bốn tuyến là mở đường cho bốn khoảng thời gian lệch
// nhau trên cùng một màn hình.
//
// Nguồn số là request_view — bề mặt đọc DUY NHẤT. Cộng từ bảng lượt gọi hay từ
// bảng request thô sẽ cho một con số thứ hai cho cùng một câu hỏi, đúng thứ bản
// viết lại này sinh ra để dẹp.

func usageAnalytics(a *App, c *Ctx) (any, error) {
	// Phần dựng số nằm ở internal/usage, dùng CHUNG với cổng người dùng: hai
	// màn hình phải cho cùng một con số cho cùng một câu hỏi. Ở đây chỉ còn
	// phần riêng của trang quản trị.
	out, errReport := usage.Report(a.DB, usage.Input{
		Range:    c.Str("range"),
		Group:    c.Str("group"),
		Metric:   c.Str("metric"),
		KeyID:    c.Str("key_id"),
		UserID:   c.Str("user_id"),
		Provider: c.Str("provider"),
		AuthID:   c.Str("upstream_account"),
		Model:    c.Str("model"),
	})
	if errReport != nil {
		if errors.Is(errReport, usage.ErrBadInput) {
			return nil, fmt.Errorf("%w: %s", errBadRequest, errReport.Error())
		}
		return nil, errReport
	}

	live, errLive := analyticsLive(a, store.Now())
	if errLive != nil {
		return nil, errLive
	}
	// Hai mươi request gần nhất trên TOÀN bảng, cùng hình dạng hàng với màn hình
	// Log. Dựng một hình dạng thứ hai ngay tại đây là cách bản trước làm, và nó
	// đẻ ra một cờ "đã thu" thứ ba, sai với 1.908 trên 1.926 request.
	recent, errRecent := queryLogRows(a, `ORDER BY v.started_at DESC LIMIT 20`, nil)
	if errRecent != nil {
		return nil, errRecent
	}
	out["live"] = live
	out["recent"] = recent
	return out, nil
}

// analyticsLive là nhịp hiện tại của hệ: hai mươi ô ba giây cho một phút vừa
// qua, các nhà cung cấp của năm phút gần nhất, số request đang chạy, và mốc gọi
// cuối cùng.
//
// "Đang chạy" ở lược đồ này là một câu đếm thẳng: request nào chưa có mốc chốt
// thì đang chạy. Bản trước phải dọn bảng giữ chỗ trước khi đếm vì hold của một
// request có thể bị request khác đóng hộ, và con số đếm được là hai bảy ba mươi
// trong khi hệ chỉ chạy một hai lượt. Cột finalized_at bỏ hẳn chuyện đó.
func analyticsLive(a *App, now int64) (map[string]any, error) {
	const slotMs = 3000
	slots := make([]int64, 20)
	rows, errQuery := a.DB.SQL().Query(`
		SELECT (? - started_at) / ? AS s, COUNT(1)
		  FROM requests WHERE started_at > ? GROUP BY s`, now, slotMs, now-usage.MinuteMs)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc nhịp một phút: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	var minuteTotal int64
	for rows.Next() {
		var slot, count int64
		if errScan := rows.Scan(&slot, &count); errScan != nil {
			return nil, fmt.Errorf("đọc ô nhịp: %w", errScan)
		}
		minuteTotal += count
		if slot >= 0 && int(slot) < len(slots) {
			// Ô 0 là mới nhất; đảo lại để mảng chạy từ cũ sang mới, cùng chiều
			// với trục thời gian của biểu đồ ngay dưới nó.
			slots[len(slots)-1-int(slot)] = count
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt ô nhịp: %w", errRows)
	}

	// Bảng "nhà cung cấp năm phút gần nhất" nhóm theo CREDENTIAL, không theo tên
	// nhà cung cấp: một nhà có hàng trăm credential và "claude đang lỗi" không
	// nói được credential nào hỏng.
	//
	// Tên, địa chỉ và nhà cung cấp đọc từ BẢN CHỤP TRÊN CHÍNH HÀNG LOG, ghi lúc
	// chọn credential. Danh mục chỉ là đường lùi khi bản chụp trống, và chỉ góp
	// thêm trạng thái hiện tại (đã tắt, đã gỡ, đang nghỉ) để màn hình nói được
	// "credential này vừa phục vụ nhưng giờ không còn". Một credential bị tắt
	// hay gỡ khỏi máy chủ vẫn phải thống kê được từ log đã ghi, không cần hỏi
	// lại máy chủ hay bất kỳ tệp nào.
	//
	// Request chưa tới credential nào (bị chặn ở cửa hạn mức, giá, IP...) không
	// vào bảng này: đó là lỗi của cửa plugin, không phải của nhà cung cấp nào.
	type providerLive struct {
		AuthID    string `json:"auth_id"`
		Provider  string `json:"provider"`
		Label     string `json:"auth_label"`
		BaseURL   string `json:"auth_base_url"`
		AuthState string `json:"auth_state"`
		Requests  int64  `json:"requests"`
		Failed    int64  `json:"failed"`
		Canceled  int64  `json:"canceled"`
		LastUsed  int64  `json:"last_used"`
	}
	provRows, errProv := a.DB.SQL().Query(`
		SELECT v.selected_auth_id,
			COALESCE(NULLIF(v.provider, ''), NULLIF(u.provider, ''), '(không rõ)'),
			COALESCE(NULLIF(v.auth_label, ''), u.label, ''),
			COALESCE(NULLIF(v.auth_base_url, ''), u.base_url, ''),
			COALESCE(u.status, ''), COALESCE(u.disabled, 0), COALESCE(u.unavailable, 0),
			COUNT(1),
			COALESCE(SUM(CASE WHEN v.outcome = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN v.outcome = 'canceled' THEN 1 ELSE 0 END), 0),
			MAX(v.started_at)
		  FROM request_view v
		  LEFT JOIN upstream_accounts u ON u.id = v.selected_auth_id
		 WHERE v.started_at > ? AND v.selected_auth_id <> ''
		 GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY 8 DESC`, now-5*usage.MinuteMs)
	if errProv != nil {
		return nil, fmt.Errorf("đọc nhà cung cấp gần nhất: %w", errProv)
	}
	defer func() { _ = provRows.Close() }()

	providers := make([]providerLive, 0, 8)
	for provRows.Next() {
		var p providerLive
		var last sql.NullInt64
		var status string
		var disabled, unavailable int
		if errScan := provRows.Scan(&p.AuthID, &p.Provider, &p.Label, &p.BaseURL,
			&status, &disabled, &unavailable,
			&p.Requests, &p.Failed, &p.Canceled, &last); errScan != nil {
			return nil, fmt.Errorf("đọc hàng nhà cung cấp: %w", errScan)
		}
		p.LastUsed = last.Int64
		p.AuthState = authState(status, disabled != 0, unavailable != 0)
		if p.Label == "" {
			p.Label = credentialTail(p.AuthID)
		}
		providers = append(providers, p)
	}
	if errRows := provRows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt nhà cung cấp: %w", errRows)
	}

	var inflight, lastRequest int64
	if err := a.DB.SQL().QueryRow(
		`SELECT COUNT(1) FROM requests WHERE finalized_at IS NULL`).Scan(&inflight); err != nil {
		return nil, fmt.Errorf("đếm request đang chạy: %w", err)
	}
	if err := a.DB.SQL().QueryRow(
		`SELECT COALESCE(MAX(started_at), 0) FROM requests`).Scan(&lastRequest); err != nil {
		return nil, fmt.Errorf("đọc mốc gọi cuối: %w", err)
	}

	return map[string]any{
		"now":          now,
		"slots":        slots,
		"slot_ms":      slotMs,
		"minute_total": minuteTotal,
		"providers":    providers,
		"inflight":     inflight,
		"last_request": lastRequest,
	}, nil
}

// authState gom trạng thái hiện tại của một credential thành một chữ cho màn
// hình: rỗng khi danh mục không còn biết nó (chỉ log biết), còn lại là
// gone | disabled | cooldown | ready | <trạng thái máy chủ khai>.
func authState(status string, disabled, unavailable bool) string {
	switch {
	case status == "":
		return ""
	case status == "gone":
		return "gone"
	case disabled:
		return "disabled"
	case unavailable:
		return "cooldown"
	case catalog.Ready(status, disabled, unavailable):
		return "ready"
	}
	return status
}
