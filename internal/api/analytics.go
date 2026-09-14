package api

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Khối Lượng dùng của trang Tổng quan trả lời bốn câu hỏi bằng MỘT lời gọi:
// lúc nào nhiều, nhóm nào tốn, hệ đang chạy nhịp nào, và hai mươi request vừa
// rồi ra sao. Tách thành bốn tuyến là mở đường cho bốn khoảng thời gian lệch
// nhau trên cùng một màn hình.
//
// Nguồn số là request_view — bề mặt đọc DUY NHẤT. Cộng từ bảng lượt gọi hay từ
// bảng request thô sẽ cho một con số thứ hai cho cùng một câu hỏi, đúng thứ bản
// viết lại này sinh ra để dẹp.

const minuteMs int64 = 60 * 1000

// analyticsRange là một khoảng xem được: tổng thời gian, và độ dài một cột.
type analyticsRange struct {
	Key     string
	Label   string
	Hours   int64
	BucketM int64
}

// analyticsRanges là tám mốc, theo đúng thứ tự hiện trên màn hình. Bản đồ không
// có thứ tự, và một danh sách khoảng đảo chỗ ở mỗi lần tải là thứ không ai đọc
// được.
var analyticsRanges = []analyticsRange{
	{"1h", "1 giờ", 1, 5},
	{"5h", "5 giờ", 5, 15},
	{"10h", "10 giờ", 10, 30},
	{"1d", "1 ngày", 24, 60},
	{"7d", "7 ngày", 24 * 7, 360},
	{"30d", "30 ngày", 24 * 30, 1440},
	{"60d", "60 ngày", 24 * 60, 1440},
	{"90d", "90 ngày", 24 * 90, 1440},
}

// defaultRangeIndex trỏ vào mốc một ngày: mốc mặc định khi không tự chọn được.
const defaultRangeIndex = 3

func rangeByKey(key string) (analyticsRange, bool) {
	for _, r := range analyticsRanges {
		if r.Key == key {
			return r, true
		}
	}
	return analyticsRanges[defaultRangeIndex], false
}

// analyticsGroups ánh xạ tên nhóm sang BIỂU THỨC trên request_view, kèm nhãn
// cột. Bảng tra này cũng chính là phép canh: chuỗi của người gọi không bao giờ
// đi thẳng vào câu lệnh SQL.
var analyticsGroups = map[string]struct {
	Expr  string
	Label string
}{
	"model":        {`COALESCE(NULLIF(model_resolved, ''), NULLIF(model_requested, ''), '(không rõ)')`, "Model"},
	"provider":     {`COALESCE(NULLIF(provider, ''), '(không rõ)')`, "Nhà cung cấp"},
	"provider_key": {`COALESCE(NULLIF(selected_auth_id, ''), '(không rõ)')`, "Key nhà cung cấp"},
	"user_key":     {`key_id`, "Key của user"},
	"user":         {`user_id`, "User"},
}

var analyticsGroupNames = []string{"model", "provider", "provider_key", "user_key", "user"}

// analyticsBucket là một cột của biểu đồ, mang CẢ BA đại lượng cùng lúc.
//
// Trả cả ba chứ không chỉ đại lượng đang chọn: người đọc đổi giữa Token,
// Request và Credit liên tục, và hỏi lại máy chủ ở mỗi lần đổi vừa chậm vừa mở
// đường cho hai lần hỏi rơi vào hai khoảng thời gian khác nhau.
type analyticsBucket struct {
	Start    int64 `json:"start"`
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	Credit   int64 `json:"credit"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Failed   int64 `json:"failed"`
}

// analyticsRow là một hàng của bảng xếp hạng nhóm.
type analyticsRow struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Sub      string `json:"sub"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
	InTok    int64  `json:"input_tokens"`
	OutTok   int64  `json:"output_tokens"`
	Credit   int64  `json:"credit"`
	Failed   int64  `json:"failed"`
	LastUsed int64  `json:"last_used"`
}

type analyticsTotals struct {
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Credit   int64 `json:"credit"`
	Failed   int64 `json:"failed"`
	Groups   int   `json:"groups"`
}

// maxAnalyticsRows chặn số hàng trả về. Một bảng hai trăm hàng không đọc được,
// và cả hai trăm hàng đó vẫn phải đi qua dây.
const maxAnalyticsRows = 200

func usageAnalytics(a *App, c *Ctx) (any, error) {
	rng, known := rangeByKey(c.Str("range"))
	rangeAuto := false
	if strings.TrimSpace(c.Str("range")) == "" {
		if picked, ok := autoRange(a); ok {
			rng = picked
			rangeAuto = picked.Key != analyticsRanges[defaultRangeIndex].Key
		}
	} else if !known {
		return nil, fmt.Errorf("%w: khoảng %q không có", errBadRequest, c.Str("range"))
	}

	groupName := c.Str("group")
	if groupName == "" {
		groupName = "model"
	}
	group, okGroup := analyticsGroups[groupName]
	if !okGroup {
		return nil, fmt.Errorf("%w: nhóm %q không có (%s)",
			errBadRequest, groupName, strings.Join(analyticsGroupNames, " | "))
	}

	metric := c.Str("metric")
	switch metric {
	case "", "token":
		metric = "token"
	case "request", "credit":
	default:
		return nil, fmt.Errorf("%w: đại lượng %q không có (token | request | credit)",
			errBadRequest, metric)
	}

	now := store.Now()
	from := now - rng.Hours*3600_000
	bucketMs := rng.BucketM * minuteMs

	// Bộ lọc thêm dùng chung cho CẢ cột lẫn bảng: hai bên lọc khác nhau thì tổng
	// của bảng không khớp tổng của biểu đồ ngay cạnh nó.
	where := []string{"started_at >= ?", "started_at <= ?"}
	args := []any{from, now}
	for _, f := range []struct{ param, column string }{
		{"key_id", "key_id"},
		{"user_id", "user_id"},
		{"provider", "provider"},
		{"upstream_account", "selected_auth_id"},
	} {
		if v := c.Str(f.param); v != "" {
			where = append(where, f.column+" = ?")
			args = append(args, v)
		}
	}
	if v := c.Str("model"); v != "" {
		where = append(where, "(model_resolved = ? OR model_requested = ?)")
		args = append(args, v, v)
	}
	cond := strings.Join(where, " AND ")

	buckets, errBuckets := analyticsBuckets(a, cond, args, from, bucketMs, rng)
	if errBuckets != nil {
		return nil, errBuckets
	}
	rows, totals, errRows := analyticsGroupRows(a, group.Expr, groupName, cond, args)
	if errRows != nil {
		return nil, errRows
	}
	live, errLive := analyticsLive(a, now)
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

	var allTime, latestAt int64
	if err := a.DB.SQL().QueryRow(
		`SELECT COUNT(1), COALESCE(MAX(started_at), 0) FROM requests`).
		Scan(&allTime, &latestAt); err != nil {
		return nil, fmt.Errorf("đếm toàn bộ request: %w", err)
	}

	rangeOpts := make([]map[string]any, 0, len(analyticsRanges))
	for _, r := range analyticsRanges {
		rangeOpts = append(rangeOpts, map[string]any{"key": r.Key, "label": r.Label})
	}

	return map[string]any{
		"range":       rng.Key,
		"range_label": rng.Label,
		"range_auto":  rangeAuto,
		"ranges":      rangeOpts,
		// all_time và latest_at để màn hình phân biệt được "chưa có request nào"
		// với "có request nhưng nằm ngoài khoảng đang xem" — hai tình huống cần
		// hai câu nói khác nhau.
		"all_time":    allTime,
		"latest_at":   latestAt,
		"metric":      metric,
		"group":       groupName,
		"group_label": group.Label,
		"from":        from,
		"to":          now,
		"bucket_ms":   bucketMs,
		"buckets":     buckets,
		"rows":        rows,
		"totals":      totals,
		"live":        live,
		"recent":      recent,
	}, nil
}

// autoRange chọn mốc hẹp nhất còn chứa dữ liệu, dùng khi chưa ai tự chọn mốc.
//
// Mở đúng mốc có dữ liệu thay vì mốc mặc định: một hệ mới cài, hoặc một hệ vừa
// đổi cơ sở dữ liệu, sẽ hiện biểu đồ trống trơn ở mốc một ngày và đọc như hỏng.
func autoRange(a *App) (analyticsRange, bool) {
	var latest int64
	if err := a.DB.SQL().QueryRow(
		`SELECT COALESCE(MAX(started_at), 0) FROM requests`).Scan(&latest); err != nil || latest <= 0 {
		return analyticsRanges[defaultRangeIndex], false
	}
	now := store.Now()
	for _, r := range analyticsRanges {
		if latest >= now-r.Hours*3600_000 {
			return r, true
		}
	}
	// Dữ liệu cũ hơn cả mốc rộng nhất: vẫn mở mốc rộng nhất để nhìn thấy được.
	return analyticsRanges[len(analyticsRanges)-1], true
}

func analyticsBuckets(a *App, cond string, args []any, from, bucketMs int64,
	rng analyticsRange) ([]analyticsBucket, error) {
	count := int(rng.Hours * 60 / rng.BucketM)
	if count <= 0 {
		count = 1
	}
	out := make([]analyticsBucket, count)
	for i := range out {
		out[i].Start = from + int64(i)*bucketMs
	}

	rows, errQuery := a.DB.SQL().Query(`
		SELECT (started_at - ?) / ? AS b,
			COUNT(1),
			COALESCE(SUM(settled_tokens), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(SUM(settled_input), 0),
			COALESCE(SUM(settled_output), 0),
			COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0)
		  FROM request_view WHERE `+cond+`
		 GROUP BY b`, append([]any{from, bucketMs}, args...)...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc cột biểu đồ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var b int64
		var v analyticsBucket
		if errScan := rows.Scan(&b, &v.Requests, &v.Tokens, &v.Credit,
			&v.InTok, &v.OutTok, &v.Failed); errScan != nil {
			return nil, fmt.Errorf("đọc hàng cột biểu đồ: %w", errScan)
		}
		// Câu lệnh đã chặn mốc ngoài khoảng, nhưng một hàng có mốc lạ sẽ làm
		// tràn mảng; bỏ qua hàng đó chứ không để cả tiến trình dừng.
		if b < 0 || int(b) >= count {
			continue
		}
		start := out[b].Start
		v.Start = start
		out[b] = v
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt cột biểu đồ: %w", errRows)
	}
	return out, nil
}

func analyticsGroupRows(a *App, expr, group, cond string, args []any) ([]analyticsRow, analyticsTotals, error) {
	var totals analyticsTotals
	rows, errQuery := a.DB.SQL().Query(`
		SELECT `+expr+` AS g,
			COUNT(1),
			COALESCE(SUM(settled_tokens), 0),
			COALESCE(SUM(settled_input), 0),
			COALESCE(SUM(settled_output), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
			MAX(started_at)
		  FROM request_view WHERE `+cond+`
		 GROUP BY g ORDER BY 2 DESC LIMIT `+fmt.Sprint(maxAnalyticsRows), args...)
	if errQuery != nil {
		return nil, totals, fmt.Errorf("đọc bảng xếp hạng: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]analyticsRow, 0, 32)
	for rows.Next() {
		var r analyticsRow
		var last sql.NullInt64
		if errScan := rows.Scan(&r.Key, &r.Requests, &r.Tokens, &r.InTok, &r.OutTok,
			&r.Credit, &r.Failed, &last); errScan != nil {
			return nil, totals, fmt.Errorf("đọc hàng xếp hạng: %w", errScan)
		}
		r.LastUsed = last.Int64
		r.Label, r.Sub = analyticsLabel(a, group, r.Key)
		out = append(out, r)
		totals.Requests += r.Requests
		totals.Tokens += r.Tokens
		totals.InTok += r.InTok
		totals.OutTok += r.OutTok
		totals.Credit += r.Credit
		totals.Failed += r.Failed
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, totals, fmt.Errorf("duyệt bảng xếp hạng: %w", errRows)
	}
	totals.Groups = len(out)
	return out, totals, nil
}

// analyticsLabel biến một mã thô thành tên người đọc được.
//
// Mã của key và mã credential của máy chủ đều là băm; không ai nhận ra một băm.
// Key hiện tên đã đặt kèm bốn số cuối (không bao giờ là chuỗi thật), user hiện
// tên đăng nhập, credential hiện nhãn kèm địa chỉ để phân biệt hai credential
// cùng một nhà cung cấp.
func analyticsLabel(a *App, group, key string) (string, string) {
	switch group {
	case "user_key":
		var last4, name, username string
		if err := a.DB.SQL().QueryRow(`
			SELECT COALESCE(k.last4, ''), COALESCE(k.name, ''), COALESCE(u.username, '')
			  FROM keys k LEFT JOIN users u ON u.id = k.user_id
			 WHERE k.id = ?`, key).Scan(&last4, &name, &username); err != nil {
			return shortID(key), "key đã xoá"
		}
		label := name
		if label == "" {
			label = shortID(key)
		}
		sub := username
		if last4 != "" {
			sub = strings.TrimSpace(sub + " · sk…" + last4)
		}
		return label, sub
	case "user":
		var username string
		if err := a.DB.SQL().QueryRow(
			`SELECT username FROM users WHERE id = ?`, key).Scan(&username); err != nil {
			return shortID(key), "tài khoản đã xoá"
		}
		return username, shortID(key)
	case "provider_key":
		var label, baseURL, provider string
		if err := a.DB.SQL().QueryRow(`
			SELECT COALESCE(label, ''), COALESCE(base_url, ''), COALESCE(provider, '')
			  FROM upstream_accounts WHERE id = ?`, key).Scan(&label, &baseURL, &provider); err != nil {
			return shortID(key), ""
		}
		if label == "" {
			label = shortID(key)
		}
		sub := provider
		if baseURL != "" {
			sub = strings.TrimSpace(sub + " · " + baseURL)
		}
		return label, sub
	}
	return key, ""
}

// shortID cắt một mã dài thành phần đủ để nhận ra mà không tràn ô.
func shortID(id string) string {
	if len(id) <= 14 {
		return id
	}
	return id[:6] + "…" + id[len(id)-4:]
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
		  FROM requests WHERE started_at > ? GROUP BY s`, now, slotMs, now-minuteMs)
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
			MAX(v.started_at)
		  FROM request_view v
		  LEFT JOIN upstream_accounts u ON u.id = v.selected_auth_id
		 WHERE v.started_at > ? AND v.selected_auth_id <> ''
		 GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY 8 DESC`, now-5*minuteMs)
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
			&p.Requests, &p.Failed, &last); errScan != nil {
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
