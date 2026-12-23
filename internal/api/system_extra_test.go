package api

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

// seedAnalyticsNoise thêm đúng những thứ một màn hình thống kê KHÔNG được cộng:
// một lượt gọi nhà cung cấp với số token khổng lồ, và một request không có dòng
// chốt nào. Bản trước cộng từ những chỗ như thế, nên hai màn hình cạnh nhau nói
// hai con số.
//
// Kèm theo là một dòng chốt thứ hai của CÙNG request r1 — lượt bị ngắt giữa
// chừng vẫn có tiền riêng — vì đó là phần mà một phép cộng chỉ nhìn dòng 'served'
// sẽ bỏ sót.
func seedAnalyticsNoise(t *testing.T, db *store.DB) {
	t.Helper()
	now := store.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, errExec := db.SQL().Exec(query, args...); errExec != nil {
			t.Fatalf("dựng dữ liệu nhiễu: %v", errExec)
		}
	}
	exec(`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model,
			auth_id, provider, uncached_input, output, total_tokens, cost_micro,
			charged_wallet_micro, settled_at)
		VALUES ('r1','auth-2@1','interrupted','k1','u1','claude-opus-4','auth-2','anthropic',
			60,40,100,800,800,?)`, now)
	exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
			started_at, finalized_at, outcome)
		VALUES ('r2','k1','u1','claude-opus-4','claude-opus-4',?,?,'ok')`, now, now)
	exec(`INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider, model,
			input, output, total, requested_at, received_at)
		VALUES ('r2','served','k1','auth-9','anthropic','claude-opus-4',
			999000,999000,1998000,?,?)`, now+1, now+1)
}

// analyticsTotal gọi tuyến thống kê và trả tổng của đại lượng đang hỏi, cùng
// số nhóm tìm được.
func analyticsTotal(t *testing.T, app *App, metric string) (int64, int) {
	t.Helper()
	status, body := call(t, app, "GET", "/usage/analytics?range=1d&group=model&metric="+metric, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /usage/analytics metric=%s trả %d: %s", metric, status, body)
	}
	var out struct {
		BucketMs int64          `json:"bucket_ms"`
		Buckets  []usage.Bucket `json:"buckets"`
		Rows     []usage.Row    `json:"rows"`
		Totals   usage.Totals   `json:"totals"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời thống kê: %v", errBody)
	}
	if len(out.Buckets) != 24 {
		t.Fatalf("mong 24 mốc cho khoảng một ngày, có %d", len(out.Buckets))
	}

	// Tổng của các mốc phải bằng tổng của bảng: hai con số ra từ hai câu lệnh
	// trên cùng một bộ lọc, và lệch nhau nghĩa là một trong hai đã đánh rơi hàng.
	var summed int64
	for _, b := range out.Buckets {
		switch metric {
		case "credit":
			summed += b.Credit
		case "request":
			summed += b.Requests
		default:
			summed += b.Tokens
		}
	}
	var total int64
	switch metric {
	case "credit":
		total = out.Totals.Credit
	case "request":
		total = out.Totals.Requests
	default:
		total = out.Totals.Tokens
	}
	if summed != total {
		t.Errorf("tổng các mốc = %d, tổng của bảng = %d", summed, total)
	}
	return total, out.Totals.Groups
}

// TestAnalyticsTienVaTokenChiTuBangChotTien canh luật số liệu: tiền và token
// của biểu đồ đi ra từ bảng chốt tiền, không từ bảng lượt gọi.
//
// Số LƯỢT thì đếm trên bảng request, có chủ đích: một request bị chặn ngay ở
// cổng vào là một lượt có thật và một lỗi có thật, nhưng nó không có dòng chốt
// tiền nào. Đếm lượt trên bảng chốt tiền sẽ giấu mất đúng nhóm đáng nhìn nhất.
func TestAnalyticsTienVaTokenChiTuBangChotTien(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	seedAnalyticsNoise(t, app.DB)

	// 4200 của dòng đã phục vụ cộng 800 của lượt bị ngắt.
	if total, _ := analyticsTotal(t, app, "credit"); total != 5000 {
		t.Errorf("tiền = %d, mong 5000 (4200 dòng served + 800 dòng interrupted)", total)
	}
	// 1900 cộng 100. Con số 1.998.000 của bảng lượt gọi không được lọt vào.
	if total, _ := analyticsTotal(t, app, "token"); total != 2000 {
		t.Errorf("token = %d, mong 2000 (KHÔNG lấy từ bảng lượt gọi)", total)
	}
	// Hai request: một có dòng chốt, một không. Cả hai đều là lượt đã xảy ra.
	if total, _ := analyticsTotal(t, app, "request"); total != 2 {
		t.Errorf("số lượt = %d, mong 2 (đếm cả request không có dòng chốt)", total)
	}
}

// TestAnalyticsCotNgayTheoGioNguoiXem: trang quản trị gửi múi giờ của trình
// duyệt, và cột một ngày phải bắt đầu lúc 0 giờ của người xem.
func TestAnalyticsCotNgayTheoGioNguoiXem(t *testing.T) {
	app := newTestApp(t)
	for tz, đầuNgày := range map[string]string{"-420": "17:00", "": "00:00"} {
		_, body := call(t, app, "GET", "/usage/analytics?range=30d&tz="+tz, nil)
		var out struct {
			Buckets []usage.Bucket `json:"buckets"`
		}
		if err := json.Unmarshal(body, &out); err != nil || len(out.Buckets) != 31 {
			t.Fatalf("tz=%q: %d cột (lỗi %v), muốn 31", tz, len(out.Buckets), err)
		}
		if giờ := time.UnixMilli(out.Buckets[0].Start).UTC().Format("15:04"); giờ != đầuNgày {
			t.Errorf("tz=%q: cột bắt đầu lúc %s giờ UTC, muốn %s", tz, giờ, đầuNgày)
		}
	}
}

// TestAnalyticsRejectsUnknownParams canh bảng tra tham số: nó vừa là phép canh
// vừa là chỗ duy nhất biết tên cột, nên một tham số lạ phải ra 400 chứ không đi
// tới câu lệnh.
func TestAnalyticsRejectsUnknownParams(t *testing.T) {
	app := newTestApp(t)
	for _, query := range []string{
		"/usage/analytics?range=1y",
		"/usage/analytics?group=key_id",
		"/usage/analytics?metric=money",
	} {
		status, body := call(t, app, "GET", query, nil)
		if status != http.StatusBadRequest {
			t.Errorf("GET %s trả %d, mong 400: %s", query, status, body)
		}
	}
}

// TestLogsScrubKeepsSettlement canh việc làm sạch nội dung KHÔNG đụng tới dòng
// chốt tiền và không làm mất hàng request.
func TestLogsScrubKeepsSettlement(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	if _, errExec := app.DB.SQL().Exec(`
		INSERT INTO request_bodies (request_id, request_excerpt, response_excerpt, purge_after)
		VALUES ('r1','câu hỏi của khách','câu trả lời của model',?)`,
		store.Now()+dayMs); errExec != nil {
		t.Fatalf("dựng bản chụp nội dung: %v", errExec)
	}

	status, body := call(t, app, "PUT", "/logs?request_id=r1", nil)
	if status != http.StatusOK {
		t.Fatalf("PUT /logs trả %d: %s", status, body)
	}
	var out struct {
		Cleared bool `json:"cleared"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời làm sạch: %v", errBody)
	}
	if !out.Cleared {
		t.Error("báo không xoá gì, trong khi có bản chụp để xoá")
	}

	var request, response string
	if errRow := app.DB.SQL().QueryRow(
		`SELECT request_excerpt, response_excerpt FROM request_bodies WHERE request_id = 'r1'`).
		Scan(&request, &response); errRow != nil {
		t.Fatalf("đọc lại bản chụp: %v", errRow)
	}
	if request != "" || response != "" {
		t.Errorf("nội dung còn lại: %q / %q", request, response)
	}

	// Dòng chốt và hàng request phải nguyên vẹn. Đọc qua request_view, đúng bề
	// mặt mà mọi màn hình đọc.
	var requests, cost, charged int64
	if errRow := app.DB.SQL().QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(cost_micro),0), COALESCE(SUM(charged_micro),0)
		  FROM request_view WHERE request_id = 'r1'`).
		Scan(&requests, &cost, &charged); errRow != nil {
		t.Fatalf("đọc lại request_view: %v", errRow)
	}
	if requests != 1 {
		t.Errorf("còn %d hàng request, mong 1", requests)
	}
	if cost != 4200 || charged != 4000 {
		t.Errorf("tiền sau khi làm sạch = %d/%d, mong 4200/4000", cost, charged)
	}
}

// TestBackupIsReadable canh bản sao lưu: nó phải mở lại được bằng chính gói
// store, tức mang đúng phiên bản lược đồ và còn nguyên số đã chốt.
func TestBackupIsReadable(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)

	status, body := call(t, app, "GET", "/backup", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /backup trả %d: %s", status, body)
	}
	copyPath := filepath.Join(t.TempDir(), "backup.db")
	if errWrite := os.WriteFile(copyPath, body, 0o600); errWrite != nil {
		t.Fatalf("ghi bản sao lưu: %v", errWrite)
	}
	restored, errOpen := store.Open(copyPath)
	if errOpen != nil {
		t.Fatalf("mở lại bản sao lưu: %v", errOpen)
	}
	defer func() { _ = restored.Close() }()

	var cost int64
	if errRow := restored.SQL().QueryRow(
		`SELECT cost_micro FROM settlements WHERE request_id = 'r1' AND attempt_key = 'served'`).
		Scan(&cost); errRow != nil {
		t.Fatalf("đọc dòng chốt trong bản sao lưu: %v", errRow)
	}
	if cost != 4200 {
		t.Errorf("tiền trong bản sao lưu = %d, mong 4200", cost)
	}
}

// TestRestoreRejectsForeignSchema canh phép kiểm phiên bản: một tệp của bản cũ
// phải bị từ chối TRƯỚC khi có tệp nào được đặt xuống.
func TestRestoreRejectsForeignSchema(t *testing.T) {
	app := newTestApp(t)
	dbPath, errPath := dbFilePath(app)
	if errPath != nil {
		t.Fatalf("hỏi đường dẫn tệp dữ liệu: %v", errPath)
	}

	alien := filepath.Join(t.TempDir(), "alien.db")
	handle, errOpen := sql.Open("sqlite", "file:"+alien)
	if errOpen != nil {
		t.Fatalf("dựng tệp lạ: %v", errOpen)
	}
	for _, statement := range []string{
		`CREATE TABLE schema_meta (id INTEGER PRIMARY KEY CHECK (id = 1), version INTEGER NOT NULL)`,
		`INSERT INTO schema_meta (id, version) VALUES (1, 37)`,
	} {
		if _, errExec := handle.Exec(statement); errExec != nil {
			t.Fatalf("dựng tệp lạ: %v", errExec)
		}
	}
	if errClose := handle.Close(); errClose != nil {
		t.Fatalf("đóng tệp lạ: %v", errClose)
	}

	status, body := call(t, app, "POST", "/restore", restorePayload(t, alien))
	if status != http.StatusBadRequest {
		t.Fatalf("POST /restore trả %d, mong 400: %s", status, body)
	}
	// Không được để lại mảnh nào cạnh tệp đang dùng.
	for _, pattern := range []string{dbPath + ".restore-*", dbPath + ".restored-*"} {
		found, errGlob := filepath.Glob(pattern)
		if errGlob != nil {
			t.Fatalf("quét tệp còn lại: %v", errGlob)
		}
		if len(found) != 0 {
			t.Errorf("tệp bị từ chối vẫn để lại %v", found)
		}
	}
}

// TestRestoreNeverOverwritesLiveFile canh điều kiện sống còn: bản khôi phục đi
// vào một tệp MỚI cạnh tệp đang mở, và tệp đang mở vẫn đọc được sau đó.
func TestRestoreNeverOverwritesLiveFile(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	dbPath, errPath := dbFilePath(app)
	if errPath != nil {
		t.Fatalf("hỏi đường dẫn tệp dữ liệu: %v", errPath)
	}

	_, backup := call(t, app, "GET", "/backup", nil)
	source := filepath.Join(t.TempDir(), "source.db")
	if errWrite := os.WriteFile(source, backup, 0o600); errWrite != nil {
		t.Fatalf("ghi bản sao lưu: %v", errWrite)
	}

	status, body := call(t, app, "POST", "/restore", restorePayload(t, source))
	if status != http.StatusOK {
		t.Fatalf("POST /restore trả %d: %s", status, body)
	}
	var out struct {
		Path          string `json:"path"`
		SchemaVersion int    `json:"schema_version"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời khôi phục: %v", errBody)
	}
	if out.SchemaVersion != store.SchemaVersion {
		t.Errorf("phiên bản báo về = %d, mong %d", out.SchemaVersion, store.SchemaVersion)
	}
	if out.Path == dbPath {
		t.Fatal("bản khôi phục ghi đè chính tệp đang mở")
	}
	if _, errStat := os.Stat(out.Path); errStat != nil {
		t.Fatalf("tệp khôi phục không có ở %s: %v", out.Path, errStat)
	}
	// Tệp đang mở vẫn phục vụ được: không có gì bị thay dưới chân tiến trình.
	status, body = call(t, app, "GET", "/logs?request_id=r1", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /logs sau khi khôi phục trả %d: %s", status, body)
	}
}

// restorePayload đọc một tệp sqlite và bọc nó thành thân JSON của POST /restore.
func restorePayload(t *testing.T, path string) []byte {
	t.Helper()
	raw, errRead := os.ReadFile(path)
	if errRead != nil {
		t.Fatalf("đọc %s: %v", path, errRead)
	}
	body, errMarshal := json.Marshal(map[string]string{
		"data": base64.StdEncoding.EncodeToString(raw),
	})
	if errMarshal != nil {
		t.Fatalf("đóng gói thân yêu cầu: %v", errMarshal)
	}
	return body
}

// TestLogsConfigRoundTrip canh cấu hình ghi log: mức chung ghi vào ĐÚNG khoá mà
// đường request đọc, và mức riêng của key đặt được rồi gỡ được.
func TestLogsConfigRoundTrip(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)

	status, body := call(t, app, "POST", "/logs/config",
		[]byte(`{"global":"full","key_id":"k1","log_mode":"error_only"}`))
	if status != http.StatusOK {
		t.Fatalf("POST /logs/config trả %d: %s", status, body)
	}
	var stored string
	if errRow := app.DB.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, settingLogModeGlobal).Scan(&stored); errRow != nil {
		t.Fatalf("đọc khoá cài đặt %s: %v", settingLogModeGlobal, errRow)
	}
	if stored != logModeFull {
		t.Errorf("mức chung lưu = %q, mong %q", stored, logModeFull)
	}

	status, body = call(t, app, "GET", "/logs/config", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /logs/config trả %d: %s", status, body)
	}
	var out struct {
		Global string       `json:"global"`
		Keys   []keyLogMode `json:"keys"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc cấu hình ghi log: %v", errBody)
	}
	if out.Global != logModeFull {
		t.Errorf("mức chung đọc về = %q, mong %q", out.Global, logModeFull)
	}
	if len(out.Keys) != 1 || out.Keys[0].KeyID != "k1" || out.Keys[0].LogMode != logModeErrorOnly {
		t.Fatalf("mức riêng của key sai: %+v", out.Keys)
	}

	// Chuỗi rỗng đưa key về theo mức chung. Thiếu đường này thì key mắc kẹt.
	if status, body = call(t, app, "POST", "/logs/config",
		[]byte(`{"key_id":"k1","log_mode":""}`)); status != http.StatusOK {
		t.Fatalf("gỡ mức riêng trả %d: %s", status, body)
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc cấu hình ghi log: %v", errBody)
	}
	if len(out.Keys) != 0 {
		t.Errorf("còn %d key đặt riêng, mong 0", len(out.Keys))
	}

	if status, _ = call(t, app, "POST", "/logs/config", []byte(`{"global":"verbose"}`)); status != http.StatusBadRequest {
		t.Errorf("chế độ lạ trả %d, mong 400", status)
	}
}

// TestReferralConfigUsesSharedKeys canh cấu hình giới thiệu đi vào ĐÚNG các khoá
// mà đường nạp tiền đọc. Ghi sang khoá khác thì màn hình và đường tính hoa hồng
// đọc hai cấu hình khác nhau, và không ai nhìn ra được điều đó.
func TestReferralConfigUsesSharedKeys(t *testing.T) {
	app := newTestApp(t)
	status, body := call(t, app, "POST", "/referral/config",
		[]byte(`{"referral_mode":"percent","referral_tiers":[10,5],
			"referral_fixed_credit":0,"referral_qualify_recharge":1000000}`))
	if status != http.StatusOK {
		t.Fatalf("POST /referral/config trả %d: %s", status, body)
	}
	cfg, errCfg := referralConfig(app)
	if errCfg != nil {
		t.Fatalf("đọc lại cấu hình qua đường nạp tiền: %v", errCfg)
	}
	if cfg.Mode != "percent" || len(cfg.Tiers) != 2 || cfg.Tiers[0] != 10 || cfg.Tiers[1] != 5 {
		t.Errorf("cấu hình đọc về = %+v", cfg)
	}
	if cfg.QualifyRecharge != 1000000 {
		t.Errorf("ngưỡng mở thưởng = %d, mong 1000000", cfg.QualifyRecharge)
	}
	if status, _ = call(t, app, "POST", "/referral/config",
		[]byte(`{"referral_mode":"percent","referral_tiers":[150]}`)); status != http.StatusBadRequest {
		t.Errorf("phần trăm quá 100 trả %d, mong 400", status)
	}
}

// TestKeysRenewMovesRealQuota canh đường gia hạn: nó phải dời hạn của key, dời
// hạn dùng của gói được chỉ đích danh, và nạp vào ĐÚNG dòng hạn mức mà cổng chặn
// đọc — chứ không phải vào một cột không ai đọc, như bản trước.
//
// Hạn key và hạn gói là HAI con số (người vận hành chốt 2026-10-05): bản trước đặt hạn gói
// trọn đời bằng đúng hạn key, và test này từng ghim đúng điều đó. Nay hai con
// số được dời bằng hai số ngày khác nhau để thấy chúng không dính nhau.
func TestKeysRenewMovesRealQuota(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	if _, errExec := app.DB.SQL().Exec(
		`UPDATE keys SET expires_at = ?, status = 'expired' WHERE id = 'k1'`,
		now-dayMs); errExec != nil {
		t.Fatalf("đặt key hết hạn: %v", errExec)
	}
	if _, errExec := app.DB.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode,
			dimension, total_amount, used_amount, window_hours, valid_until, status,
			created_at, updated_at)
		VALUES ('kp1','k1','u1','grp1',100,'lifetime','credit',1000,1000,0,?,'exhausted',?,?)`,
		now-dayMs, now, now); errExec != nil {
		t.Fatalf("gắn gói cạn: %v", errExec)
	}

	status, body := call(t, app, "POST", "/keys/renew",
		[]byte(`{"key_id":"k1","extend_days":30,"replenish":[{"id":"kp1","amount":500}],
			"extend_plans":[{"group_id":"grp1","days":7}]}`))
	if status != http.StatusOK {
		t.Fatalf("POST /keys/renew trả %d: %s", status, body)
	}

	var (
		expires   int64
		keyStatus string
	)
	if errRow := app.DB.SQL().QueryRow(
		`SELECT expires_at, status FROM keys WHERE id = 'k1'`).Scan(&expires, &keyStatus); errRow != nil {
		t.Fatalf("đọc lại key: %v", errRow)
	}
	if expires <= now {
		t.Errorf("hạn key = %d, mong lớn hơn %d", expires, now)
	}
	if keyStatus != "active" {
		t.Errorf("trạng thái key = %q, mong active", keyStatus)
	}

	var (
		total, used, validUntil int64
		lineStatus              string
	)
	if errRow := app.DB.SQL().QueryRow(`
		SELECT total_amount, used_amount, valid_until, status FROM key_packages WHERE id = 'kp1'`).
		Scan(&total, &used, &validUntil, &lineStatus); errRow != nil {
		t.Fatalf("đọc lại dòng hạn mức: %v", errRow)
	}
	if total != 1500 || used != 1000 {
		t.Errorf("hạn mức sau gia hạn = %d/%d, mong 1500/1000", used, total)
	}
	// Gói đã quá hạn nên 7 ngày cộng từ lúc gia hạn, không cộng vào mốc đã qua.
	if validUntil < now+7*dayMs || validUntil > store.Now()+7*dayMs {
		t.Errorf("hạn dùng gói = %d, mong khoảng bây giờ + 7 ngày (%d)", validUntil, now+7*dayMs)
	}
	if lineStatus != "active" {
		t.Errorf("trạng thái dòng = %q, mong active sau khi nạp thêm", lineStatus)
	}

	// Mọi lần dịch hạn mức phải để lại dấu ở sổ, nếu không thì câu hỏi "hạn mức
	// này ở đâu ra" chỉ còn cách suy từ log.
	var ledger int64
	if errRow := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM quota_ledger WHERE key_package_id = 'kp1'`).Scan(&ledger); errRow != nil {
		t.Fatalf("đếm sổ hạn mức: %v", errRow)
	}
	if ledger < 2 {
		t.Errorf("sổ hạn mức có %d dòng, mong ít nhất 2 (dời hạn chót và nạp thêm)", ledger)
	}

	// Dời riêng hạn key thì hạn gói đứng yên.
	if status, body = call(t, app, "POST", "/keys/renew",
		[]byte(`{"key_id":"k1","extend_days":10}`)); status != http.StatusOK {
		t.Fatalf("dời riêng hạn key trả %d: %s", status, body)
	}
	var validAfter int64
	if errRow := app.DB.SQL().QueryRow(
		`SELECT valid_until FROM key_packages WHERE id = 'kp1'`).Scan(&validAfter); errRow != nil {
		t.Fatalf("đọc lại hạn dùng gói: %v", errRow)
	}
	if validAfter != validUntil {
		t.Errorf("dời hạn key mà hạn gói đổi %d -> %d", validUntil, validAfter)
	}

	// Ba lời dời hạn gói vô nghĩa bị từ chối trước khi ghi gì.
	if _, errExec := app.DB.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode,
			dimension, total_amount, used_amount, window_hours, cycle_start, cycle_end,
			valid_until, status, created_at, updated_at)
		VALUES ('kp2','k1','u1','grp2',200,'rolling','request',10,0,24,?,?,-1,'active',?,?)`,
		now, now+24*3600*1000, now, now); errExec != nil {
		t.Fatalf("gắn gói không hạn: %v", errExec)
	}
	for _, sai := range []string{
		`{"key_id":"k1","extend_plans":[{"group_id":"grp2","days":3}]}`,
		`{"key_id":"k1","extend_plans":[{"group_id":"grp-lạ","days":3}]}`,
		`{"key_id":"k1","extend_plans":[{"group_id":"grp1","days":0}]}`,
	} {
		if status, _ = call(t, app, "POST", "/keys/renew", []byte(sai)); status != http.StatusBadRequest {
			t.Errorf("%s trả %d, mong 400", sai, status)
		}
	}

	// Dòng của key khác không được chạm tới qua một id gõ nhầm.
	if status, _ = call(t, app, "POST", "/keys/renew",
		[]byte(`{"key_id":"k1","replenish":[{"id":"kp-lạ","amount":10}]}`)); status != http.StatusBadRequest {
		t.Errorf("id dòng lạ trả %d, mong 400", status)
	}
}

// TestBackupLonNamLaiTrenMayChu: bản chụp vượt trần không đi qua bộ nhớ của CPA
// mà nằm lại cạnh tệp dữ liệu, và câu trả lời nói nó ở đâu.
func TestBackupLonNamLaiTrenMayChu(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	cũ := maxTảiVề
	maxTảiVề = 1
	t.Cleanup(func() { maxTảiVề = cũ })

	status, body := call(t, app, "GET", "/backup", nil)
	var out struct {
		Path    string `json:"path"`
		Bytes   int64  `json:"bytes"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &out); status != http.StatusOK || err != nil {
		t.Fatalf("GET /backup trả %d, %v: %.200s", status, err, body)
	}
	tệp, err := os.Stat(out.Path)
	if err != nil || tệp.Size() != out.Bytes || out.Message == "" {
		t.Fatalf("câu trả lời %+v không khớp tệp trên đĩa: %v", out, err)
	}
	if runtime.GOOS != "windows" && tệp.Mode().Perm() != 0o600 {
		t.Errorf("bản sao lưu có quyền %v, muốn 0600: nó mang băm key và số dư", tệp.Mode().Perm())
	}
	db, err := store.Open(out.Path)
	if err != nil {
		t.Fatalf("mở bản sao lưu: %v", err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err = db.SQL().QueryRow(`SELECT COUNT(*) FROM settlements`).Scan(&n); err != nil || n == 0 {
		t.Errorf("bản sao lưu thiếu dòng chốt: %d, %v", n, err)
	}
	if còn, _ := filepath.Glob(out.Path[:strings.LastIndex(out.Path, ".backup-")] + "*.tmp"); len(còn) != 0 {
		t.Errorf("còn tệp tạm: %v", còn)
	}
}

// TestBackupDonManhCuaLanChupDut: CPA bị dừng giữa lúc chụp thì để lại một mảnh cỡ cả cơ
// sở dữ liệu. Lần chụp sau dọn nó, chứ mỗi lần dừng như vậy không mất thêm một mảnh.
func TestBackupDonManhCuaLanChupDut(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	db, err := dbFilePath(app)
	if err != nil {
		t.Fatal(err)
	}
	for _, tệp := range []string{".backup.tmp", ".backup.tmp-journal"} {
		if err = os.WriteFile(db+tệp, make([]byte, 5<<20), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	status, body := call(t, app, "GET", "/backup", nil)
	if status != http.StatusOK || !bytes.HasPrefix(body, sqliteMagic) {
		t.Fatalf("GET /backup trả %d: %.200s", status, body)
	}
	còn, err := filepath.Glob(db + "*")
	if err != nil {
		t.Fatal(err)
	}
	for _, tệp := range còn {
		if đuôi := strings.TrimPrefix(tệp, db); đuôi != "" && đuôi != "-wal" && đuôi != "-shm" {
			t.Errorf("còn tệp %s cạnh tệp dữ liệu", đuôi)
		}
	}
}

// TestRestoreNhanBanCuHon: bản sao lưu của một bản plugin cũ hơn vẫn nhận, vì
// lần mở kế tiếp tự nâng lược đồ của nó.
func TestRestoreNhanBanCuHon(t *testing.T) {
	app := newTestApp(t)
	_, backup := call(t, app, "GET", "/backup", nil)
	nguồn := filepath.Join(t.TempDir(), "cu.db")
	if err := os.WriteFile(nguồn, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := sql.Open("sqlite", "file:"+nguồn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Exec(`UPDATE schema_meta SET version = ?`, store.SchemaVersion-1); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if status, body := call(t, app, "POST", "/restore", restorePayload(t, nguồn)); status != http.StatusOK {
		t.Fatalf("bản sao lưu cũ hơn một bậc bị từ chối %d: %s", status, body)
	}
}

// TestBackupMotLuotMoiLuc: bấm hai lần không tạo hai bản chụp chồng nhau.
func TestBackupMotLuotMoiLuc(t *testing.T) {
	app := newTestApp(t)
	đangSaoLưu.Lock()
	status, body := call(t, app, "GET", "/backup", nil)
	đangSaoLưu.Unlock()
	if status == http.StatusOK || !strings.Contains(string(body), "đang chạy") {
		t.Fatalf("lượt thứ hai trả %d: %.200s", status, body)
	}
	if status, _ = call(t, app, "GET", "/backup", nil); status != http.StatusOK {
		t.Fatalf("lượt sau khi xong trả %d", status)
	}
}

// TestGiaHanHongKhongDoiGi: dòng nạp thêm bị từ chối thì hạn key và hạn gói đứng
// yên. Bản trước đã dời chúng rồi mới báo lỗi, nên mỗi lần sửa số bấm lại là dời
// thêm một lần.
func TestGiaHanHongKhongDoiGi(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	hạn := now + 5*dayMs
	if _, err := app.DB.SQL().Exec(`UPDATE keys SET expires_at = ? WHERE id = 'k1'`, hạn); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode,
			dimension, total_amount, used_amount, window_hours, valid_until, status, created_at, updated_at)
		VALUES ('kp1','k1','u1','grp1',100,'lifetime','credit',1000,900,0,?,'active',?,?)`, hạn, now, now); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, app, "POST", "/keys/renew", []byte(`{"key_id":"k1","extend_days":30,
		"extend_plans":[{"group_id":"grp1","days":30}],"replenish":[{"id":"kp1","amount":-500}]}`))
	if status != http.StatusConflict {
		t.Fatalf("hạ trần xuống dưới phần đã dùng trả %d: %s", status, body)
	}
	var hạnKey, hạnGói, sổ int64
	if err := app.DB.SQL().QueryRow(`SELECT k.expires_at, p.valid_until, (SELECT COUNT(*) FROM quota_ledger)
		FROM keys k JOIN key_packages p ON p.key_id = k.id WHERE k.id = 'k1'`).Scan(&hạnKey, &hạnGói, &sổ); err != nil {
		t.Fatal(err)
	}
	if hạnKey != hạn || hạnGói != hạn || sổ != 0 {
		t.Errorf("gia hạn hỏng mà hạn key dời %d ms, hạn gói dời %d ms, sổ có %d dòng", hạnKey-hạn, hạnGói-hạn, sổ)
	}
}

// TestDatHanMoiThiKeyChayLai: key đã mang dấu 'expired' mà được đặt hạn mới, hay
// bỏ hạn, thì chạy lại ngay ở MỌI đường đổi hạn. Key bị tắt thì vẫn tắt.
func TestDatHanMoiThiKeyChayLai(t *testing.T) {
	now := store.Now()
	xa := strconv.FormatInt(now+30*dayMs, 10)
	for tên, ca := range map[string]struct {
		đường, thân, trước string
		hạn                int64
		sau                string
	}{
		"tab Giới hạn, hạn mới":      {"/keys/update", `{"id":"k1","expires_at":` + xa + `}`, "expired", now - dayMs, "active"},
		"tab Giới hạn, bỏ hạn":       {"/keys/update", `{"id":"k1","expires_at":-1}`, "expired", now - dayMs, "active"},
		"tab Giới hạn, hạn đã qua":   {"/keys/update", `{"id":"k1","expires_at":1}`, "active", -1, "expired"},
		"key bị tắt vẫn tắt":         {"/keys/update", `{"id":"k1","expires_at":` + xa + `}`, "disabled", now - dayMs, "disabled"},
		"Gia hạn, key đã bỏ hạn":     {"/keys/renew", `{"key_id":"k1","extend_days":7}`, "expired", -1, "active"},
		"Gia hạn, key quá hạn":       {"/keys/renew", `{"key_id":"k1","extend_days":7}`, "expired", now - dayMs, "active"},
		"Gia hạn, đặt hạn trực tiếp": {"/keys/renew", `{"key_id":"k1","expires_at":` + xa + `}`, "expired", now - dayMs, "active"},
	} {
		t.Run(tên, func(t *testing.T) {
			app := newTestApp(t)
			seedRequest(t, app.DB)
			if _, err := app.DB.SQL().Exec(`UPDATE keys SET status = ?, expires_at = ? WHERE id = 'k1'`, ca.trước, ca.hạn); err != nil {
				t.Fatal(err)
			}
			if status, body := call(t, app, "POST", ca.đường, []byte(ca.thân)); status != http.StatusOK {
				t.Fatalf("trả %d: %s", status, body)
			}
			var sau string
			if err := app.DB.SQL().QueryRow(`SELECT status FROM keys WHERE id = 'k1'`).Scan(&sau); err != nil {
				t.Fatal(err)
			}
			if sau != ca.sau {
				t.Errorf("trạng thái %q, muốn %q", sau, ca.sau)
			}
		})
	}
}
