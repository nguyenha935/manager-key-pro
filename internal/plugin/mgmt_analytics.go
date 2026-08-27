package plugin

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Analytics: mọi loại quota đã dùng, theo khoảng thời gian, theo chiều nhóm.
//
// Đây là nguồn duy nhất cho khối "Lượng dùng" ở trang tổng quan. Ba đại lượng
// (token / request / credit) được tính TRONG CÙNG một lần quét, vì admin đổi
// đại lượng liên tục và không có lý do gì bắt DB quét lại ba lần.
//
// Chỉ đọc usage_records — bảng ghi thật sau khi CPA trả kết quả — nên số ở đây
// khớp với số tiền đã trừ, không phải ước lượng lúc giữ chỗ.

// analyticsRange mô tả một khoảng thời gian chọn được trên UI.
type analyticsRange struct {
	Key     string // 1h, 5h, 10h, 1d, 7d, 30d, 60d, 90d
	Label   string
	Hours   int64
	BucketM int64 // độ rộng một cột, phút
}

// analyticsRanges là đúng tám mốc Cậu yêu cầu, theo thứ tự hiện trên UI.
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

func rangeByKey(key string) analyticsRange {
	for _, r := range analyticsRanges {
		if r.Key == key {
			return r
		}
	}
	return analyticsRanges[3] // 1d
}

// groupExpr trả về (biểu thức SQL nhóm, nhãn cột). Chiều nhóm là whitelist:
// chuỗi từ query không bao giờ được ghép thẳng vào SQL.
func groupExpr(group string) (string, string, bool) {
	switch group {
	case "model":
		return `COALESCE(NULLIF(u.model,''), NULLIF(u.requested_name,''), '(không rõ)')`, "Model", true
	case "provider":
		return `COALESCE(NULLIF(u.provider,''), '(không rõ)')`, "Nhà cung cấp", true
	case "provider_key":
		// Key/OAuth của nhà cung cấp: đúng auth CPA đã chọn để gọi.
		return `COALESCE(NULLIF(u.upstream_account,''), '(không rõ)')`, "Key nhà cung cấp", true
	case "user_key":
		return `u.key_id`, "Key của user", true
	case "user":
		return `u.user_id`, "User", true
	default:
		return "", "", false
	}
}

// autoRange chọn mốc hẹp nhất còn chứa usage, dùng khi admin chưa tự chọn mốc.
// Trả về ok=false khi bảng rỗng hoàn toàn.
func autoRange(now int64) (analyticsRange, bool) {
	var latest int64
	if errRow := app.db.SQL().QueryRow(
		`SELECT COALESCE(MAX(created_at), 0) FROM usage_records`).Scan(&latest); errRow != nil {
		return analyticsRanges[3], false
	}
	if latest <= 0 {
		return analyticsRanges[3], false
	}
	for _, r := range analyticsRanges {
		if latest >= now-r.Hours*3600_000 {
			return r, true
		}
	}
	// Dữ liệu cũ hơn cả mốc rộng nhất: vẫn mở mốc rộng nhất để thấy được.
	return analyticsRanges[len(analyticsRanges)-1], true
}

// mgmtUsageAnalytics phục vụ GET /usage/analytics.
func mgmtUsageAnalytics(req managementRequest) ([]byte, error) {
	rangeKey := queryVal(req, "range")
	rng := rangeByKey(rangeKey)
	rangeAuto := false
	if strings.TrimSpace(rangeKey) == "" {
		if picked, ok := autoRange(store.Now()); ok {
			rng = picked
			rangeAuto = picked.Key != analyticsRanges[3].Key
		}
	}
	group := queryVal(req, "group")
	if group == "" {
		group = "model"
	}
	expr, groupLabel, okGroup := groupExpr(group)
	if !okGroup {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "group phải là model | provider | provider_key | user_key | user",
		})
	}
	metric := queryVal(req, "metric")
	switch metric {
	case "", "token":
		metric = "token"
	case "request", "credit":
	default:
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "metric phải là token | request | credit",
		})
	}

	now := store.Now()
	from := now - rng.Hours*3600_000
	bucketMs := rng.BucketM * 60_000

	// Lọc thêm: một key, một user, một provider — cùng bộ lọc cho cả cột và bảng.
	where := []string{"u.created_at >= ?", "u.created_at <= ?"}
	args := []any{from, now}
	if v := queryVal(req, "key_id"); v != "" {
		where = append(where, "u.key_id = ?")
		args = append(args, v)
	}
	if v := queryVal(req, "user_id"); v != "" {
		where = append(where, "u.user_id = ?")
		args = append(args, v)
	}
	if v := queryVal(req, "provider"); v != "" {
		where = append(where, "u.provider = ?")
		args = append(args, v)
	}
	if v := queryVal(req, "model"); v != "" {
		where = append(where, "(u.model = ? OR u.requested_name = ?)")
		args = append(args, v, v)
	}
	if v := queryVal(req, "upstream_account"); v != "" {
		where = append(where, "u.upstream_account = ?")
		args = append(args, v)
	}
	cond := strings.Join(where, " AND ")

	buckets, errBuckets := analyticsBuckets(cond, args, from, now, bucketMs)
	if errBuckets != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errBuckets.Error()})
	}
	rows, totals, errRows := analyticsGroupRows(expr, group, cond, args)
	if errRows != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errRows.Error()})
	}
	live, errLive := analyticsLive(now)
	if errLive != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errLive.Error()})
	}

	recent := []map[string]any{}
	// 20 REQUEST gần nhất TRÊN TOÀN BỘ bảng — nguồn cho "Request mới nhất".
	//
	// MỘT HÀNG = MỘT REQUEST, giống hệt trang Log. Bản trước đọc từ
	// usage_records nên một request có fallback hiện thành NHIỀU hàng rời — cùng
	// một lượt gọi mà Tổng quan kể khác trang Log, và không bấm được vào đâu để
	// xem chuỗi lượt gọi.
	//
	// KHÔNG lọc theo mốc đang xem: chọn mốc 1 giờ mà lần gọi cuối là hôm qua thì
	// bảng rỗng, người xem tưởng trang lỗi chứ không hiểu là do mốc.
	//
	// attempt_count / attempts_served đọc từ request_attempts để bảng nói được
	// "request này đã fallback bao nhiêu lượt, mấy lượt sinh token" — và để hàng
	// nào >1 lượt thì hiện nút mở modal chuỗi lượt gọi.
	recRows, errRec := app.db.SQL().Query(`
		SELECT rl.id, COALESCE(rl.request_id, ''),
			COALESCE(NULLIF(rl.model_served,''), NULLIF(rl.model,''),
			         NULLIF(rl.model_requested,''), '(không rõ)'),
			COALESCE(rl.input_tokens,0) + COALESCE(rl.cache_read_tokens,0)
				+ COALESCE(rl.cache_creation_tokens,0),
			COALESCE(rl.output_tokens,0),
			COALESCE(rl.cost,0), COALESCE(rl.outcome,''),
			COALESCE(rl.created_at,0), COALESCE(rl.upstream_status,0),
			COALESCE(rl.error_code,''), COALESCE(rl.error_message,''),
			(SELECT COUNT(*) FROM request_attempts a WHERE a.request_id = rl.request_id),
			(SELECT COUNT(*) FROM request_attempts a WHERE a.request_id = rl.request_id
			   AND COALESCE(a.total_tokens,0) > 0),
			COALESCE(rl.quota_charged,0)
		FROM request_logs rl
		WHERE rl.request_id IS NOT NULL AND rl.request_id <> ''
		ORDER BY rl.id DESC LIMIT 20`)
	if errRec == nil {
		for recRows.Next() {
			var logID, inTok, outTok, cost, createdAt, upstreamStatus int64
			var attemptCount, attemptsServed, quotaCharged int64
			var requestID, model, outcome, errCode, errMessage string
			if errScan := recRows.Scan(&logID, &requestID, &model,
				&inTok, &outTok, &cost, &outcome, &createdAt, &upstreamStatus,
				&errCode, &errMessage, &attemptCount, &attemptsServed,
				&quotaCharged); errScan == nil {
				recent = append(recent, map[string]any{
					"id": logID, "request_id": requestID, "model": model,
					"input_tokens": inTok, "output_tokens": outTok,
					"cost": cost, "outcome": outcome, "created_at": createdAt,
					"upstream_status": upstreamStatus,
					"error_code":      errCode,
					"error_message":   errMessage,
					"attempt_count":   attemptCount,
					"attempts_served": attemptsServed,
					"quota_charged":   quotaCharged,
				})
			}
		}
		_ = recRows.Close()
	}

	rangeOpts := make([]map[string]any, 0, len(analyticsRanges))
	for _, r := range analyticsRanges {
		rangeOpts = append(rangeOpts, map[string]any{"key": r.Key, "label": r.Label})
	}
	// Tổng số bản ghi và mốc gần nhất trên TOÀN bảng: để UI phân biệt được
	// "chưa có request nào" với "có request nhưng nằm ngoài khoảng đang xem".
	var allTime, latestAt int64
	_ = app.db.SQL().QueryRow(
		`SELECT COUNT(1), COALESCE(MAX(created_at), 0) FROM usage_records`).Scan(&allTime, &latestAt)

	return mgmtJSON(http.StatusOK, map[string]any{
		"range":       rng.Key,
		"range_label": rng.Label,
		"range_auto":  rangeAuto,
		"all_time":    allTime,
		"latest_at":   latestAt,
		"ranges":      rangeOpts,
		"metric":      metric,
		"group":       group,
		"group_label": groupLabel,
		"from":        from,
		"to":          now,
		"bucket_ms":   bucketMs,
		"buckets":     buckets,
		"rows":        rows,
		"totals":      totals,
		"live":        live,
		"recent":      recent,
	})
}

// analyticsBucket là một cột trên biểu đồ: cả ba đại lượng cùng lúc.
type analyticsBucket struct {
	Start    int64 `json:"start"`
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	Credit   int64 `json:"credit"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Failed   int64 `json:"failed"`
}

// analyticsBuckets trả về dãy cột LIÊN TỤC: giờ không có request vẫn là một cột
// bằng 0. Nếu bỏ cột rỗng, biểu đồ sẽ nén thời gian lại và đọc sai nhịp traffic.
func analyticsBuckets(cond string, args []any, from, to, bucketMs int64) ([]analyticsBucket, error) {
	count := int((to-from)/bucketMs) + 1
	if count < 1 {
		count = 1
	}
	if count > 400 {
		count = 400
	}
	out := make([]analyticsBucket, count)
	for i := range out {
		out[i].Start = from + int64(i)*bucketMs
	}
	q := `SELECT ((u.created_at - ?) / ?) AS b,
			COUNT(1),
			COALESCE(SUM(u.input_tokens + u.output_tokens),0),
			COALESCE(SUM(u.input_tokens),0),
			COALESCE(SUM(u.output_tokens),0),
			COALESCE(SUM(u.cost),0),
			COALESCE(SUM(CASE WHEN u.status <> 'ok' THEN 1 ELSE 0 END),0)
		FROM usage_records u WHERE ` + cond + ` GROUP BY b ORDER BY b`
	qArgs := append([]any{from, bucketMs}, args...)
	rows, errQuery := app.db.SQL().Query(q, qArgs...)
	if errQuery != nil {
		return nil, fmt.Errorf("analytics buckets: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var idx int64
		var reqs, tokens, inTok, outTok, credit, failed int64
		if errScan := rows.Scan(&idx, &reqs, &tokens, &inTok, &outTok, &credit, &failed); errScan != nil {
			return nil, fmt.Errorf("scan analytics bucket: %w", errScan)
		}
		if idx < 0 || int(idx) >= len(out) {
			continue
		}
		out[idx].Requests = reqs
		out[idx].Tokens = tokens
		out[idx].InTok = inTok
		out[idx].OutTok = outTok
		out[idx].Credit = credit
		out[idx].Failed = failed
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate analytics buckets: %w", errRows)
	}
	return out, nil
}

// analyticsRow là một dòng của bảng nhóm.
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

// analyticsTotals là tổng của cả khoảng, dùng cho phần trăm từng dòng.
type analyticsTotals struct {
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Credit   int64 `json:"credit"`
	Failed   int64 `json:"failed"`
	Groups   int   `json:"groups"`
}

func analyticsGroupRows(expr, group, cond string, args []any) ([]analyticsRow, analyticsTotals, error) {
	var totals analyticsTotals
	q := `SELECT ` + expr + ` AS g,
			COUNT(1),
			COALESCE(SUM(u.input_tokens + u.output_tokens),0),
			COALESCE(SUM(u.input_tokens),0),
			COALESCE(SUM(u.output_tokens),0),
			COALESCE(SUM(u.cost),0),
			COALESCE(SUM(CASE WHEN u.status <> 'ok' THEN 1 ELSE 0 END),0),
			MAX(u.created_at)
		FROM usage_records u WHERE ` + cond + `
		GROUP BY g ORDER BY 2 DESC LIMIT 200`
	rows, errQuery := app.db.SQL().Query(q, args...)
	if errQuery != nil {
		return nil, totals, fmt.Errorf("analytics rows: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]analyticsRow, 0, 32)
	for rows.Next() {
		var r analyticsRow
		var last sql.NullInt64
		if errScan := rows.Scan(&r.Key, &r.Requests, &r.Tokens, &r.InTok, &r.OutTok,
			&r.Credit, &r.Failed, &last); errScan != nil {
			return nil, totals, fmt.Errorf("scan analytics row: %w", errScan)
		}
		r.LastUsed = last.Int64
		r.Label, r.Sub = analyticsLabel(group, r.Key)
		out = append(out, r)
		totals.Requests += r.Requests
		totals.Tokens += r.Tokens
		totals.InTok += r.InTok
		totals.OutTok += r.OutTok
		totals.Credit += r.Credit
		totals.Failed += r.Failed
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, totals, fmt.Errorf("iterate analytics rows: %w", errRows)
	}
	totals.Groups = len(out)
	return out, totals, nil
}

// analyticsLabel biến id thô thành tên người đọc được. Key hiện dạng masked
// (không bao giờ là plaintext), user hiện username, account nhà cung cấp hiện
// kèm base_url để phân biệt hai key cùng provider.
func analyticsLabel(group, key string) (string, string) {
	switch group {
	case "user_key":
		var masked, name, username string
		errRow := app.db.SQL().QueryRow(`
			SELECT COALESCE(k.last4,''), COALESCE(k.name,''), COALESCE(us.username,'')
			FROM keys k LEFT JOIN users us ON us.id = k.user_id
			WHERE k.id = ?`, key).Scan(&masked, &name, &username)
		if errRow != nil {
			return shortID(key), "key đã xoá"
		}
		label := name
		if label == "" {
			label = shortID(key)
		}
		sub := username
		if masked != "" {
			sub = strings.TrimSpace(sub + " · sk…" + masked)
		}
		return label, sub
	case "user":
		var username string
		if errRow := app.db.SQL().QueryRow(`SELECT username FROM users WHERE id = ?`, key).
			Scan(&username); errRow != nil || username == "" {
			return shortID(key), "user đã xoá"
		}
		return username, shortID(key)
	case "provider_key":
		// Credential được gọi bằng nhận diện USER TỰ TẠO, theo LOẠI credential:
		//   OAuth  (id là tên file "<email>.json", không có ":") — email tài khoản
		//          user đã đăng nhập; phụ = provider.
		//   api-key — đuôi key ("sk******FA") user gõ vào config.yaml; phụ =
		//          endpoint · provider. Băm id của CPA không bao giờ xuất hiện.
		var provider, accountType, baseURL string
		_ = app.db.SQL().QueryRow(`
			SELECT provider, COALESCE(account_type,''), COALESCE(base_url,'')
			FROM upstream_accounts WHERE id = ? LIMIT 1`, key).
			Scan(&provider, &accountType, &baseURL)
		host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(baseURL, "https://"), "http://"), "/")
		isOAuth := !strings.Contains(key, ":")
		var main string
		subParts := make([]string, 0, 2)
		if isOAuth {
			main = oauthEmailFromID(key)
			if main == "" {
				main = "tài khoản đã gỡ"
			}
			if provider != "" {
				subParts = append(subParts, provider)
			}
			return main, strings.Join(subParts, " · ")
		}
		tail := app.db.Settings().Get(upstreamTailSettingPrefix + key)
		if tail != "" {
			main = "sk******" + tail
		}
		if main == "" {
			// Không đọc được đuôi key: nói thẳng, đừng thay bằng băm id.
			main = "không đọc được key"
		}
		_ = accountType
		if host != "" {
			subParts = append(subParts, host)
		}
		if provider != "" {
			subParts = append(subParts, provider)
		}
		return main, strings.Join(subParts, " · ")
	default:
		return key, ""
	}
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12] + "…"
}

// analyticsLive là phần "đang chạy": nhịp 60 giây gần nhất và các nhà cung cấp
// vừa phục vụ. Plugin không có SSE, nên UI poll — nhưng số liệu vẫn là thật.
func analyticsLive(now int64) (map[string]any, error) {
	const minute = 60_000
	// 20 ô, mỗi ô 3 giây: đủ mịn để thấy nhịp mà vẫn là một query.
	slots := make([]int64, 20)
	rows, errQuery := app.db.SQL().Query(`
		SELECT ((? - created_at) / 3000) AS s, COUNT(1)
		FROM usage_records WHERE created_at > ? GROUP BY s`, now, now-minute)
	if errQuery != nil {
		return nil, fmt.Errorf("live slots: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var slot, count int64
		if errScan := rows.Scan(&slot, &count); errScan != nil {
			return nil, fmt.Errorf("scan live slot: %w", errScan)
		}
		if slot >= 0 && int(slot) < len(slots) {
			// slot 0 là mới nhất; đảo lại để mảng chạy từ cũ → mới.
			slots[len(slots)-1-int(slot)] = count
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate live slots: %w", errRows)
	}

	type provLive struct {
		Provider string `json:"provider"`
		Requests int64  `json:"requests"`
		Failed   int64  `json:"failed"`
		LastUsed int64  `json:"last_used"`
	}
	provRows, errProv := app.db.SQL().Query(`
		SELECT COALESCE(NULLIF(provider,''),'(không rõ)'), COUNT(1),
			COALESCE(SUM(CASE WHEN status <> 'ok' THEN 1 ELSE 0 END),0), MAX(created_at)
		FROM usage_records WHERE created_at > ?
		GROUP BY 1 ORDER BY 2 DESC`, now-5*minute)
	if errProv != nil {
		return nil, fmt.Errorf("live providers: %w", errProv)
	}
	defer func() { _ = provRows.Close() }()
	provs := make([]provLive, 0, 8)
	for provRows.Next() {
		var p provLive
		var last sql.NullInt64
		if errScan := provRows.Scan(&p.Provider, &p.Requests, &p.Failed, &last); errScan != nil {
			return nil, fmt.Errorf("scan live provider: %w", errScan)
		}
		p.LastUsed = last.Int64
		provs = append(provs, p)
	}
	if errRows := provRows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate live providers: %w", errRows)
	}

	// "Đang xử lý" = request THẬT SỰ còn đang chạy.
	//
	// Bản trước đếm mọi reservation 'open', ra 27-30 trong khi hệ thống chỉ chạy
	// một hai lượt cùng lúc. Lý do: hold đóng ở usage.handle, mà hook đó claim
	// attempt theo (key_id, upstream_account) và lấy attempt CHƯA CLAIM CŨ NHẤT —
	// không phải attempt của chính nó. Khi nhiều request chạy song song trên cùng
	// một key, usage của request mới settle hold của request cũ, nên hold của
	// request vừa xong bị bỏ lại 'open' cho tới khi janitor dọn sau 15 phút.
	// Đếm chúng là đếm rác, không phải đếm việc đang chạy.
	//
	// Định nghĩa đúng: hold còn 'open' VÀ request của nó chưa có kết thúc trong
	// request_logs (outcome NULL hoặc 'in_flight'). Một request đã 'succeeded'
	// thì không còn "đang xử lý" bất kể hold của nó đã đóng hay chưa.
	// Dọn trước khi đếm: hold của request ĐÃ kết thúc thì chắc chắn không còn
	// chạy. Đóng ngay ở đây (một câu UPDATE) chứ không chờ janitor 5 phút, để
	// con số "đang xử lý" là con số đúng chứ không phải con số cần chú thích.
	billing.ReleaseFinished(app.db)

	var inflight int64
	_ = app.db.SQL().QueryRow(`
		SELECT COUNT(1) FROM reservations r
		 WHERE r.status = 'open'
		   AND NOT EXISTS (SELECT 1 FROM request_logs rl
		                    WHERE rl.request_id = r.reservation_id
		                      AND rl.outcome IS NOT NULL
		                      AND rl.outcome <> 'in_flight')`).Scan(&inflight)

	var lastAt sql.NullInt64
	_ = app.db.SQL().QueryRow(`SELECT MAX(created_at) FROM usage_records`).Scan(&lastAt)

	return map[string]any{
		"now":          now,
		"slots":        slots,
		"slot_ms":      3000,
		"minute_total": sumInt64(slots),
		"providers":    provs,
		"inflight":     inflight,
		"last_request": lastAt.Int64,
	}, nil
}

func sumInt64(in []int64) int64 {
	var total int64
	for _, v := range in {
		total += v
	}
	return total
}
