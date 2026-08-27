package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// decodeAnalytics gọi /usage/analytics và bóc HAI lớp envelope
// ({ok,result} rồi managementResponse{StatusCode,Body}).
func decodeAnalytics(t *testing.T, query map[string][]string) map[string]any {
	t.Helper()
	payload, _ := json.Marshal(managementRequest{
		Method: "GET", Path: "/usage/analytics", Query: query,
	})
	rawResp, errHandle := handleManagement(payload)
	if errHandle != nil {
		t.Fatalf("handleManagement: %v", errHandle)
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if errEnv := json.Unmarshal(rawResp, &env); errEnv != nil || !env.OK {
		t.Fatalf("envelope: %v (%s)", errEnv, string(rawResp))
	}
	var resp struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	if errResp := json.Unmarshal(env.Result, &resp); errResp != nil {
		t.Fatalf("response: %v", errResp)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, string(resp.Body))
	}
	var out map[string]any
	if errOut := json.Unmarshal(resp.Body, &out); errOut != nil {
		t.Fatalf("body: %v (%s)", errOut, string(resp.Body))
	}
	return out
}

// seedUsageAt ghi một lượt gọi hoàn chỉnh vào thời điểm cho trước: hàng
// request_logs (do intercept_before tạo) + usage_record của nó.
//
// Hai bảng đều cần vì chúng phục vụ hai câu hỏi khác nhau: totals/all_time đọc
// usage_records (tiền và token đã ghi), còn bảng "Request mới nhất" đọc
// request_logs (một hàng một REQUEST — trước Q49 nó đọc usage_records nên một
// request có fallback hiện thành nhiều hàng rời).
func seedUsageAt(t *testing.T, db *store.DB, refID string, at int64) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u_an', 'u_an', 'user', 'active', 'ref_an', 1)
		ON CONFLICT(id) DO NOTHING`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	requestID := "req_" + refID
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, user_id, mode, provider, model, model_served,
		 input_tokens, output_tokens, total_tokens, cost, outcome,
		 created_at, completed_at)
		VALUES (?, 'k_an', 'u_an', 'standard', 'claude', 'claude-sonnet-5',
		        'claude-sonnet-5', 100, 10, 110, 500, 'succeeded', ?, ?)`,
		requestID, at, at); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
		(key_id, user_id, provider, model, input_tokens, output_tokens, cost,
		 billed, status, created_at, ref_id, request_id, attempt_no)
		VALUES ('k_an', 'u_an', 'claude', 'claude-sonnet-5', 100, 10, 500, 1, 'ok', ?, ?, ?, 1)`,
		at, refID, requestID); errExec != nil {
		t.Fatalf("seed usage: %v", errExec)
	}
}

// Cậu báo trang tổng quan trống dù hệ thống đã tính 8 request. Dữ liệu vẫn còn —
// nó nằm NGOÀI mốc 1 ngày mặc định (bản ghi cũ 3 ngày). Khi admin chưa tự chọn
// mốc, server phải tự mở mốc hẹp nhất còn chứa dữ liệu.
func TestAnalyticsAutoRangeOpensWhereDataIs(t *testing.T) {
	booted := bootTestApp(t)
	now := store.Now()
	threeDaysAgo := now - 3*24*3600_000
	seedUsageAt(t, booted.db, "usage:an:1", threeDaysAgo)

	// Không truyền range → phải tự chọn mốc chứa được bản ghi 3 ngày trước (7d).
	auto := decodeAnalytics(t, nil)
	if auto["range"] != "7d" {
		t.Errorf("mốc tự chọn phải là 7d, là %v", auto["range"])
	}
	if auto["range_auto"] != true {
		t.Error("range_auto phải là true khi server tự chọn khác mặc định")
	}
	totals, _ := auto["totals"].(map[string]any)
	if totals == nil || totals["requests"] == float64(0) {
		t.Errorf("mốc tự chọn vẫn ra 0 request: %v", totals)
	}

	// Admin tự chọn 1h thì PHẢI tôn trọng, kể cả khi rỗng — chọn tay là chọn tay.
	manual := decodeAnalytics(t, map[string][]string{"range": {"1h"}})
	if manual["range"] != "1h" {
		t.Errorf("mốc chọn tay bị đổi thành %v", manual["range"])
	}
	if manual["range_auto"] != false {
		t.Error("range_auto phải là false khi admin tự chọn")
	}

	// all_time và latest_at nói thật để UI phân biệt "chưa có gì" với "ngoài mốc".
	if manual["all_time"] != float64(1) {
		t.Errorf("all_time phải là 1, là %v", manual["all_time"])
	}
	if manual["latest_at"] != float64(threeDaysAgo) {
		t.Errorf("latest_at sai: %v", manual["latest_at"])
	}

	// "Request mới nhất" KHÔNG lọc theo mốc: chọn 1h mà bản ghi cũ 3 ngày thì
	// bảng vẫn phải có dòng, nếu không người xem tưởng trang hỏng.
	recent, _ := manual["recent"].([]any)
	if len(recent) != 1 {
		t.Errorf("recent phải có 1 dòng bất kể mốc, có %d", len(recent))
	}
	// MỘT HÀNG = MỘT REQUEST, mang đủ thứ để bấm mở modal chuỗi lượt gọi (Q49).
	// Trước đó bảng đọc usage_records nên không có request_id lẫn id log — không
	// có đường nào bấm vào để xem chuỗi.
	if len(recent) == 1 {
		row, _ := recent[0].(map[string]any)
		if row == nil {
			t.Fatal("dòng recent không phải object")
		}
		if row["request_id"] == nil || row["request_id"] == "" {
			t.Error("dòng recent thiếu request_id — không mở được modal lượt gọi")
		}
		if row["id"] == nil {
			t.Error("dòng recent thiếu id log")
		}
		if _, ok := row["attempt_count"]; !ok {
			t.Error("dòng recent thiếu attempt_count — không biết đã fallback mấy lượt")
		}
		if row["outcome"] != "succeeded" {
			t.Errorf("outcome = %v, muốn succeeded", row["outcome"])
		}
	}
}

// DB trắng: không được bịa ra mốc nào, giữ mặc định 1d và nói all_time = 0.
func TestAnalyticsEmptyDBKeepsDefaultRange(t *testing.T) {
	bootTestApp(t)
	out := decodeAnalytics(t, nil)
	if out["range"] != "1d" {
		t.Errorf("DB trắng phải giữ mốc 1d, là %v", out["range"])
	}
	if out["range_auto"] != false {
		t.Error("DB trắng thì không có gì để tự chọn")
	}
	if out["all_time"] != float64(0) {
		t.Errorf("all_time phải là 0, là %v", out["all_time"])
	}
}
