package pricing

import "testing"

// TestPhanKhongCongDemTheoTungModel canh hai cột "đã phục vụ không công" của
// danh sách chưa có giá sau khi gộp thành một câu đếm theo model: mỗi model
// nhận đúng phần của nó, và chỉ lượt có xuất xứ unpriced-free được đếm.
func TestPhanKhongCongDemTheoTungModel(t *testing.T) {
	db := newDB(t)
	putHostModel(t, db, "bao-an")
	putHostModel(t, db, "muse-image")
	putHostModel(t, db, "qwen4-fable")

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL().Exec(query, args...); err != nil {
			t.Fatalf("dựng dữ liệu thử: %v", err)
		}
	}
	exec(`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u1','an','REF1',1)`)
	exec(`INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k1','u1','hash',X'00',X'00',1,1)`)

	free := `{"origin":"` + OriginUnpricedFree + `"}`
	for i, r := range []struct {
		model, rate string
		tokens      int64
	}{
		{"bao-an", free, 100},
		{"bao-an", free, 50},
		{"bao-an", `{"origin":"admin"}`, 999},
		{"muse-image", free, 7},
	} {
		id := "r" + string(rune('a'+i))
		exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved, started_at)
			VALUES (?, 'k1', 'u1', ?, ?, 1)`, id, r.model, r.model)
		exec(`INSERT INTO settlements (request_id, attempt_key, kind, key_id,
				user_id, model, total_tokens, rate_json, settled_at)
			VALUES (?, 'served', 'served', 'k1', 'u1', ?, ?, ?, 1)`, id, r.model, r.tokens, r.rate)
	}

	rows, errUnpriced := Unpriced(db)
	if errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}
	for _, c := range []struct {
		model            string
		requests, tokens int64
	}{
		{"bao-an", 2, 150},
		{"muse-image", 1, 7},
		{"qwen4-fable", 0, 0},
	} {
		row, found := rowOf(rows, c.model)
		if !found {
			t.Fatalf("%s không hiện trong danh sách chưa có giá: %+v", c.model, rows)
		}
		if row.FreeRequests != c.requests || row.FreeTokens != c.tokens {
			t.Errorf("%s: không công %d lượt / %d token, mong %d / %d",
				c.model, row.FreeRequests, row.FreeTokens, c.requests, c.tokens)
		}
	}
}
