package request

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// dựngLượtMồCôi ghi một lượt gọi chưa thuộc về request nào, kèm mốc bắt đầu và
// thời lượng — đúng hai con số mà đường nhận-lúc-chốt dùng để nhận ra nó.
func dựngLượtMồCôi(t *testing.T, db *store.DB, keyID, authID string, requestedAt, latency int64) int64 {
	t.Helper()
	res, err := db.SQL().Exec(`
		INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider,
			model, failed, input, output, total, requested_at, latency_ms,
			match_method, received_at)
		VALUES (NULL, ?, ?, ?, 'claude', 'claude-opus-5', 0, 100, 50, 150, ?, ?, '', ?)`,
		fmt.Sprintf("%s@%d", authID, requestedAt), keyID, authID,
		requestedAt, latency, requestedAt+latency)
	if err != nil {
		t.Fatalf("dựng lượt mồ côi: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func chủCủaLượt(t *testing.T, db *store.DB, id int64) (string, string) {
	t.Helper()
	var req, cách string
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(request_id, ''), COALESCE(match_method, '') FROM attempts WHERE id = ?`,
		id).Scan(&req, &cách); err != nil {
		t.Fatalf("đọc lượt %d: %v", id, err)
	}
	return req, cách
}

// REQUEST VỪA CHỐT NHẬN ĐÚNG LƯỢT CỦA CHÍNH NÓ, kể cả khi nó KHÔNG phải request
// mở sớm nhất và cũng KHÔNG phải request mở gần nhất.
//
// Dựng lại đúng cảnh đã đo trên máy thật: bốn request cùng key, cùng credential,
// mở cách nhau vài giây, chạy song song hơn tám mươi giây, và kết thúc không
// theo thứ tự mở. Lượt 11335 thuộc request mở THỨ TƯ mà bị gán cho request mở
// đầu tiên vẫn đang chạy.
//
// Tín hiệu dùng ở đây là mốc KẾT THÚC, không phải mốc mở: requested_at cộng
// latency_ms. Đo trên 123 cặp đã ghép đúng, nó lệch trung bình 85 mili giây so
// với lúc request chốt, lớn nhất 235.
func TestRequestVuaChotNhanDungLuotCuaChinhNo(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}

	// Ba request mở TRƯỚC và vẫn đang chạy, một request mở SAU sắp chốt.
	dựngRequest(t, db, "req-som-1", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-som-2", "khoa-1", "cre-1", 1_002_000)
	dựngRequest(t, db, "req-som-3", "khoa-1", "cre-1", 1_003_000)
	dựngRequest(t, db, "req-chot", "khoa-1", "cre-1", 1_004_000)

	// Lượt gọi của req-chot: mở lúc 1_004_700, chạy 84 giây.
	const batDau, thoiLuong = int64(1_004_700), int64(84_000)
	id := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", batDau, thoiLuong)

	// req-chot chốt đúng 190 mili giây sau khi lượt gọi kết thúc.
	chotLuc := batDau + thoiLuong + 190
	e.claimOrphanAttempt("req-chot", "khoa-1", "cre-1", chotLuc)

	chủ, cách := chủCủaLượt(t, db, id)
	if chủ != "req-chot" {
		t.Fatalf("lượt về tay %q, muốn req-chot: mốc kết thúc là tín hiệu duy"+
			" nhất phân biệt được, vì ba request kia mở sớm hơn", chủ)
	}
	if cách != "finalize_latency" {
		t.Errorf("cách ghép ghi %q, muốn finalize_latency", cách)
	}
}

// Không lượt nào hợp mốc thì KHÔNG nhận bừa.
func TestChotMaKhongLuotNaoHopMocThiKhongNhan(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-chot", "khoa-1", "cre-1", 1_000_000)

	// Lượt gọi kết thúc trước lúc chốt tận mười giây, gấp năm lần biên độ.
	id := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", 1_000_500, 5_000)
	e.claimOrphanAttempt("req-chot", "khoa-1", "cre-1", 1_015_500)

	if chủ, _ := chủCủaLượt(t, db, id); chủ != "" {
		t.Fatalf("nhận bừa lượt lệch mười giây về %q", chủ)
	}
}

// Lượt đã có chủ thì KHÔNG bị giật lại. Giật qua giật lại giữa hai request là
// cách chắc chắn nhất để không ai tin được con số nào.
func TestKhongGiatLuotDaCoChu(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-cu", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-moi", "khoa-1", "cre-1", 1_000_100)

	id := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", 1_000_500, 1_000)
	if _, err := db.SQL().Exec(
		`UPDATE attempts SET request_id = 'req-cu' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	e.claimOrphanAttempt("req-moi", "khoa-1", "cre-1", 1_001_600)

	if chủ, _ := chủCủaLượt(t, db, id); chủ != "req-cu" {
		t.Fatalf("lượt đã có chủ bị giật sang %q", chủ)
	}
}

// Credential khác thì không nhận, dù mốc có hợp.
func TestKhongNhanLuotCuaCredentialKhac(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-chot", "khoa-1", "cre-1", 1_000_000)
	id := dựngLượtMồCôi(t, db, "khoa-1", "cre-KHAC", 1_000_500, 1_000)

	e.claimOrphanAttempt("req-chot", "khoa-1", "cre-1", 1_001_600)

	if chủ, _ := chủCủaLượt(t, db, id); chủ != "" {
		t.Fatalf("nhận lượt của credential khác về %q", chủ)
	}
}
