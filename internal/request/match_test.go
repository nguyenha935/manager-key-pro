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

// TestĐộTrễGọiLênKhôngLàmGhépNgượcHaiRequest dựng lại ĐÚNG hình dạng đã đo
// được trên máy thật, và nó là phép kiểm quyết định của luật xếp theo thứ tự.
//
// Hai request cùng key, cùng credential, mở cách nhau 374 mili giây, và giữa
// lúc mở với lúc máy chủ gọi lên nhà cung cấp có độ trễ 379 mili giây:
//
//	db88aad7  mở ...712626, gọi lên ...713005, chốt ...743185521
//	a75b6988  mở ...713000, gọi lên ...713384, chốt ...743565912
//
//	lượt 11318 nhận về ...743185438 → trước lúc db88aad7 chốt 83 ms
//	lượt 11319 nhận về ...743565809 → trước lúc a75b6988 chốt 103 ms
//
// Xếp theo lúc mở GẦN NHẤT thì lượt đầu rơi vào request mở SAU, vì 713005 cách
// 713000 đúng 5 mili giây còn cách 712626 tới 379. Trên màn hình thành: request
// đã xong báo không lượt nào, request đang chạy báo một lượt thành công, và
// mãi tới khi request kia xong thì lượt mới về đúng chỗ.
//
// Độ trễ ấy không phải ngoại lệ: đo trên 10.689 cặp, trung bình 3.458 mili
// giây, lớn nhất 59.783.
func TestĐộTrễGọiLênKhôngLàmGhépNgượcHaiRequest(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}

	const mởTrước, mởSau = int64(1_000_000), int64(1_000_374)
	const trễ = int64(379)
	dựngRequest(t, db, "req-truoc", "khoa-1", "cre-1", mởTrước)
	dựngRequest(t, db, "req-sau", "khoa-1", "cre-1", mởSau)

	bản := func(at int64) UsagePayload {
		var in UsagePayload
		in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
		in.Model = "deepseek-v4.1-flash"
		in.RequestedAt = fmt.Sprintf("%d", at)
		return in
	}

	// Lượt gọi của request mở TRƯỚC: nó tới sau lúc request mở SAU đã mở, nên
	// phép "gần nhất" trỏ nhầm đúng ở đây.
	at := mởTrước + trễ
	id, cách := e.match(bản(at), at)
	if id != "req-truoc" {
		t.Fatalf("lượt đầu ghép vào %q bằng %q, muốn req-truoc: độ trễ %d ms"+
			" đẩy mốc gọi lên qua sau lúc request kia mở", id, cách, trễ)
	}
	dựngLượt(t, db, id, "cre-1", false, at)

	// Lượt của request mở SAU.
	at = mởSau + trễ
	id, cách = e.match(bản(at), at)
	if id != "req-sau" {
		t.Errorf("lượt hai ghép vào %q bằng %q, muốn req-sau", id, cách)
	}
}

// TestRequestTreoNuotNhieuNhatMotLuot là vế an toàn của luật xếp theo thứ tự.
//
// Xếp theo thứ tự tới nghĩa là request cũ nhất được hỏi trước, nên một request
// treo chưa chốt đứng chắn đầu hàng. Luật "một request chỉ được phục vụ một
// lần" phải chặn nó lại sau đúng MỘT lượt, nếu không nó nuốt sạch.
func TestRequestTreoNuotNhieuNhatMotLuot(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}

	dựngRequest(t, db, "req-treo", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-that-1", "khoa-1", "cre-1", 1_001_000)
	dựngRequest(t, db, "req-that-2", "khoa-1", "cre-1", 1_001_100)

	bản := func(at int64) UsagePayload {
		var in UsagePayload
		in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
		in.Model = "claude-opus-5"
		in.RequestedAt = fmt.Sprintf("%d", at)
		return in
	}

	thấy := make([]string, 0, 3)
	for _, at := range []int64{1_001_200, 1_001_300, 1_001_400} {
		id, _ := e.match(bản(at), at)
		thấy = append(thấy, id)
		if id != "" {
			dựngLượt(t, db, id, "cre-1", false, at)
		}
	}

	đếm := map[string]int{}
	for _, id := range thấy {
		đếm[id]++
	}
	if đếm["req-treo"] > 1 {
		t.Fatalf("request treo nuốt %d lượt, chỉ được nuốt một: %v", đếm["req-treo"], thấy)
	}
	for _, id := range []string{"req-that-1", "req-that-2"} {
		if đếm[id] == 0 {
			t.Errorf("%s không nhận được lượt nào: %v", id, thấy)
		}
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
