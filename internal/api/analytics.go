package api

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// analyticsWindow là một khoảng xem được: tổng thời gian chia thành các mốc dài
// bằng nhau. Số mốc CỐ ĐỊNH cho mỗi khoảng, nên trục thời gian của biểu đồ giữ
// nguyên hình dù dữ liệu thưa hay dày.
type analyticsWindow struct {
	bucketMs int64
	buckets  int
}

const (
	minuteMs int64 = 60 * 1000
	hourMs   int64 = 60 * minuteMs
)

// Khoảng xem chạy từ một giờ tới chín mươi ngày. Số mốc của mỗi khoảng chọn sao
// cho một cột luôn là một đơn vị người vận hành nói được thành lời — năm phút,
// nửa giờ, một giờ, một ngày — chứ không phải một phần lẻ của khoảng.
var analyticsWindows = map[string]analyticsWindow{
	"1h":  {5 * minuteMs, 12},
	"5h":  {30 * minuteMs, 10},
	"10h": {hourMs, 10},
	"24h": {hourMs, 24},
	"7d":  {dayMs, 7},
	"30d": {dayMs, 30},
	"60d": {dayMs, 60},
	"90d": {dayMs, 90},
}

// analyticsRangeOrder là thứ tự hiện trên màn hình. Bản đồ ở trên không có thứ
// tự, và một danh sách khoảng đảo chỗ ở mỗi lần tải là thứ không ai đọc được.
var analyticsRangeOrder = []string{"1h", "5h", "10h", "24h", "7d", "30d", "60d", "90d"}

// analyticsGroups ánh xạ tên nhóm sang CỘT của bảng chốt tiền. Bảng tra này
// cũng chính là phép canh: chuỗi của người gọi không bao giờ đi thẳng vào câu
// lệnh SQL.
var analyticsGroups = map[string]string{
	"key":      "s.key_id",
	"user":     "s.user_id",
	"model":    "s.model",
	"provider": "s.provider",
	// auth là credential của nhà cung cấp. Một nhà cung cấp có hàng trăm
	// credential, và "nhà cung cấp nào tốn tiền" với "credential nào tốn tiền"
	// là hai câu hỏi khác nhau khi đi tìm một credential hỏng.
	"auth": "s.auth_id",
}

// analyticsMetrics ánh xạ tên chỉ số sang phép cộng.
//
// Cả ba đều cộng trên settlements, kể cả số lượt: tiền và token của một request
// chỉ có một nguồn, và đếm lượt trên chính bảng đó thì ba con số của cùng một
// biểu đồ luôn nói về cùng một tập dòng. Đếm lượt trên bảng requests sẽ cho một
// mẫu số khác với tử số ngay cạnh nó.
var analyticsMetrics = map[string]string{
	"cost":     "COALESCE(SUM(s.cost_micro), 0)",
	"tokens":   "COALESCE(SUM(s.total_tokens), 0)",
	"requests": "COUNT(DISTINCT s.request_id)",
}

// maxAnalyticsSeries chặn số đường trả về. Một biểu đồ hai trăm đường không đọc
// được, và cả hai trăm đường đó vẫn phải đi qua dây.
const maxAnalyticsSeries = 20

// analyticsSeries là MỘT đường của biểu đồ: giá trị nhóm, giá trị theo từng
// mốc, và tổng của chính nó.
type analyticsSeries struct {
	Key    string  `json:"key"`
	Total  int64   `json:"total"`
	Values []int64 `json:"values"`
}

// usageAnalytics dựng số liệu theo thời gian cho biểu đồ.
//
// Nguồn số là settlements nối requests, và KHÔNG có nguồn nào khác. Bảng chốt
// tiền mang sẵn key, người dùng, model và nhà cung cấp của từng lượt đã tính
// tiền, còn requests chỉ góp mốc started_at để trục thời gian của biểu đồ trùng
// với trục của màn hình log và ô thống kê. Cộng từ attempts hay từ requests sẽ
// ra một con số thứ hai cho cùng một câu hỏi — đúng thứ bản viết lại này sinh ra
// để dẹp.
func usageAnalytics(a *App, c *Ctx) (any, error) {
	rangeName := c.Str("range")
	if rangeName == "" {
		rangeName = "24h"
	}
	window, knownRange := analyticsWindows[rangeName]
	if !knownRange {
		return nil, fmt.Errorf("%w: khoảng %q không có (%s)",
			errBadRequest, rangeName, strings.Join(analyticsRangeOrder, ", "))
	}
	groupName := c.Str("group")
	if groupName == "" {
		groupName = "model"
	}
	column, knownGroup := analyticsGroups[groupName]
	if !knownGroup {
		return nil, fmt.Errorf("%w: nhóm %q không có (key, user, model, provider, auth)",
			errBadRequest, groupName)
	}
	metricName := c.Str("metric")
	if metricName == "" {
		metricName = "cost"
	}
	aggregate, knownMetric := analyticsMetrics[metricName]
	if !knownMetric {
		return nil, fmt.Errorf("%w: chỉ số %q không có (cost, tokens, requests)",
			errBadRequest, metricName)
	}

	// Mốc cuối neo vào ranh giới của chính nó chứ không vào "bây giờ": hai lần
	// tải cách nhau một phút phải ra cùng một trục, nếu không thì mọi cột của
	// biểu đồ nhích chỗ ở mỗi lần làm mới.
	to := (store.Now()/window.bucketMs)*window.bucketMs + window.bucketMs
	from := to - window.bucketMs*int64(window.buckets)

	rows, errQuery := a.DB.SQL().Query(`
		SELECT `+column+`, (r.started_at - ?) / ?, `+aggregate+`
		  FROM settlements s
		  JOIN requests r ON r.request_id = s.request_id
		 WHERE r.started_at >= ? AND r.started_at < ?
		 GROUP BY 1, 2`, from, window.bucketMs, from, to)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc thống kê theo thời gian: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	values := map[string][]int64{}
	totals := map[string]int64{}
	for rows.Next() {
		var (
			key    string
			bucket int64
			value  int64
		)
		if errScan := rows.Scan(&key, &bucket, &value); errScan != nil {
			return nil, fmt.Errorf("đọc hàng thống kê: %w", errScan)
		}
		// Câu lệnh đã chặn mốc ngoài khoảng, nhưng một hàng có started_at lạ sẽ
		// làm tràn mảng; bỏ qua hàng đó chứ không để cả tiến trình dừng.
		if bucket < 0 || bucket >= int64(window.buckets) {
			continue
		}
		if _, seen := values[key]; !seen {
			values[key] = make([]int64, window.buckets)
		}
		values[key][bucket] += value
		totals[key] += value
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt thống kê: %w", errRows)
	}

	series := make([]analyticsSeries, 0, len(values))
	for key, points := range values {
		series = append(series, analyticsSeries{Key: key, Total: totals[key], Values: points})
	}
	// Nhiều tiền nhất trước, rồi tới tên: thứ tự phải ổn định giữa hai lần gọi,
	// nếu không thì màu của từng đường đổi chỗ ở mỗi lần làm mới.
	sort.Slice(series, func(i, j int) bool {
		if series[i].Total != series[j].Total {
			return series[i].Total > series[j].Total
		}
		return series[i].Key < series[j].Key
	})
	groupCount := len(series)
	if len(series) > maxAnalyticsSeries {
		series = series[:maxAnalyticsSeries]
	}

	buckets := make([]int64, 0, window.buckets)
	for i := 0; i < window.buckets; i++ {
		buckets = append(buckets, from+int64(i)*window.bucketMs)
	}

	summary, errSummary := analyticsSummary(a, from, to)
	if errSummary != nil {
		return nil, errSummary
	}

	return map[string]any{
		"range":     rangeName,
		"group":     groupName,
		"metric":    metricName,
		"from":      from,
		"to":        to,
		"bucket_ms": window.bucketMs,
		"buckets":   buckets,
		"series":    series,
		// Số nhóm TÌM ĐƯỢC, để màn hình nói được "đang hiện 20 trên 57" thay vì
		// im lặng cắt bớt.
		"group_count": groupCount,
		// Bốn con số của chính khoảng đang xem. Chúng đi kèm biểu đồ chứ không
		// phải một lời gọi thứ hai: biểu đồ chỉ vẽ được MỘT đại lượng, còn người
		// đọc luôn muốn biết ba đại lượng kia trên cùng khoảng đó, và hỏi bằng
		// một lời gọi khác là mở đường cho hai khoảng thời gian lệch nhau.
		"summary": summary,
		"ranges":  analyticsRangeOrder,
	}, nil
}

// analyticsSummary cộng bốn con số của khoảng đang xem.
//
// Số lượt và số lỗi đếm trên requests, còn token và tiền cộng trên settlements:
// một request bị chặn ngay ở cổng vào là một lượt có thật và một lỗi có thật,
// nhưng nó không có dòng chốt tiền nào. Đếm cả bốn trên settlements sẽ giấu mất
// đúng nhóm lỗi đáng nhìn nhất.
func analyticsSummary(a *App, from, to int64) (map[string]int64, error) {
	var requests, failed, tokens, cost int64
	errRow := a.DB.SQL().QueryRow(`
		SELECT COUNT(*),
			COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(cost_micro), 0)
		  FROM request_view
		 WHERE started_at >= ? AND started_at < ?`, from, to).
		Scan(&requests, &failed, &tokens, &cost)
	if errRow != nil {
		return nil, fmt.Errorf("cộng số liệu khoảng xem: %w", errRow)
	}
	return map[string]int64{
		"requests": requests, "failed": failed, "tokens": tokens, "cost_micro": cost,
	}, nil
}
