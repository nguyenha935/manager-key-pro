package store

import "testing"

// TestNangCapV16LenV17 canh phép điền lại hai cột của lần tính cho hàng cũ.
//
// Luật phải chép đúng money.chargeOf, vì trần credential và trần gán trên key
// đọc hai cột này ngay sau khi nâng cấp: token nhân hệ số, dòng hoàn nguyên
// mang 0, và mỗi request đúng một lượt ở dòng tính tiền đầu tiên.
func TestNangCapV16LenV17(t *testing.T) {
	path := t.TempDir() + "/v16.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at)
			VALUES (?, 'k', 'u', 1)`, id); err != nil {
			t.Fatalf("dựng request %s: %v", id, err)
		}
	}
	// kind, request, khoá lượt, token tính giá được, token không phân loại, hệ
	// số, mốc chốt.
	for _, d := range []struct {
		req, key, kind         string
		billable, unclassified int64
		mult                   float64
		at                     int64
	}{
		{"r1", "served", "served", 1200, 0, 14, 10},
		// Dòng bị ngắt tới SAU dòng phục vụ: có token, không có lượt.
		{"r1", "a@1", "interrupted", 560, 0, 1.5, 20},
		{"r2", "served", "released", 0, 0, 3, 10},
		{"r2", "consumed", "consumed_no_output", 900, 0, 1, 30},
		// Dòng đầu chỉ có token không phân loại: không tính tiền, không mang
		// lượt; lượt thuộc về dòng tính tiền đầu tiên.
		{"r3", "a@0", "interrupted", 0, 40, 2, 5},
		{"r3", "served", "served", 100, 0, 0, 15},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
				uncached_input, unclassified, total_tokens, multiplier, settled_at)
			VALUES (?, ?, ?, 'k', 'u', ?, ?, ?, ?, ?)`,
			d.req, d.key, d.kind, d.billable, d.unclassified, d.billable+d.unclassified,
			d.mult, d.at); err != nil {
			t.Fatalf("dựng dòng chốt %s/%s: %v", d.req, d.key, err)
		}
	}
	for _, step := range []string{
		`ALTER TABLE settlements DROP COLUMN billed_tokens`,
		`ALTER TABLE settlements DROP COLUMN billed_requests`,
		`UPDATE schema_meta SET version = 16 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("hạ về v16 (%s): %v", step, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v16 lên v17: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	want := map[string][2]int64{
		"r1/served":   {16800, 1},
		"r1/a@1":      {840, 0},
		"r2/served":   {0, 0},
		"r2/consumed": {900, 1},
		"r3/a@0":      {80, 0},
		// Hệ số 0 tính như 1, cùng luật với money.
		"r3/served": {100, 1},
	}
	rows, err := db.SQL().Query(
		`SELECT request_id || '/' || attempt_key, billed_tokens, billed_requests FROM settlements`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var k string
		var tokens, requests int64
		if err := rows.Scan(&k, &tokens, &requests); err != nil {
			t.Fatal(err)
		}
		seen++
		if got := [2]int64{tokens, requests}; got != want[k] {
			t.Errorf("%s: token %d, lượt %d; muốn token %d, lượt %d", k, tokens, requests, want[k][0], want[k][1])
		}
	}
	if seen != len(want) {
		t.Fatalf("đọc được %d dòng chốt, muốn %d", seen, len(want))
	}
}
