package api

import (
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
	in := usage.Input{
		Range:    c.Str("range"),
		Group:    c.Str("group"),
		Metric:   c.Str("metric"),
		TZ:       c.Str("tz"),
		KeyID:    c.Str("key_id"),
		UserID:   c.Str("user_id"),
		Provider: c.Str("provider"),
		AuthID:   c.Str("upstream_account"),
		Model:    c.Str("model"),
	}
	out, errReport := usage.Report(a.DB, in)
	if errReport != nil {
		if errors.Is(errReport, usage.ErrBadInput) {
			return nil, fmt.Errorf("%w: %s", errBadRequest, errReport.Error())
		}
		return nil, errReport
	}

	// Bảng nhà cung cấp hỏi ĐÚNG tập request của bảng chung: cùng khoảng, cùng
	// bộ lọc, và cùng mốc from, to mà Report đã dùng. Tự lấy lại đồng hồ ở đây
	// là lệch vài mili giây, đủ để một request rơi vào bảng này mà không vào
	// bảng kia.
	from, okFrom := out["from"].(int64)
	to, okTo := out["to"].(int64)
	if !okFrom || !okTo {
		return nil, errors.New("khối thống kê thiếu mốc from, to")
	}
	cond, args := usage.Where(in, from, to)
	providers, errProv := analyticsProviders(a, cond, args)
	if errProv != nil {
		return nil, errProv
	}

	live, errLive := analyticsLive(a, store.Now(), in.KeyID, in.UserID)
	if errLive != nil {
		return nil, errLive
	}
	recent, errRecent := recentRows(a)
	if errRecent != nil {
		return nil, errRecent
	}
	out["providers"] = providers
	out["live"] = live
	out["recent"] = recent
	return out, nil
}

// recentRows là hai mươi request gần nhất trên TOÀN bảng, cùng hình dạng hàng
// với màn hình Log. Dựng một hình dạng thứ hai ngay tại đây là cách bản trước
// làm, và nó đẻ ra một cờ "đã thu" thứ ba, sai với 1.908 trên 1.926 request.
func recentRows(a *App) ([]logRow, error) {
	return queryLogRows(a, `ORDER BY v.started_at DESC LIMIT 20`, nil)
}

// usageLive là phần NHỊP của trang Tổng quan: số request một phút qua, số đang
// chạy, mốc gọi cuối, và (khi xin recent=1) hai mươi request gần nhất.
//
// Tách khỏi usageAnalytics vì nhịp chạy ba giây một lần. Bản trước hỏi lại
// TOÀN BỘ khối thống kê ở mỗi nhịp: đo trên bản sao dữ liệu ngày 2026-11-13,
// khối ấy tốn khoảng 2,9 giây (thống kê 1,4, bảng nhà cung cấp 0,7, hai mươi
// hàng gần nhất 0,7) trong khi phần nhịp chỉ tốn 0,2 mili giây. Trang tự quyết
// khi nào cần hai mươi hàng, xem uaTickLive.
func usageLive(a *App, c *Ctx) (any, error) {
	live, errLive := analyticsLive(a, store.Now(), "", "")
	if errLive != nil {
		return nil, errLive
	}
	out := map[string]any{"live": live}
	if c.Bool("recent") {
		recent, errRecent := recentRows(a)
		if errRecent != nil {
			return nil, errRecent
		}
		out["recent"] = recent
	}
	return out, nil
}

// credentialUsageRow là một hàng của bảng nhà cung cấp trên trang Tổng quan.
type credentialUsageRow struct {
	AuthID    string `json:"auth_id"`
	Provider  string `json:"provider"`
	Label     string `json:"auth_label"`
	BaseURL   string `json:"auth_base_url"`
	AuthState string `json:"auth_state"`
	Requests  int64  `json:"requests"`
	Tokens    int64  `json:"tokens"`
	Credit    int64  `json:"credit"`
	Failed    int64  `json:"failed"`
	Canceled  int64  `json:"canceled"`
	LastUsed  int64  `json:"last_used"`
}

// analyticsProviders dựng bảng nhà cung cấp trên đúng bộ lọc của bảng chung.
//
// Bảng nhóm theo CREDENTIAL, không theo tên nhà cung cấp: một nhà có hàng trăm
// credential và "claude đang lỗi" không nói được credential nào hỏng. Token và
// credit cộng từ cùng hai cột với bảng chung (settled_tokens, cost_micro), nên
// một credential ở đây cho đúng số của nó ở bảng chung khi nhóm theo
// Credential.
//
// Tên, địa chỉ và nhà cung cấp đọc từ BẢN CHỤP TRÊN CHÍNH HÀNG LOG, ghi lúc
// chọn credential; danh mục chỉ là đường lùi khi bản chụp trống, và chỉ góp
// thêm trạng thái hiện tại (đã tắt, đã gỡ, đang nghỉ). Một credential bị tắt
// hay gỡ khỏi máy chủ vẫn phải thống kê được từ log đã ghi.
//
// Nhóm theo MỖI mã credential. Bản chụp tên có thể đổi trong một khoảng dài
// (credential được đặt lại nhãn), và nhóm theo cả nhãn như bản "5 phút" cũ sẽ
// tách một credential thành hai hàng. Cột trần provider, auth_label,
// auth_base_url lấy từ hàng có started_at lớn nhất: SQLite bảo đảm điều đó khi
// câu hỏi gộp có đúng MỘT hàm max().
//
// Request chưa tới credential nào (bị chặn ở cửa hạn mức, giá, IP...) không
// vào bảng này: đó là lỗi của cửa plugin, không phải của nhà cung cấp nào.
func analyticsProviders(a *App, cond string, args []any) ([]credentialUsageRow, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT g.auth_id,
			COALESCE(NULLIF(g.provider, ''), NULLIF(u.provider, ''), '(không rõ)'),
			COALESCE(NULLIF(g.label, ''), u.label, ''),
			COALESCE(NULLIF(g.base_url, ''), u.base_url, ''),
			COALESCE(u.status, ''), COALESCE(u.disabled, 0), COALESCE(u.unavailable, 0),
			g.requests, g.tokens, g.credit, g.failed, g.canceled, g.last_used
		  FROM (
			SELECT selected_auth_id AS auth_id, provider, auth_label AS label,
				auth_base_url AS base_url, MAX(started_at) AS last_used,
				COUNT(1) AS requests,
				COALESCE(SUM(settled_tokens), 0) AS tokens,
				COALESCE(SUM(cost_micro), 0) AS credit,
				COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0) AS failed,
				COALESCE(SUM(CASE WHEN outcome = 'canceled' THEN 1 ELSE 0 END), 0) AS canceled
			  FROM request_view
			 WHERE `+cond+` AND selected_auth_id <> ''
			 GROUP BY selected_auth_id
		  ) g
		  LEFT JOIN upstream_accounts u ON u.id = g.auth_id
		 ORDER BY g.requests DESC`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc bảng nhà cung cấp: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]credentialUsageRow, 0, 16)
	for rows.Next() {
		var p credentialUsageRow
		var status string
		var disabled, unavailable int
		if errScan := rows.Scan(&p.AuthID, &p.Provider, &p.Label, &p.BaseURL,
			&status, &disabled, &unavailable,
			&p.Requests, &p.Tokens, &p.Credit, &p.Failed, &p.Canceled, &p.LastUsed); errScan != nil {
			return nil, fmt.Errorf("đọc hàng nhà cung cấp: %w", errScan)
		}
		p.AuthState = authState(status, disabled != 0, unavailable != 0)
		out = append(out, p)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt bảng nhà cung cấp: %w", errRows)
	}
	return out, nil
}

// analyticsLive là nhịp hiện tại của hệ: hai mươi ô ba giây cho một phút vừa
// qua, số request đang chạy, và mốc gọi cuối cùng.
//
// "Đang chạy" ở lược đồ này là một câu đếm thẳng: request nào chưa có mốc chốt
// thì đang chạy. Bản trước phải dọn bảng giữ chỗ trước khi đếm vì hold của một
// request có thể bị request khác đóng hộ, và con số đếm được là hai bảy ba mươi
// trong khi hệ chỉ chạy một hai lượt. Cột finalized_at bỏ hẳn chuyện đó.
//
// keyID, userID rỗng là toàn hệ. Trang một key hay một user hỏi kèm mã của nó:
// bản trước bỏ qua bộ lọc, nên dải "Đang chạy" dưới chữ "Chỉ key này" đếm
// request của mọi key.
func analyticsLive(a *App, now int64, keyID, userID string) (map[string]any, error) {
	const slotMs = 3000
	loc, locArgs := "1 = 1", []any{}
	if keyID != "" {
		loc += " AND key_id = ?"
		locArgs = append(locArgs, keyID)
	}
	if userID != "" {
		loc += " AND user_id = ?"
		locArgs = append(locArgs, userID)
	}
	slots := make([]int64, 20)
	rows, errQuery := a.DB.SQL().Query(`
		SELECT (? - started_at) / ? AS s, COUNT(1)
		  FROM requests WHERE started_at > ? AND `+loc+` GROUP BY s`,
		append([]any{now, slotMs, now - usage.MinuteMs}, locArgs...)...)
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

	var inflight, lastRequest int64
	if err := a.DB.SQL().QueryRow(
		`SELECT COUNT(1) FROM requests WHERE finalized_at IS NULL AND `+loc, locArgs...).Scan(&inflight); err != nil {
		return nil, fmt.Errorf("đếm request đang chạy: %w", err)
	}
	if err := a.DB.SQL().QueryRow(
		`SELECT COALESCE(MAX(t), 0) FROM (SELECT MAX(started_at) AS t FROM requests WHERE `+loc+`
			UNION ALL SELECT MAX(last_at) FROM purged_request_totals WHERE `+loc+`)`,
		append(locArgs, locArgs...)...).Scan(&lastRequest); err != nil {
		return nil, fmt.Errorf("đọc mốc gọi cuối: %w", err)
	}

	return map[string]any{
		"now":          now,
		"slots":        slots,
		"slot_ms":      slotMs,
		"minute_total": minuteTotal,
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
