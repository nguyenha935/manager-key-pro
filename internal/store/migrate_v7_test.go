package store

import (
	"path/filepath"
	"testing"
)

// migrateV7 dọn cờ billed sai do lỗi trộn đơn vị lúc settle hold nhiều cửa sổ.
// Nó chỉ được sửa hàng mà hạn mức THẬT SỰ đã bị trừ; hàng "phục vụ mà không thu
// được" phải để nguyên, vì đó là sự thật admin cần thấy, không phải thứ để
// migration che đi.
func TestMigrateV7RepairsOnlySettledRows(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "v7.db"))

	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u7', 'u7', 'user', 'active', 'ref7', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('k7', 'u7', 'hash7', x'00', x'00', 'sk-7', 'k', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}

	// Ba trường hợp, mỗi cái một reservation.
	type fixture struct {
		reqID      string
		resStatus  string
		resSource  string
		lineSettle int
		tokens     int64
		wantBilled int64
		why        string
	}
	fixtures := []fixture{
		{"req-ok", "settled", "key_quota", 1, 300, 1,
			"hold hạn mức đã settle, dòng gói đã settled → phải sửa thành billed=1"},
		{"req-released", "released", "key_quota", 0, 300, 0,
			"hold bị hoàn lại, chưa trừ gì → không được đóng dấu billed"},
		{"req-nolines", "settled", "key_quota", 0, 300, 0,
			"reservation settled nhưng không dòng gói nào settled → chưa trừ hạn mức"},
	}
	for _, f := range fixtures {
		if _, errExec := db.SQL().Exec(`INSERT INTO reservations
			(reservation_id, key_id, user_id, model, hold, source, status, created_at, key_package_id)
			VALUES (?, 'k7', 'u7', 'claude-opus-5', 1000, ?, ?, 1, 'kp7')`,
			f.reqID, f.resSource, f.resStatus); errExec != nil {
			t.Fatalf("seed reservation %s: %v", f.reqID, errExec)
		}
		if _, errExec := db.SQL().Exec(`INSERT INTO reservation_packages
			(reservation_id, key_package_id, dimension, amount, settled)
			VALUES (?, 'kp7', 'request', 1, ?)`, f.reqID, f.lineSettle); errExec != nil {
			t.Fatalf("seed reservation_packages %s: %v", f.reqID, errExec)
		}
		if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
			(key_id, user_id, provider, model, input_tokens, output_tokens, cost,
			 billed, status, created_at, request_id, ref_id)
			VALUES ('k7', 'u7', 'claude', 'claude-opus-5', ?, 1, 500, 0, 'ok', 1, ?, ?)`,
			f.tokens, f.reqID, "usage:"+f.reqID+":1"); errExec != nil {
			t.Fatalf("seed usage %s: %v", f.reqID, errExec)
		}
	}
	// Hàng không token (lượt lỗi): không bao giờ được đóng dấu billed.
	if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
		(key_id, user_id, provider, model, input_tokens, output_tokens, cost,
		 billed, status, created_at, request_id, ref_id)
		VALUES ('k7', 'u7', 'claude', 'claude-opus-5', 0, 0, 0, 0, 'failed', 1, 'req-ok', 'usage:req-ok:2')`); errExec != nil {
		t.Fatalf("seed failed usage: %v", errExec)
	}

	// Hạ version rồi chạy lại migration — đúng đường một DB v6 thật sẽ đi.
	if _, errExec := db.SQL().Exec(`UPDATE schema_meta SET version = 6 WHERE id = 1`); errExec != nil {
		t.Fatalf("ha version: %v", errExec)
	}
	if errMigrate := db.migrateV7(); errMigrate != nil {
		t.Fatalf("migrateV7: %v", errMigrate)
	}

	for _, f := range fixtures {
		var billed int64
		var source string
		if errRow := db.SQL().QueryRow(
			`SELECT billed, COALESCE(source,'') FROM usage_records
			  WHERE ref_id = ?`, "usage:"+f.reqID+":1").Scan(&billed, &source); errRow != nil {
			t.Fatalf("doc %s: %v", f.reqID, errRow)
		}
		if billed != f.wantBilled {
			t.Errorf("%s: billed = %d, muon %d — %s", f.reqID, billed, f.wantBilled, f.why)
		}
		if f.wantBilled == 1 && source != "key_quota" {
			t.Errorf("%s: source = %q, muon key_quota", f.reqID, source)
		}
	}

	var failedBilled int64
	if errRow := db.SQL().QueryRow(
		`SELECT billed FROM usage_records WHERE ref_id = 'usage:req-ok:2'`).Scan(&failedBilled); errRow != nil {
		t.Fatalf("doc hang loi: %v", errRow)
	}
	if failedBilled != 0 {
		t.Error("hang khong token bi dong dau billed")
	}

	// key_package_id được gán lại cho hàng đã sửa.
	var pkgID *string
	if errRow := db.SQL().QueryRow(
		`SELECT key_package_id FROM usage_records WHERE ref_id = 'usage:req-ok:1'`).Scan(&pkgID); errRow != nil {
		t.Fatalf("doc key_package_id: %v", errRow)
	}
	if pkgID == nil || *pkgID != "kp7" {
		t.Errorf("key_package_id = %v, muon kp7", pkgID)
	}

	// Chạy lại phải không đổi gì — migration nào cũng có thể bị gọi lại.
	before := count(t, db, `SELECT COUNT(1) FROM usage_records WHERE billed = 1`)
	if errAgain := db.migrateV7(); errAgain != nil {
		t.Fatalf("migrateV7 lan hai: %v", errAgain)
	}
	if after := count(t, db, `SELECT COUNT(1) FROM usage_records WHERE billed = 1`); after != before {
		t.Errorf("goi lan hai doi tu %d thanh %d hang billed", before, after)
	}

	var version int
	if errRow := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); errRow != nil {
		t.Fatalf("doc version: %v", errRow)
	}
	if version != 7 {
		t.Errorf("schema version = %d, muon 7", version)
	}
}
