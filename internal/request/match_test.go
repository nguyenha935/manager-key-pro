package request

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// MỘT REQUEST CHỈ ĐƯỢC PHỤC VỤ MỘT LẦN.
//
// Đo trên dữ liệu thật: 225 request có từ hai lượt THÀNH CÔNG trở lên, và cả
// 225 đều trên cùng một credential. Chúng là lời gọi thật của những request
// KHÁC bị gom sang, chứng minh bằng latency riêng của từng lượt: 56.012 với
// 5.951 và 26.443 mili giây trên cùng một dòng log. Hệ quả đối xứng là dòng
// nhận thêm báo hai ba lượt còn dòng bị lấy báo không lượt nào.
func TestBáoCáoThànhCôngKhôngGhépVàoRequestĐãPhụcVụ(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}

	// Hai request của CÙNG một key, chạy song song, cùng chọn một credential.
	// Đây đúng là hình dạng đã gây lỗi trên máy thật.
	dựngRequest(t, db, "req-som", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-muon", "khoa-1", "cre-1", 1_000_400)

	bản := func(failed bool, at int64) UsagePayload {
		var in UsagePayload
		in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
		in.Model, in.Failed = "claude-opus-5", failed
		in.RequestedAt = fmt.Sprintf("%d", at)
		return in
	}

	// Báo cáo thành công thứ nhất: ghép vào request gần nhất, như trước.
	id, cách := e.match(bản(false, 1_000_100), 1_000_100)
	if id != "req-som" || cách != "auth_id" {
		t.Fatalf("lượt đầu ghép vào %q bằng %q, muốn req-som bằng auth_id", id, cách)
	}
	dựngLượt(t, db, id, "cre-1", false, 1_000_100)

	// Báo cáo thành công thứ hai: req-som ĐÃ được phục vụ, nên nó không thể là
	// chủ của báo cáo này. Phải sang req-muon.
	id, cách = e.match(bản(false, 1_000_500), 1_000_500)
	if id != "req-muon" {
		t.Errorf("lượt hai ghép vào %q bằng %q, muốn req-muon: một request"+
			" không được phục vụ hai lần", id, cách)
	}
}

// Nhiều báo cáo HỎNG trên một request là chuyện thường, không phải ghép sai:
// một request hỏng vài credential rồi mới được phục vụ. Luật trên không được
// đụng tới chúng.
func TestNhiềuBáoCáoHỏngVẫnGhépVàoCùngRequest(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)

	bản := func(at int64) UsagePayload {
		var in UsagePayload
		in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
		in.Model, in.Failed = "claude-opus-5", true
		in.RequestedAt = fmt.Sprintf("%d", at)
		return in
	}
	dựngLượt(t, db, "req-mot", "cre-1", true, 1_000_050)
	if id, _ := e.match(bản(1_000_100), 1_000_100); id != "req-mot" {
		t.Errorf("báo cáo hỏng thứ hai ghép vào %q, muốn req-mot", id)
	}
	// Kể cả khi đã có một lượt THÀNH CÔNG: một lượt hỏng sau đó vẫn là bằng
	// chứng của chính request ấy.
	dựngLượt(t, db, "req-mot", "cre-1", false, 1_000_200)
	if id, _ := e.match(bản(1_000_300), 1_000_300); id != "req-mot" {
		t.Errorf("báo cáo hỏng sau khi đã phục vụ ghép vào %q, muốn req-mot", id)
	}
}

// Không còn request nào chưa phục vụ thì vẫn phải ghép, nhưng ghi bằng một tên
// KHÁC, để đếm được bao nhiêu lượt còn phải đoán. Máy chủ không gửi định danh
// request nên con số ấy chỉ về không khi có một bản vá máy chủ gửi nó.
func TestHếtCandidateThìGhiTênCáchGhépKhác(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)
	dựngLượt(t, db, "req-mot", "cre-1", false, 1_000_100)

	var in UsagePayload
	in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
	in.Model = "claude-opus-5"
	in.RequestedAt = "1000200"
	id, cách := e.match(in, 1_000_200)
	if id != "req-mot" {
		t.Fatalf("ghép vào %q, muốn vẫn giữ req-mot chứ không đánh mất bằng chứng", id)
	}
	if cách != "auth_id_guessed" {
		t.Errorf("cách ghép = %q, muốn một tên nói rõ đây là lượt còn phải đoán", cách)
	}
}

func dựngRequest(t *testing.T, db *store.DB, id, keyID, authID string, startedAt int64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, started_at,
			source_format, model_resolved, selected_auth_id, auth_provider)
		VALUES (?, ?, 'u', 'chat', ?, 'claude', 'claude-opus-5', ?, 'claude')`,
		id, keyID, startedAt, authID); err != nil {
		t.Fatalf("dựng request %s: %v", id, err)
	}
}

func dựngLượt(t *testing.T, db *store.DB, requestID, authID string, failed bool, at int64) {
	t.Helper()
	f := 0
	if failed {
		f = 1
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider,
			failed, requested_at, received_at)
		VALUES (?, ?, 'khoa-1', ?, 'claude', ?, ?, ?)`,
		requestID, fmt.Sprintf("%s@%d", authID, at), authID, f, at, at); err != nil {
		t.Fatalf("dựng lượt cho %s: %v", requestID, err)
	}
}
