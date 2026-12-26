// Package usage dựng khối "Hạn mức đã dùng": cột biểu đồ, bảng xếp hạng nhóm,
// và tổng, đọc từ request_view.
//
// VÌ SAO NÓ Ở ĐÂY. Khối này vốn nằm trong internal/api (bậc 5), nên cổng người
// dùng (bậc 3) không nhập được: luật bậc phụ thuộc cấm bậc 3 nhập bậc 5. Đó là
// lý do trang người dùng từng có một dải bốn ô "Thống kê trọn đời" tự viết
// riêng, trong khi trang quản trị đã có khối này tử tế hơn.
//
// Hai màn hình phải cho CÙNG một con số cho cùng một câu hỏi, nên phần dựng số
// chỉ có MỘT bản, ở đây. Phần riêng của trang quản trị - nhịp live và hai mươi
// request gần nhất - ở lại internal/api, vì nó cần trạng thái credential mà
// người dùng không được xem.
package usage

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// MinuteMs là một phút tính bằng mili giây.
const MinuteMs int64 = 60 * 1000

// dayMs là một ngày tính bằng mili giây.
const dayMs = 24 * 60 * MinuteMs

// TZOffset đọc tham số tz mà trang gửi kèm (getTimezoneOffset của trình duyệt:
// số phút UTC trừ giờ địa phương) thành số mili giây CỘNG vào một mốc để ra giờ
// địa phương. Vắng hay không đọc được là 0, tức theo giờ UTC; ngoài ±14 giờ thì
// kẹp lại, vì không múi giờ nào rộng hơn.
func TZOffset(tz string) int64 {
	minutes, err := strconv.ParseInt(strings.TrimSpace(tz), 10, 64)
	if err != nil {
		return 0
	}
	return -min(max(minutes, -14*60), 14*60) * MinuteMs
}

// SlotStart là mốc đầu của cột chứa at, khi các cột dài slotMs và chia theo giờ
// địa phương của người xem.
func SlotStart(at, slotMs, tzOffset int64) int64 {
	return (at+tzOffset)/slotMs*slotMs - tzOffset
}

// ErrBadInput là câu hỏi sai, không phải hệ hỏng: mốc không có, nhóm không mở,
// đại lượng không có. Hai người gọi dịch nó thành 400 theo cách của mình.
var ErrBadInput = errors.New("tham số không hợp lệ")

// Range là một khoảng xem được: tổng thời gian, và độ dài một cột.
type Range struct {
	Key     string
	Label   string
	Hours   int64
	BucketM int64
}

// ranges là tám mốc, theo đúng thứ tự hiện trên màn hình. Bản đồ không có thứ
// tự, và một danh sách khoảng đảo chỗ ở mỗi lần tải là thứ không ai đọc được.
var ranges = []Range{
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

// Ranges trả danh sách mốc, đúng thứ tự hiện trên màn hình.
func Ranges() []Range { return ranges }

// RangeByKey tra một mốc theo mã. Không có thì trả mốc mặc định và false.
func RangeByKey(key string) (Range, bool) {
	for _, r := range ranges {
		if r.Key == key {
			return r, true
		}
	}
	return ranges[defaultRangeIndex], false
}

// AutoRange chọn mốc hẹp nhất còn chứa dữ liệu, dùng khi chưa ai tự chọn mốc.
//
// Mở đúng mốc có dữ liệu thay vì mốc mặc định: một hệ mới cài, hoặc một hệ vừa
// đổi cơ sở dữ liệu, sẽ hiện biểu đồ trống trơn ở mốc một ngày và đọc như hỏng.
//
// THEO ĐÚNG PHẠM VI của người hỏi. Bản trước nhìn MAX(started_at) của cả bảng,
// nên một key lâu không dùng vẫn mở ở mốc một giờ chỉ vì NGƯỜI KHÁC vừa gọi:
// đo được một key có 3.583 request toàn thời gian mà biểu đồ trống trơn, đứng
// ngay cạnh con số 3.583.
func AutoRange(db *store.DB, userID, keyID string) (Range, bool) {
	điềuKiện, args := phạmViRequest(userID, keyID)
	var latest int64
	if err := db.SQL().QueryRow(`SELECT COALESCE(MAX(started_at), 0) FROM requests`+điềuKiện,
		args...).Scan(&latest); err != nil || latest <= 0 {
		return ranges[defaultRangeIndex], false
	}
	now := store.Now()
	for _, r := range ranges {
		if latest >= now-r.Hours*3600_000 {
			return r, true
		}
	}
	// Dữ liệu cũ hơn cả mốc rộng nhất: vẫn mở mốc rộng nhất để nhìn thấy được.
	return ranges[len(ranges)-1], true
}

// phạmViRequest dựng mệnh đề WHERE cho câu đếm trên bảng requests theo ĐÚNG
// phạm vi của người hỏi: có key thì lọc theo key, có người thì lọc theo người,
// có cả hai thì cả hai.
//
// Bản trước chọn user_id TRƯỚC, nên trang Key của cổng người dùng (hỏi bằng cả
// hai mã) nhận mốc tự chọn và con số "toàn thời gian" của cả tài khoản: đo
// 2026-10-03, một key 9 dòng log được tự chọn mốc 1 giờ (key không có request
// nào trong đó) và được nói "Toàn thời gian có N request".
func phạmViRequest(userID, keyID string) (string, []any) {
	var where []string
	var args []any
	if userID != "" {
		where = append(where, "user_id = ?")
		args = append(args, userID)
	}
	if keyID != "" {
		where = append(where, "key_id = ?")
		args = append(args, keyID)
	}
	if len(where) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

// groups ánh xạ tên nhóm sang BIỂU THỨC trên request_view, kèm nhãn cột. Bảng
// tra này cũng chính là phép canh: chuỗi của người gọi không bao giờ đi thẳng
// vào câu lệnh SQL.
var groups = map[string]struct {
	Expr  string
	Label string
}{
	"model":        {`COALESCE(NULLIF(model_resolved, ''), NULLIF(model_requested, ''), '(không rõ)')`, "Model"},
	"provider":     {`COALESCE(NULLIF(provider, ''), '(không rõ)')`, "Nhà cung cấp"},
	"provider_key": {`COALESCE(NULLIF(selected_auth_id, ''), '(không rõ)')`, "Key nhà cung cấp"},
	"user_key":     {`key_id`, "Key của user"},
	"user":         {`user_id`, "User"},
}

// GroupNames là mọi tên nhóm, đúng thứ tự hiện trên màn hình.
var GroupNames = []string{"model", "provider", "provider_key", "user_key", "user"}

// Bucket là một cột của biểu đồ, mang CẢ BA đại lượng cùng lúc.
//
// Trả cả ba chứ không chỉ đại lượng đang chọn: người đọc đổi giữa Token,
// Request và Credit liên tục, và hỏi lại máy chủ ở mỗi lần đổi vừa chậm vừa mở
// đường cho hai lần hỏi rơi vào hai khoảng thời gian khác nhau.
type Bucket struct {
	Start    int64 `json:"start"`
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	Credit   int64 `json:"credit"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Failed   int64 `json:"failed"`
	Canceled int64 `json:"canceled"`
}

// Row là một hàng của bảng xếp hạng nhóm.
type Row struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Sub      string `json:"sub"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
	InTok    int64  `json:"input_tokens"`
	OutTok   int64  `json:"output_tokens"`
	Credit   int64  `json:"credit"`
	Failed   int64  `json:"failed"`
	Canceled int64  `json:"canceled"`
	LastUsed int64  `json:"last_used"`
}

// Totals là tổng của mọi nhóm trong khoảng, xem GroupRows.
type Totals struct {
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	InTok    int64 `json:"input_tokens"`
	OutTok   int64 `json:"output_tokens"`
	Credit   int64 `json:"credit"`
	Failed   int64 `json:"failed"`
	Canceled int64 `json:"canceled"`
	Groups   int   `json:"groups"`
}

// maxRows chặn số hàng trả về. Một bảng hai trăm hàng không đọc được, và cả hai
// trăm hàng đó vẫn phải đi qua dây.
const maxRows = 200

// Input là câu hỏi: xem khoảng nào, nhóm theo gì, đo bằng gì, và lọc những gì.
//
// Bốn bộ lọc đi vào câu lệnh bằng tham số, không bằng nối chuỗi. Cổng người
// dùng ĐẶT CỨNG UserID hoặc KeyID, nên một người không bao giờ đọc được số của
// người khác dù có gửi tham số gì.
type Input struct {
	Range  string
	Group  string
	Metric string
	// TZ là múi giờ của người xem, xem TZOffset.
	TZ string

	KeyID    string
	UserID   string
	Provider string
	AuthID   string
	Model    string

	// AllowGroups thu hẹp danh sách nhóm được phép. Rỗng là cho phép mọi nhóm.
	// Cổng người dùng chỉ mở nhóm theo model: nhóm theo credential hay theo
	// user là số của hệ, không phải số của một người.
	AllowGroups []string
}

// Report dựng khối dữ liệu, KHÔNG gồm phần live và phần request gần nhất.
//
// Trả map chứ không trả struct vì hai người gọi thêm hai phần khác nhau vào
// cùng câu trả lời, và map là chỗ duy nhất cả hai nối vào mà không phải khai
// hai kiểu gần giống nhau.
func Report(db *store.DB, in Input) (map[string]any, error) {
	rng, known := RangeByKey(in.Range)
	rangeAuto := false
	if strings.TrimSpace(in.Range) == "" {
		if picked, ok := AutoRange(db, in.UserID, in.KeyID); ok {
			rng = picked
			rangeAuto = picked.Key != ranges[defaultRangeIndex].Key
		}
	} else if !known {
		return nil, fmt.Errorf("%w: khoảng %q không có", ErrBadInput, in.Range)
	}

	groupName := in.Group
	if groupName == "" {
		groupName = "model"
	}
	if len(in.AllowGroups) > 0 {
		cho := false
		for _, g := range in.AllowGroups {
			if g == groupName {
				cho = true
				break
			}
		}
		if !cho {
			return nil, fmt.Errorf("%w: nhóm %q không mở ở đây (%s)",
				ErrBadInput, groupName, strings.Join(in.AllowGroups, " | "))
		}
	}
	group, okGroup := groups[groupName]
	if !okGroup {
		return nil, fmt.Errorf("%w: nhóm %q không có (%s)",
			ErrBadInput, groupName, strings.Join(GroupNames, " | "))
	}

	metric := in.Metric
	switch metric {
	case "", "token":
		metric = "token"
	case "request", "credit":
	default:
		return nil, fmt.Errorf("%w: đại lượng %q không có (token | request | credit)",
			ErrBadInput, metric)
	}

	now := store.Now()
	from := now - rng.Hours*3600_000
	bucketMs := rng.BucketM * MinuteMs

	// Bộ lọc thêm dùng chung cho CẢ cột lẫn bảng: hai bên lọc khác nhau thì tổng
	// của bảng không khớp tổng của biểu đồ ngay cạnh nó.
	cond, args := Where(in, from, now)

	// Nhãn của cột một ngày chỉ ghi ngày, nên cột phải là một ngày lịch của người
	// xem: hai cột ở hai đầu có thể là ngày chưa trọn. Cột ngắn hơn ghi cả giờ
	// phút, nên cứ chạy từ mốc đầu khoảng.
	start, count := from, rng.Hours*60/rng.BucketM
	if bucketMs >= dayMs {
		tz := TZOffset(in.TZ)
		start = SlotStart(from, bucketMs, tz)
		count = (SlotStart(now, bucketMs, tz)-start)/bucketMs + 1
	}
	buckets, errBuckets := Buckets(db, cond, args, start, bucketMs, count)
	if errBuckets != nil {
		return nil, errBuckets
	}
	rows, totals, errRows := GroupRows(db, group.Expr, groupName, cond, args)
	if errRows != nil {
		return nil, errRows
	}

	var allTime, latestAt int64
	// Con số "toàn thời gian" phải chịu ĐÚNG phạm vi của người hỏi: nói với một
	// người dùng rằng hệ có 7.500 request là trả lời câu hỏi của người khác.
	điềuKiện, đếmArgs := phạmViRequest(in.UserID, in.KeyID)
	if err := db.SQL().QueryRow(`SELECT COALESCE(SUM(n), 0), COALESCE(MAX(t), 0) FROM (
			SELECT COUNT(1) AS n, MAX(started_at) AS t FROM requests`+điềuKiện+`
			UNION ALL SELECT SUM(requests), MAX(last_at) FROM purged_request_totals`+điềuKiện+`)`,
		append(đếmArgs, đếmArgs...)...).Scan(&allTime, &latestAt); err != nil {
		return nil, fmt.Errorf("đếm toàn bộ request: %w", err)
	}

	rangeOpts := make([]map[string]any, 0, len(ranges))
	for _, r := range ranges {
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
	}, nil
}

// Where dựng bộ lọc của một câu hỏi trong khoảng [from, to]: khoảng thời gian
// cộng bốn bộ lọc, tất cả đi bằng tham số.
//
// Report dùng nó cho cột và bảng xếp hạng. Trang quản trị dùng nó cho bảng nhà
// cung cấp, với ĐÚNG from và to mà Report trả về: bảng ấy từng tự hỏi "năm phút
// gần nhất" và không qua bộ lọc nào, nên nó đứng cạnh bảng chung mà nói về một
// tập request khác.
func Where(in Input, from, to int64) (string, []any) {
	where := []string{"started_at >= ?", "started_at <= ?"}
	args := []any{from, to}
	for _, f := range []struct{ value, column string }{
		{in.KeyID, "key_id"},
		{in.UserID, "user_id"},
		{in.Provider, "provider"},
		{in.AuthID, "selected_auth_id"},
	} {
		if f.value != "" {
			where = append(where, f.column+" = ?")
			args = append(args, f.value)
		}
	}
	if in.Model != "" {
		where = append(where, "(model_resolved = ? OR model_requested = ?)")
		args = append(args, in.Model, in.Model)
	}
	return strings.Join(where, " AND "), args
}

// Buckets dựng count cột của biểu đồ, cột đầu bắt đầu ở from.
func Buckets(db *store.DB, cond string, args []any, from, bucketMs, count int64) ([]Bucket, error) {
	out := make([]Bucket, count)
	for i := range out {
		out[i].Start = from + int64(i)*bucketMs
	}

	// MIN ép hàng mở đúng mốc cuối vào cột cuối. Bộ lọc nhận cả hai đầu khoảng
	// (started_at <= now) còn các cột là nửa mở, nên hàng có started_at bằng
	// đúng now rơi vào cột thứ count, cột không tồn tại: nó có trong tổng của
	// bảng mà mất khỏi biểu đồ. Phép kiểm tổng cột bằng tổng bảng đỏ 13 trên 40
	// lần trên máy nhanh, nơi dữ liệu gieo và câu hỏi rơi vào cùng mili giây.
	rows, errQuery := db.SQL().Query(`
		SELECT MIN((started_at - ?) / ?, ?) AS b,
			COUNT(1),
			COALESCE(SUM(settled_tokens), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(SUM(settled_input), 0),
			COALESCE(SUM(settled_output), 0),
			COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN outcome = 'canceled' THEN 1 ELSE 0 END), 0)
		  FROM request_view WHERE `+cond+`
		 GROUP BY b`, append([]any{from, bucketMs, count - 1}, args...)...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc cột biểu đồ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var b int64
		var v Bucket
		if errScan := rows.Scan(&b, &v.Requests, &v.Tokens, &v.Credit,
			&v.InTok, &v.OutTok, &v.Failed, &v.Canceled); errScan != nil {
			return nil, fmt.Errorf("đọc hàng cột biểu đồ: %w", errScan)
		}
		// Câu lệnh đã chặn mốc ngoài khoảng, nhưng một hàng có mốc lạ sẽ làm
		// tràn mảng; bỏ qua hàng đó chứ không để cả tiến trình dừng.
		if b < 0 || b >= count {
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

// GroupRows dựng bảng xếp hạng nhóm và tổng của MỌI nhóm trong khoảng, kể cả nhóm không
// lọt vào bảng. Hàm cửa sổ tính trước khi LIMIT cắt, nên một lần đọc ra được cả hai.
func GroupRows(db *store.DB, expr, group, cond string, args []any) ([]Row, Totals, error) {
	var totals Totals
	rows, errQuery := db.SQL().Query(`
		WITH nhom AS (
			SELECT `+expr+` AS g,
				COUNT(1) AS n,
				COALESCE(SUM(settled_tokens), 0) AS tokens,
				COALESCE(SUM(settled_input), 0) AS vao,
				COALESCE(SUM(settled_output), 0) AS ra,
				COALESCE(SUM(cost_micro), 0) AS cost,
				COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0) AS failed,
				COALESCE(SUM(CASE WHEN outcome = 'canceled' THEN 1 ELSE 0 END), 0) AS canceled,
				MAX(started_at) AS last
			  FROM request_view WHERE `+cond+`
			 GROUP BY g)
		SELECT g, n, tokens, vao, ra, cost, failed, canceled, last,
			COUNT(1) OVER (), SUM(n) OVER (), SUM(tokens) OVER (), SUM(vao) OVER (), SUM(ra) OVER (),
			SUM(cost) OVER (), SUM(failed) OVER (), SUM(canceled) OVER ()
		  FROM nhom ORDER BY n DESC LIMIT `+fmt.Sprint(maxRows), args...)
	if errQuery != nil {
		return nil, totals, fmt.Errorf("đọc bảng xếp hạng: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Row, 0, 32)
	for rows.Next() {
		var r Row
		var last sql.NullInt64
		if errScan := rows.Scan(&r.Key, &r.Requests, &r.Tokens, &r.InTok, &r.OutTok,
			&r.Credit, &r.Failed, &r.Canceled, &last,
			&totals.Groups, &totals.Requests, &totals.Tokens, &totals.InTok, &totals.OutTok,
			&totals.Credit, &totals.Failed, &totals.Canceled); errScan != nil {
			return nil, totals, fmt.Errorf("đọc hàng xếp hạng: %w", errScan)
		}
		r.LastUsed = last.Int64
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, totals, fmt.Errorf("duyệt bảng xếp hạng: %w", errRows)
	}
	// Gắn nhãn SAU khi câu đọc trên đã trả kết nối: Label xin thêm một kết nối
	// của hồ. Gọi nó trong vòng rows.Next() là giữ một kết nối trong lúc chờ kết
	// nối thứ hai, và bốn lượt nhóm theo user chạy cùng lúc là đủ giữ cả bốn kết
	// nối của hồ rồi chờ nhau mãi. Ngày 2026-11-06 đúng chuyện đó làm MKP treo
	// cứng 14 phút, kéo theo cả đường tính tiền.
	_ = rows.Close()
	for i := range out {
		out[i].Label, out[i].Sub = Label(db, group, out[i].Key)
	}
	return out, totals, nil
}

// Label biến một mã thô thành tên người đọc được.
//
// Mã của key và mã credential của máy chủ đều là băm; không ai nhận ra một băm.
// Key hiện tên đã đặt kèm bốn số cuối (không bao giờ là chuỗi thật), user hiện
// tên đăng nhập, credential hiện nhãn kèm địa chỉ để phân biệt hai credential
// cùng một nhà cung cấp.
func Label(db *store.DB, group, key string) (string, string) {
	switch group {
	case "user_key":
		var last4, name, username string
		if err := db.SQL().QueryRow(`
			SELECT COALESCE(k.last4, ''), COALESCE(k.name, ''), COALESCE(u.username, '')
			  FROM keys k LEFT JOIN users u ON u.id = k.user_id
			 WHERE k.id = ?`, key).Scan(&last4, &name, &username); err != nil {
			return ShortID(key), "key đã xoá"
		}
		label := name
		if label == "" {
			label = ShortID(key)
		}
		sub := username
		if last4 != "" {
			sub = strings.TrimSpace(sub + " · sk…" + last4)
		}
		return label, sub
	case "user":
		var username string
		if err := db.SQL().QueryRow(
			`SELECT username FROM users WHERE id = ?`, key).Scan(&username); err != nil {
			return ShortID(key), "tài khoản đã xoá"
		}
		return username, ShortID(key)
	case "provider_key":
		var label, baseURL, provider string
		if err := db.SQL().QueryRow(`
			SELECT COALESCE(label, ''), COALESCE(base_url, ''), COALESCE(provider, '')
			  FROM upstream_accounts WHERE id = ?`, key).Scan(&label, &baseURL, &provider); err != nil {
			if srcID, ok := plans.VirtualBorrowSourceID(key); ok {
				var srcName, srcBase, srcProv string
				if errSrc := db.SQL().QueryRow(`
					SELECT COALESCE(name, ''), COALESCE(base_url, ''), COALESCE(provider, '')
					  FROM extra_sources WHERE id = ?`, srcID).Scan(&srcName, &srcBase, &srcProv); errSrc == nil {
					srcName = strings.TrimSpace(srcName)
					if srcName == "" {
						srcName = ShortID(srcID)
					}
					sub := strings.TrimSpace(srcProv)
					if srcBase = strings.TrimSpace(srcBase); srcBase != "" {
						sub = strings.TrimSpace(sub + " · " + srcBase)
					}
					return srcName + " · khoá mượn", sub
				}
				var uLabel, uBase, uProv, uStatus string
				if errUp := db.SQL().QueryRow(`
					SELECT COALESCE(label, ''), COALESCE(base_url, ''), COALESCE(provider, ''), COALESCE(status, '')
					  FROM upstream_accounts WHERE id = ?`, srcID).Scan(&uLabel, &uBase, &uProv, &uStatus); errUp == nil {
					uLabel = strings.TrimSpace(uLabel)
					if uLabel == "" {
						uLabel = ShortID(srcID)
					}
					sub := strings.TrimSpace(uProv)
					if uBase = strings.TrimSpace(uBase); uBase != "" {
						sub = strings.TrimSpace(sub + " · " + uBase)
					}
					if uStatus == "gone" || uStatus == "" {
						sub = strings.TrimSpace(sub + " · đã gỡ")
					}
					return uLabel + " · khoá mượn", sub
				}
			}
			return ShortID(key), ""
		}
		if label == "" {
			label = ShortID(key)
		}
		sub := provider
		if baseURL != "" {
			sub = strings.TrimSpace(sub + " · " + baseURL)
		}
		return label, sub
	case "provider":
		if kind, srcID, ok := plans.OwnProviderSourceID(key); ok {
			var name, baseURL string
			if err := db.SQL().QueryRow(`
				SELECT COALESCE(name, ''), COALESCE(base_url, '')
				  FROM extra_sources WHERE id = ?`, srcID).Scan(&name, &baseURL); err == nil {
				label := strings.TrimSpace(name)
				if label == "" {
					label = ShortID(srcID)
				}
				sub := "mkp-" + kind
				if baseURL = strings.TrimSpace(baseURL); baseURL != "" {
					sub += " · " + baseURL
				}
				return label, sub
			}
			var label, status string
			if err := db.SQL().QueryRow(`
				SELECT COALESCE(label, ''), COALESCE(status, '')
				  FROM upstream_accounts WHERE id = ?`, srcID).Scan(&label, &status); err == nil {
				label = strings.TrimSpace(label)
				if label == "" {
					label = ShortID(srcID)
				}
				sub := "mkp-" + kind
				if status == "gone" || status == "" {
					sub += " · đã gỡ"
				}
				return label, sub
			}
		}
		return key, ""
	}
	return key, ""
}

// ShortID cắt một mã dài thành phần đủ để nhận ra mà không tràn ô.
func ShortID(id string) string {
	if len(id) <= 14 {
		return id
	}
	return id[:6] + "…" + id[len(id)-4:]
}
