package store

import "testing"

// TestMigrateV19RenamesRetiredAttemptCodes: mã đã bỏ phải biến mất ở CẢ HAI bảng.
//
// Vì sao có test này: v12/v13 đổi tên chúng chỉ trong request_logs. Chừng nào nhãn
// của request còn suy ra từ chính hàng log thì không ai thấy; từ Q51 nhãn nói theo
// LƯỢT CUỐI nên nó đọc request_attempts.error_code, và mã cũ leo ngược lên hàng
// log — đo được 16 hàng quay về 'model_disabled' sau vòng gán nhãn đầu tiên.
func TestMigrateV19RenamesRetiredAttemptCodes(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	seedLog(t, db, "req-md", "key-v19")
	registerAt(t, db, "req-md", "key-v19", "claude:apikey:v1", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET error_code = 'model_disabled'
		 WHERE request_id = 'req-md'`); errExec != nil {
		t.Fatalf("seed attempt: %v", errExec)
	}
	seedLog(t, db, "req-umd", "key-v19")
	registerAt(t, db, "req-umd", "key-v19", "claude:apikey:v2", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET error_code = 'upstream_model_disabled'
		 WHERE request_id = 'req-umd'`); errExec != nil {
		t.Fatalf("seed attempt 2: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET error_code = 'model_disabled' WHERE request_id = 'req-md'`); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if errMigrate := db.migrateV19(); errMigrate != nil {
		t.Fatalf("migrate v19: %v", errMigrate)
	}

	var leftover int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM request_attempts
		 WHERE error_code IN ('model_disabled','upstream_model_disabled')`).
		Scan(&leftover); errRow != nil {
		t.Fatalf("count attempts: %v", errRow)
	}
	if leftover != 0 {
		t.Errorf("còn %d lượt gọi mang mã đã bỏ", leftover)
	}
	var logLeftover int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM request_logs
		 WHERE error_code IN ('model_disabled','upstream_model_disabled')`).
		Scan(&logLeftover); errRow != nil {
		t.Fatalf("count logs: %v", errRow)
	}
	if logLeftover != 0 {
		t.Errorf("còn %d hàng log mang mã đã bỏ", logLeftover)
	}
	var renamed int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM request_attempts
		 WHERE error_code = 'upstream_model_rejected'`).Scan(&renamed); errRow != nil {
		t.Fatalf("count renamed: %v", errRow)
	}
	if renamed != 2 {
		t.Errorf("đổi được %d lượt, muốn 2", renamed)
	}
	// Chạy lại không đổi gì thêm (migration idempotent).
	if errAgain := db.migrateV19(); errAgain != nil {
		t.Fatalf("migrate v19 lần hai: %v", errAgain)
	}
}
