package request

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// MỘT REQUEST CHỈ ĐƯỢC PHỤC VỤ MỘT LẦN, và luật ấy là thứ gỡ thế mơ hồ.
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

	// Báo cáo thành công thứ nhất: HAI request cùng chờ nên không đoán, để mồ
	// côi. Lúc request chốt nó tự nhận lượt của mình bằng mốc kết thúc.
	id, cách := ghép(e, bản(false, 1_000_100), 1_000_100)
	if id != "" {
		t.Fatalf("lượt đầu ghép vào %q bằng %q: hai request cùng chờ thì không"+
			" được đoán", id, cách)
	}

	// req-som đã được phục vụ, ghi thẳng vào để dựng lại trạng thái sau khi nó
	// nhận lượt của mình lúc chốt.
	dựngLượt(t, db, "req-som", "cre-1", false, 1_000_100)

	// Báo cáo thành công thứ hai: req-som KHÔNG còn là candidate, nên chỉ còn
	// đúng một request chờ và phép ghép lại chắc chắn. Đây chính là luật một
	// request chỉ được phục vụ một lần, và nó là thứ gỡ được thế mơ hồ.
	id, cách = ghép(e, bản(false, 1_000_500), 1_000_500)
	if id != "req-muon" || cách != "auth_id" {
		t.Errorf("lượt hai ghép vào %q bằng %q, muốn req-muon bằng auth_id:"+
			" một request không được phục vụ hai lần", id, cách)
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
	if id, _ := ghép(e, bản(1_000_100), 1_000_100); id != "req-mot" {
		t.Errorf("báo cáo hỏng thứ hai ghép vào %q, muốn req-mot", id)
	}
	// Kể cả khi đã có một lượt THÀNH CÔNG: một lượt hỏng sau đó vẫn là bằng
	// chứng của chính request ấy.
	dựngLượt(t, db, "req-mot", "cre-1", false, 1_000_200)
	if id, _ := ghép(e, bản(1_000_300), 1_000_300); id != "req-mot" {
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
	id, cách := ghép(e, in, 1_000_200)
	if id != "req-mot" {
		t.Fatalf("ghép vào %q, muốn vẫn giữ req-mot chứ không đánh mất bằng chứng", id)
	}
	if cách != "auth_id_guessed" {
		t.Errorf("cách ghép = %q, muốn một tên nói rõ đây là lượt còn phải đoán", cách)
	}
}

// KHI CÓ TỪ HAI REQUEST TRỞ LÊN CÙNG CHỜ, KHÔNG ĐOÁN NỮA.
//
// Mốc mở không nói được gì: giữa lúc request mở và lúc máy chủ gọi lên nhà cung
// cấp có độ trễ trung bình 3.458 mili giây, lớn nhất 59.783. Đã thử hai cách
// xếp theo mốc mở và cả hai đều sai trên dữ liệu thật — "gần nhất" trỏ sang
// request mở sau, "thứ tự tới" trỏ sang request mở sớm nhất còn đang chạy.
//
// Nên ở đây chỉ nhận khi CHẮC CHẮN. Mơ hồ thì để mồ côi, và lúc request chốt
// nó tự nhận lượt của mình.
func TestHaiRequestCungChoThiKhongDoan(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-hai", "khoa-1", "cre-1", 1_000_400)

	var in UsagePayload
	in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
	in.Model = "claude-opus-5"
	in.RequestedAt = fmt.Sprintf("%d", 1_000_500)

	id, cách := ghép(e, in, 1_000_500)
	if id != "" {
		t.Fatalf("ghép vào %q bằng %q: hai request cùng chờ thì không được đoán,"+
			" phải để mồ côi cho đường nhận-lúc-chốt", id, cách)
	}
}

// Đúng MỘT request chờ thì vẫn ghép ngay: không có gì mơ hồ để mà đợi.
func TestMotRequestChoThiGhepNgay(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)

	var in UsagePayload
	in.APIKey, in.AuthID, in.Provider = "khoa-1", "cre-1", "claude"
	in.Model = "claude-opus-5"
	in.RequestedAt = fmt.Sprintf("%d", 1_000_500)

	id, cách := ghép(e, in, 1_000_500)
	if id != "req-mot" || cách != "auth_id" {
		t.Fatalf("ghép vào %q bằng %q, muốn req-mot bằng auth_id", id, cách)
	}
}

// ghép gọi e.match và trả hai trường mà các phép kiểm ở đây hỏi.
func ghép(e *Engine, in UsagePayload, at int64) (string, string) {
	kq := e.match(in, at)
	return kq.RequestID, kq.Method
}

func dựngRequest(t *testing.T, db *store.DB, id, keyID, authID string, startedAt int64) {
	t.Helper()
	dựngKey(t, db, keyID)
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, started_at,
			source_format, model_resolved, selected_auth_id, auth_provider)
		VALUES (?, ?, 'u', 'chat', ?, 'claude', 'claude-opus-5', ?, 'claude')`,
		id, keyID, startedAt, authID); err != nil {
		t.Fatalf("dựng request %s: %v", id, err)
	}
}

// dựngKey tạo key cho request. Trên máy thật request chỉ mở được khi key có
// trong bảng keys, và đường usage dựa vào đúng điều đó để nhận ra key của MKP
// (xem làKeyMKP): bản ghi mang key không có trong bảng thì bị che key.
func dựngKey(t *testing.T, db *store.DB, keyID string) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO users (id, username, referral_code, created_at) VALUES ('u', 'u', 'ref-u', 0)
		ON CONFLICT(id) DO NOTHING`); err != nil {
		t.Fatalf("dựng người dùng: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES (?, 'u', ?, x'00', x'00', 0, 0)
		ON CONFLICT(id) DO NOTHING`, keyID, "hash-"+keyID); err != nil {
		t.Fatalf("dựng key %s: %v", keyID, err)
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
