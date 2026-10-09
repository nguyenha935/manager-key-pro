package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestLogsTraKetQuaLuotDem canh trường count_tokens của log quản trị: lượt đếm
// thành công mang số đã đếm, lượt đếm lỗi và lượt chat không mang gì.
func TestLogsTraKetQuaLuotDem(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	for _, q := range []string{
		`INSERT INTO requests (request_id, key_id, user_id, kind, started_at, finalized_at, outcome, http_status)
		 VALUES ('d-ok','k1','u1','count',?,?,'ok',200)`,
		`INSERT INTO requests (request_id, key_id, user_id, kind, started_at, finalized_at, outcome, error_code, http_status)
		 VALUES ('d-loi','k1','u1','count',?,?,'failed','upstream_rejected',400)`,
	} {
		if _, err := app.DB.SQL().Exec(q, now, now); err != nil {
			t.Fatalf("dựng lượt đếm: %v", err)
		}
	}
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO request_count_results (request_id, input_tokens) VALUES ('d-ok', 8538)`); err != nil {
		t.Fatalf("ghi kết quả đếm: %v", err)
	}

	status, body := call(t, app, "GET", "/logs", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /logs trả %d: %s", status, body)
	}
	var out struct {
		Logs []logRow `json:"logs"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc trả lời log: %v", err)
	}
	theo := map[string]logRow{}
	for _, l := range out.Logs {
		theo[l.RequestID] = l
	}
	if l := theo["d-ok"]; l.CountTokens == nil || *l.CountTokens != 8538 {
		t.Errorf("lượt đếm thành công: count_tokens = %v, muốn 8538", l.CountTokens)
	}
	for _, id := range []string{"d-loi", "r1"} {
		if l, ok := theo[id]; !ok || l.CountTokens != nil {
			t.Errorf("%s: count_tokens = %v (có hàng: %v), muốn rỗng", id, l.CountTokens, ok)
		}
	}
}
