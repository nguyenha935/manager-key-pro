package api

import (
	"fmt"
	"sort"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// analyticsWindow là một khoảng xem được: tổng thời gian chia thành các mốc dài
// bằng nhau. Số mốc CỐ ĐỊNH cho mỗi khoảng, nên trục thời gian của biểu đồ giữ
// nguyên hình dù dữ liệu thưa hay dày.
type analyticsWindow struct {
	bucketMs int64
	buckets  int
}

const hourMs int64 = 60 * 60 * 1000

var analyticsWindows = map[string]analyticsWindow{
	"24h": {hourMs, 24},
	"7d":  {dayMs, 7},
	"30d": {dayMs, 30},
}

// analyticsGroups ánh xạ tên nhóm sang CỘT của bảng chốt tiền. Bảng tra này
// cũng chính là phép canh: chuỗi của người gọi không bao giờ đi thẳng vào câu
// lệnh SQL.
var analyticsGroups = map[string]string{
	"key":      "s.key_id",
	"user":     "s.user_id",
	"model":    "s.model",
	"provider": "s.provider",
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
		return nil, fmt.Errorf("%w: khoảng %q không có (24h, 7d, 30d)", errBadRequest, rangeName)
	}
	groupName := c.Str("group")
	if groupName == "" {
		groupName = "model"
	}
	column, knownGroup := analyticsGroups[groupName]
	if !knownGroup {
		return nil, fmt.Errorf("%w: nhóm %q không có (key, user, model, provider)",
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
	}, nil
}
