package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestLogsLocModelKhopCaHaiTen canh ô lọc Model của trang log: một bí danh
// (deepseek) phải ra MỌI lượt client gọi bằng nó, cả lượt thành công đã mang
// tên model thật. Bản trước chỉ so model_resolved nên gõ bí danh chỉ ra lượt
// hỏng, còn gõ tên model thật thì không ra lượt gọi thẳng bằng tên ấy mà hỏng.
func TestLogsLocModelKhopCaHaiTen(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, errExec := app.DB.SQL().Exec(query, args...); errExec != nil {
			t.Fatalf("dựng dữ liệu thử: %v", errExec)
		}
	}
	exec(`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u1','an','REF1',?)`, now)
	exec(`INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k1','u1','hash',X'00',X'00',?,?)`, now, now)
	for i, r := range []struct{ id, requested, resolved, outcome string }{
		{"bi-danh-ok", "deepseek", "deepseek-flash", "ok"},
		{"bi-danh-hong", "deepseek", "deepseek", "failed"},
		{"ten-that-ok", "deepseek-flash", "deepseek-flash", "ok"},
		{"model-khac", "claude-opus-4", "claude-opus-4", "ok"},
	} {
		exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
				started_at, finalized_at, outcome)
			VALUES (?,'k1','u1',?,?,?,?,?)`, r.id, r.requested, r.resolved, now+int64(i), now+int64(i), r.outcome)
	}

	loc := func(model string) []string {
		t.Helper()
		status, body := call(t, app, "GET", "/logs?model="+model, nil)
		if status != http.StatusOK {
			t.Fatalf("GET /logs?model=%s trả %d: %s", model, status, body)
		}
		var out struct {
			Logs  []logRow `json:"logs"`
			Total int64    `json:"total"`
		}
		if errBody := json.Unmarshal(body, &out); errBody != nil {
			t.Fatalf("đọc trả lời log: %v", errBody)
		}
		ids := make([]string, 0, len(out.Logs))
		for _, l := range out.Logs {
			ids = append(ids, l.RequestID)
		}
		sort.Strings(ids)
		if out.Total != int64(len(ids)) {
			t.Errorf("model=%s: total = %d, mà trang có %d dòng", model, out.Total, len(ids))
		}
		return ids
	}

	if got, want := strings.Join(loc("deepseek"), ","), "bi-danh-hong,bi-danh-ok"; got != want {
		t.Errorf("lọc bí danh deepseek ra %q, mong %q", got, want)
	}
	if got, want := strings.Join(loc("deepseek-flash"), ","), "bi-danh-ok,ten-that-ok"; got != want {
		t.Errorf("lọc deepseek-flash ra %q, mong %q", got, want)
	}
}
