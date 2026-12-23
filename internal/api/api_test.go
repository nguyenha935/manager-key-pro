package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// decodeRegistration đọc bản khai tuyến.
//
// Bản khai là JSON TRẦN: lớp nối dây bọc envelope quanh nó, và bọc hai lần thì
// máy chủ đọc ra một bản khai rỗng. Phép kiểm này canh luôn điều đó.
func decodeRegistration(t *testing.T) registration {
	t.Helper()
	raw, errReg := Registration()
	if errReg != nil {
		t.Fatalf("Registration: %v", errReg)
	}
	var wrapped Envelope
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Result != nil {
		t.Fatal("bản khai đã bị bọc envelope: lớp nối dây sẽ bọc lần thứ hai")
	}
	var reg registration
	if errBody := json.Unmarshal(raw, &reg); errBody != nil {
		t.Fatalf("đọc bản khai: %v", errBody)
	}
	return reg
}

// TestRegistrationMatchesDispatch là phép kiểm chống lại chính lỗi đã đo được
// trên bản đang chạy: hai danh sách tuyến viết tay lệch nhau, nên bốn tuyến trả
// 404. Ở đây hai bề mặt phải khớp nhau HAI CHIỀU.
func TestRegistrationMatchesDispatch(t *testing.T) {
	reg := decodeRegistration(t)
	app := &App{}
	table := app.lookup()

	registered := map[string]bool{}
	for _, r := range reg.Routes {
		path := strings.TrimPrefix(r.Path, routePrefix)
		key := r.Method + " " + path
		if registered[key] {
			t.Errorf("tuyến %s khai hai lần", key)
		}
		registered[key] = true
		if _, found := table[key]; !found {
			t.Errorf("tuyến %s có trong bản khai nhưng không tra được qua Dispatch", key)
		}
	}
	for key := range table {
		if !registered[key] {
			t.Errorf("tuyến %s tra được qua Dispatch nhưng không có trong bản khai", key)
		}
	}
	// Tài nguyên duyệt được bằng trình duyệt cũng phải nằm trong bảng tuyến,
	// nếu không thì trang quản trị và ảnh của nó sẽ 404 y như bốn tuyến cũ.
	for _, res := range reg.Resources {
		key := "GET " + strings.TrimPrefix(res.Path, routePrefix)
		if _, found := table[key]; !found {
			t.Errorf("tài nguyên %s không tra được qua Dispatch", res.Path)
		}
	}
}

// TestPathsAreStatic canh điều kiện của máy chủ: nó từ chối mọi đường dẫn chứa
// ':' hoặc '*' lúc khai tuyến, và một tuyến bị từ chối là một tuyến 404.
func TestPathsAreStatic(t *testing.T) {
	for _, r := range Routes(nil) {
		if !ValidPath(r.Path) {
			t.Errorf("tuyến %s %q không phải đường dẫn tĩnh", r.Method, r.Path)
		}
	}
	for _, r := range decodeRegistration(t).Routes {
		if strings.ContainsAny(r.Path, ":*") {
			t.Errorf("bản khai có đường dẫn động: %s", r.Path)
		}
	}
}

// TestRoutesOnceMissing404 kiểm đúng bốn tuyến đã 404 trên bản đang chạy vì
// chúng chỉ có ở một trong hai danh sách viết tay. Gọi bằng dữ liệu THẬT, nên
// phép kiểm phân biệt được "không có tuyến" với "không có hàng".
func TestRoutesOnceMissing404(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	// Một tài khoản chưa có gì bám vào, để đường xoá chạy tới đích.
	if _, errExec := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u2','trong','REF2',?)`,
		now); errExec != nil {
		t.Fatalf("dựng tài khoản rỗng: %v", errExec)
	}
	for _, tc := range []struct {
		method, path string
		body         []byte
	}{
		{"GET", "/users/delete-preflight?id=u1", nil},
		{"GET", "/users/keys?id=u1", nil},
		{"POST", "/users/unlock", []byte(`{"id":"u1"}`)},
		{"DELETE", "/users?id=u2", nil},
	} {
		status, body := call(t, app, tc.method, tc.path, tc.body)
		if status != http.StatusOK {
			t.Errorf("%s %s trả %d: %s", tc.method, tc.path, status, body)
		}
	}
}

// TestEveryRouteDispatches gọi thật mọi tuyến đã khai. Không tuyến nào được
// trả "không có tuyến"; trả 400 vì thiếu tham số thì được, đó là câu trả lời
// của chính hàm xử lý.
func TestEveryRouteDispatches(t *testing.T) {
	app := newTestApp(t)
	for _, r := range decodeRegistration(t).Routes {
		status, body := call(t, app, r.Method, r.Path, []byte(`{}`))
		if status == http.StatusNotFound && strings.Contains(string(body), "không có tuyến") {
			t.Errorf("%s %s: không tra được qua Dispatch", r.Method, r.Path)
		}
	}
}

// TestLogsReadFromRequestView canh quy tắc số liệu: cột tiền và token của một
// dòng log phải là cái nằm trong bảng chốt tiền, không phải một con số cộng lại
// ở đâu khác.
func TestLogsReadFromRequestView(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)

	status, body := call(t, app, "GET", "/logs", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /logs trả %d: %s", status, body)
	}
	var out struct {
		Logs []logRow `json:"logs"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời log: %v", errBody)
	}
	if len(out.Logs) != 1 {
		t.Fatalf("mong một dòng log, có %d", len(out.Logs))
	}
	row := out.Logs[0]
	// Số đã ghi vào settlements: 700 + 200 + 100 vào, 900 ra, 4200 micro.
	if row.InputTokens != 1000 {
		t.Errorf("Vào = %d, mong 1000 (700 + 200 + 100 đọc từ request_view)", row.InputTokens)
	}
	if row.OutputTokens != 900 {
		t.Errorf("Ra = %d, mong 900", row.OutputTokens)
	}
	if row.CostMicro != 4200 {
		t.Errorf("tiền = %d, mong 4200", row.CostMicro)
	}
	if row.ChargedMicro != 4000 {
		t.Errorf("đã thu = %d, mong 4000 (ví 3000 + hạn mức 1000)", row.ChargedMicro)
	}
	if row.SettlementLines != 1 {
		t.Errorf("số lượt = %d, mong 1", row.SettlementLines)
	}
	if row.Provider != "anthropic" {
		t.Errorf("nhà cung cấp = %q, mong anthropic", row.Provider)
	}
	if row.Outcome != "ok" || row.ErrorCode != "" {
		t.Errorf("kết quả = %q/%q, mong ok và không mã lỗi", row.Outcome, row.ErrorCode)
	}
}

// TestLogsAttemptsChain canh chuỗi lượt gọi: các hàng attempts CỘNG các dòng
// chốt của cùng một request.
func TestLogsAttemptsChain(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)

	status, body := call(t, app, "GET", "/logs/attempts?request_id=r1", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /logs/attempts trả %d: %s", status, body)
	}
	var out struct {
		Attempts    []attemptRow    `json:"attempts"`
		Settlements []settlementRow `json:"settlements"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc chuỗi lượt gọi: %v", errBody)
	}
	if len(out.Attempts) != 1 || len(out.Settlements) != 1 {
		t.Fatalf("mong 1 lượt gọi và 1 dòng chốt, có %d và %d",
			len(out.Attempts), len(out.Settlements))
	}
	if out.Settlements[0].CostMicro != 4200 {
		t.Errorf("tiền dòng chốt = %d, mong 4200", out.Settlements[0].CostMicro)
	}
}

// TestUnknownRouteIs404 canh nhánh còn lại: đường dẫn không khai thì 404, chứ
// không phải một trả lời rỗng trông như thành công.
func TestUnknownRouteIs404(t *testing.T) {
	app := newTestApp(t)
	status, _ := call(t, app, "GET", "/không-có-tuyến-này", nil)
	if status != http.StatusNotFound {
		t.Errorf("tuyến lạ trả %d, mong 404", status)
	}
}

// TestStripPrefix canh phép bóc tiền tố: máy chủ gửi đường dẫn dưới bốn hình
// dạng, và cả bốn phải về cùng một tuyến.
func TestStripPrefix(t *testing.T) {
	for _, prefix := range hostPrefixes {
		if got := stripPrefix(prefix + "/keys"); got != "/keys" {
			t.Errorf("stripPrefix(%q) = %q, mong /keys", prefix+"/keys", got)
		}
	}
	if got := stripPrefix("/keys"); got != "/keys" {
		t.Errorf("đường dẫn trần bị đổi thành %q", got)
	}
	if got := stripPrefix(routePrefix); got != "/" {
		t.Errorf("đúng tiền tố phải về gốc, được %q", got)
	}
}

// ------------------------------------------------------------------ dụng cụ

func newTestApp(t *testing.T) *App {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("mở tệp dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &App{DB: db, StartedAt: store.Now(), InFlight: func() int { return 0 }}
}

// call gọi một tuyến và bóc vỏ trả lời về (mã HTTP, thân).
func call(t *testing.T, app *App, method, path string, body []byte) (int, []byte) {
	t.Helper()
	raw, errDispatch := app.Dispatch(method, path, body)
	if errDispatch != nil {
		t.Fatalf("%s %s: %v", method, path, errDispatch)
	}
	var env Envelope
	if errEnv := json.Unmarshal(raw, &env); errEnv != nil {
		t.Fatalf("%s %s: bóc vỏ: %v", method, path, errEnv)
	}
	if !env.OK {
		t.Fatalf("%s %s: vỏ lỗi %+v", method, path, env.Error)
	}
	var res hostResponse
	if errRes := json.Unmarshal(env.Result, &res); errRes != nil {
		t.Fatalf("%s %s: đọc trả lời: %v", method, path, errRes)
	}
	return res.StatusCode, res.Body
}

// seedRequest dựng một request đã chốt xong: tài khoản, key, hàng trạng thái,
// một dòng chốt và một lượt gọi.
func seedRequest(t *testing.T, db *store.DB) {
	t.Helper()
	now := store.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, errExec := db.SQL().Exec(query, args...); errExec != nil {
			t.Fatalf("dựng dữ liệu thử: %v", errExec)
		}
	}
	exec(`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u1','an','REF1',?)`, now)
	exec(`INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k1','u1','hash',X'00',X'00',?,?)`, now, now)
	exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
			started_at, finalized_at, outcome)
		VALUES ('r1','k1','u1','claude-opus-4','claude-opus-4',?,?,'ok')`, now, now)
	exec(`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model,
			auth_id, provider, uncached_input, cache_read, cache_write, output, reasoning,
			total_tokens, token_source, token_quality, cost_micro,
			charged_wallet_micro, charged_quota_micro_equiv, settled_at)
		VALUES ('r1','served','served','k1','u1','claude-opus-4','auth-1','anthropic',
			700,200,100,900,0,1900,'upstream','exact',4200,3000,1000,?)`, now)
	exec(`INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider, model,
			input, output, total, requested_at, received_at)
		VALUES ('r1','served','k1','auth-1','anthropic','claude-opus-4',1000,900,1900,?,?)`, now, now)
}
