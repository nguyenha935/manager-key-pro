package plugin

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// /cpa/auths phải THẬT SỰ phát ra log_success/log_failed.
//
// VÌ SAO TEST NÀY TỒN TẠI, và vì sao nó là test Go chứ không phải case webcheck:
//
// f002851 đổi bảng credential ở trang bảng giá sang đọc a.log_success/a.log_failed
// và hạ số phiên host xuống dòng phụ. Nhưng không dòng Go nào phát ra hai field
// đó — `git log --all -S log_success -- '*.go'` không có kết quả nào. Nên cột
// hiện 0 / 0 cho mọi hàng, kể cả credential 0 thành công trên 2.380 lượt.
//
// Webcheck vẫn 81/81 xanh suốt thời gian đó, vì fixture của nó tự tay điền
// log_success: 2186 (scripts/webcheck/admin_page_cases.js). Một cổng kiểm dựng
// dữ liệu giả cho chính mình thì không bao giờ bắt được "API không trả field
// này" — nó chỉ xác nhận UI vẽ đúng cái nó tự bịa. Chỗ đúng để chặn là ở đây,
// nơi gọi handler thật.
func TestCPAAuthsCarriesDurableAttemptCounts(t *testing.T) {
	bootTestApp(t)

	const credID = "openai-compatibility:probe:deadbeef"
	if errUpsert := app.db.UpstreamAccounts().Upsert(store.UpstreamAccount{
		ID: credID, Provider: "openai-compatibility", BaseURL: "https://probe.example.com",
		AccountType: "api-key", Source: "config", Status: "active",
		FirstSeen: store.Now(), LastSeen: store.Now(),
	}); errUpsert != nil {
		t.Fatalf("upsert credential: %v", errUpsert)
	}

	now := store.Now()
	seed := func(requestID string, attemptNo int, outcome string) {
		t.Helper()
		if _, errLog := app.db.SQL().Exec(
			`INSERT INTO request_logs (request_id, mode, created_at) VALUES (?, 'standard', ?)`,
			requestID, now); errLog != nil {
			t.Fatalf("seed request_logs: %v", errLog)
		}
		if _, errAttempt := app.db.SQL().Exec(`
			INSERT INTO request_attempts (request_id, attempt_no, upstream_account, outcome, created_at)
			VALUES (?, ?, ?, ?, ?)`, requestID, attemptNo, credID, outcome, now); errAttempt != nil {
			t.Fatalf("seed attempt: %v", errAttempt)
		}
	}
	seed("r1", 1, "succeeded")
	seed("r2", 1, "succeeded")
	seed("r3", 1, "failed")
	seed("r4", 1, "abandoned")

	status, body := mgmtCall(t, "GET", "/cpa/auths", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /cpa/auths tra %d: %v", status, body)
	}
	rows, ok := body["auths"].([]any)
	if !ok {
		t.Fatalf("khong co danh sach auths: %v", body["auths"])
	}
	var found map[string]any
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row != nil && row["id"] == credID {
			found = row
			break
		}
	}
	if found == nil {
		t.Fatalf("khong thay credential %s trong %d hang", credID, len(rows))
	}

	okCount, hasOK := found["log_success"]
	failCount, hasFail := found["log_failed"]
	if !hasOK || !hasFail {
		t.Fatalf("hang credential thieu log_success/log_failed — cot 'thanh cong / loi' se hien 0 / 0 cho moi credential: %v", found)
	}
	if okCount != float64(2) {
		t.Errorf("log_success = %v, muon 2", okCount)
	}
	// 'abandoned' là trạng thái sổ sách của plugin, không phải lỗi của credential.
	if failCount != float64(1) {
		t.Errorf("log_failed = %v, muon 1 (luot 'abandoned' khong duoc tinh)", failCount)
	}
}
