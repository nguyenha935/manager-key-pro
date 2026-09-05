package store

import (
	"path/filepath"
	"testing"
)

// no_tokens bị gắn cho request thật ra đã có kết quả: request.complete chạy
// TRƯỚC usage record cuối, nên lúc nó hỏi AnyOutputServed thì chưa lượt nào có
// token. v11 sửa nhãn theo request_attempts — nguồn giữ token của từng lượt.
func TestMigrateV11FixesNoTokensAgainstAttempts(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "v11.db"))
	seedKeyForLog(t, db, "k_v11", "u_v11")

	// served: bị gắn no_tokens nhưng có lượt sinh token → phải xoá nhãn.
	// empty:  succeeded, có attempt, không lượt nào sinh token, chưa nhãn → gắn.
	// intact: succeeded có token và không nhãn → v11 không được đụng.
	for _, row := range []struct {
		id, code, errType string
		tokens            int64
	}{
		{"r-served", "no_tokens", "empty", 191550},
		{"r-empty", "", "", 0},
		{"r-intact", "", "", 4200},
	} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, total_tokens, cost, error_code, error_type, created_at)
			VALUES (?, 'k_v11', 'standard', 'succeeded', ?, 962830, ?, ?, 1)`,
			row.id, row.tokens, nullIfEmpty(row.code), nullIfEmpty(row.errType)); errExec != nil {
			t.Fatalf("seed log %s: %v", row.id, errExec)
		}
	}
	// r-served: lượt 1 lỗi, lượt 2 sinh token — đúng hình retry của CPA.
	for _, a := range []struct {
		req    string
		tokens int64
		code   string
	}{
		{"r-served", 0, "upstream_failing"},
		{"r-served", 191550, ""},
		{"r-empty", 0, ""},
		{"r-intact", 4200, ""},
	} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_attempts
			(request_id, attempt_no, key_id, total_tokens, error_code, created_at)
			VALUES (?, (SELECT COALESCE(MAX(attempt_no),0)+1 FROM request_attempts WHERE request_id = ?),
			        'k_v11', ?, ?, 1)`,
			a.req, a.req, a.tokens, nullIfEmpty(a.code)); errExec != nil {
			t.Fatalf("seed attempt %s: %v", a.req, errExec)
		}
	}

	if errMigrate := db.migrateV11(); errMigrate != nil {
		t.Fatalf("migrateV11: %v", errMigrate)
	}

	read := func(id string) (code, errType string, tokens, cost int64) {
		t.Helper()
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(error_code,''), COALESCE(error_type,''), total_tokens, cost
			  FROM request_logs WHERE request_id = ?`, id).Scan(&code, &errType, &tokens, &cost); errRow != nil {
			t.Fatalf("read %s: %v", id, errRow)
		}
		return
	}

	code, errType, tokens, cost := read("r-served")
	if code != "" || errType != "" {
		t.Errorf("request đã có token vẫn mang nhãn: code=%q type=%q", code, errType)
	}
	// Chỉ sửa nhãn: tiền và token không đổi.
	if tokens != 191550 || cost != 962830 {
		t.Errorf("v11 đụng vào số liệu: tokens=%d cost=%d", tokens, cost)
	}

	if code, errType, _, _ = read("r-empty"); code != "no_tokens" || errType != "empty" {
		t.Errorf("request không lượt nào sinh token chưa được gắn nhãn: code=%q type=%q", code, errType)
	}
	if code, _, _, _ = read("r-intact"); code != "" {
		t.Errorf("request bình thường bị gắn nhãn: %q", code)
	}

	// Chạy lại không được đổi gì thêm.
	if errAgain := db.migrateV11(); errAgain != nil {
		t.Fatalf("migrateV11 lần hai: %v", errAgain)
	}
	if code, _, _, _ = read("r-served"); code != "" {
		t.Errorf("lần hai làm sai lại: %q", code)
	}
	var version int
	if errRow := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); errRow != nil {
		t.Fatalf("read version: %v", errRow)
	}
	if version < 11 {
		t.Errorf("schema chưa lên v11: %d", version)
	}
}
