package request

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bằng chứng ghép của lượt gọi: nhận ngược bản ghi tới sau lúc chốt, và không
// đoán khi có từ hai ứng viên.

// gửiBảnGhi đi đúng đường máy chủ gọi: hook usage.handle với thân JSON.
func gửiBảnGhi(t *testing.T, e *Engine, authID string, batDau, thoiLuong int64, failed bool, phiên, phiênCha string) {
	t.Helper()
	rec := map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "khoa-1",
		"AuthID": authID, "ExecutorType": "ClaudeExecutor", "Failed": failed,
		"RequestedAt": time.UnixMilli(batDau).UTC().Format(time.RFC3339Nano),
		"Latency":     thoiLuong * 1_000_000,
		"SessionID":   phiên, "ParentSessionID": phiênCha,
		"Detail": map[string]any{"InputTokens": 1000, "OutputTokens": 200, "TotalTokens": 1200},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Usage(raw); err != nil {
		t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

func chốtRequest(t *testing.T, db *store.DB, id string, at int64) {
	t.Helper()
	if _, err := db.SQL().Exec(`UPDATE requests SET finalized_at = ? WHERE request_id = ?`, at, id); err != nil {
		t.Fatalf("chốt %s: %v", id, err)
	}
}

type bằngChứng struct {
	request, cách, phiên, phiênCha, lýDo string
	ứngViên, muộn                        int
}

func bằngChứngCủaLượt(t *testing.T, db *store.DB, id int64) bằngChứng {
	t.Helper()
	var b bằngChứng
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(a.request_id, ''), a.match_method,
		       COALESCE(l.session_id, ''), COALESCE(l.parent_session_id, ''),
		       COALESCE(l.orphan_reason, ''), COALESCE(l.candidates, -1), COALESCE(l.late, -1)
		  FROM attempts a LEFT JOIN attempt_links l ON l.attempt_id = a.id
		 WHERE a.id = ?`, id).
		Scan(&b.request, &b.cách, &b.phiên, &b.phiênCha, &b.lýDo, &b.ứngViên, &b.muộn); err != nil {
		t.Fatalf("đọc bằng chứng của lượt %d: %v", id, err)
	}
	return b
}

func lượtGầnNhất(t *testing.T, db *store.DB) int64 {
	t.Helper()
	var id int64
	if err := db.SQL().QueryRow(`SELECT MAX(id) FROM attempts`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestBanGhiToiSauLucChotDuocNhanNguoc dựng đúng cảnh chiếm 592 trên 796 lượt
// thành công mồ côi: hai request song song cùng key và credential, nên lúc bản
// ghi tới match thấy hai ứng viên và không đoán; nhưng một request đã chốt
// khớp mốc kết thúc, và bản ghi tới SAU lúc ấy.
func TestBanGhiToiSauLucChotDuocNhanNguoc(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-xong", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-dang-chay", "khoa-1", "cre-1", 1_000_300)

	const batDau, thoiLuong = int64(1_000_700), int64(4_000)
	chốtRequest(t, db, "req-xong", batDau+thoiLuong+80)

	gửiBảnGhi(t, e, "cre-1", batDau, thoiLuong, false, "phien-a", "phien-cha")

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "req-xong" || b.cách != "late_latency" {
		t.Fatalf("lượt về %q bằng %q, muốn req-xong bằng late_latency", b.request, b.cách)
	}
	if b.muộn != 1 || b.ứngViên != 1 || b.lýDo != "" {
		t.Fatalf("bằng chứng %+v: muốn muộn 1, một ứng viên, không lý do mồ côi", b)
	}
	if b.phiên != "phien-a" || b.phiênCha != "phien-cha" {
		t.Fatalf("định danh phiên %q và %q không được lưu", b.phiên, b.phiênCha)
	}
}

// TestNhanNguocMoHoThiDeMoCoi: hai request cùng chốt khớp mốc kết thúc thì
// không đoán, và ghi rõ đã thấy hai ứng viên.
func TestNhanNguocMoHoThiDeMoCoi(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-hai", "khoa-1", "cre-1", 1_000_300)

	const batDau, thoiLuong = int64(1_000_700), int64(4_000)
	chốtRequest(t, db, "req-mot", batDau+thoiLuong+80)
	chốtRequest(t, db, "req-hai", batDau+thoiLuong+140)

	gửiBảnGhi(t, e, "cre-1", batDau, thoiLuong, false, "", "")

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "" {
		t.Fatalf("hai ứng viên mà vẫn đoán, lượt về %q", b.request)
	}
	if b.lýDo != orphanAmbiguous || b.ứngViên != 2 {
		t.Fatalf("bằng chứng %+v: muốn mơ hồ với hai ứng viên", b)
	}
}

// TestKhongRequestNaoThiGhiLyDo: mồ côi vì không có request nào của key.
func TestKhongRequestNaoThiGhiLyDo(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	gửiBảnGhi(t, e, "cre-1", 1_000_700, 4_000, false, "", "")

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "" || b.lýDo != orphanNoCandidate {
		t.Fatalf("bằng chứng %+v: muốn mồ côi vì không có ứng viên", b)
	}
}

// TestChotMaHaiLuotMoCoiThiKhongNhan: lúc chốt có hai lượt thành công mồ côi
// cùng key và credential trong cửa sổ. Bản trước lấy lượt gần nhất, và đó là
// chỗ 329 lần ghép chéo. Giờ không nhận, và cả hai ghi rõ mơ hồ.
func TestChotMaHaiLuotMoCoiThiKhongNhan(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-chot", "khoa-1", "cre-1", 1_000_000)
	mot := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", 1_000_500, 1_000)
	hai := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", 1_000_600, 1_000)

	e.claimOrphanAttempt("req-chot", "khoa-1", "cre-1", 1_001_650)

	for _, id := range []int64{mot, hai} {
		b := bằngChứngCủaLượt(t, db, id)
		if b.request != "" {
			t.Fatalf("lượt %d bị nhận về %q giữa hai ứng viên", id, b.request)
		}
		if b.lýDo != orphanAmbiguous || b.ứngViên != 2 {
			t.Fatalf("lượt %d: bằng chứng %+v, muốn mơ hồ với hai ứng viên", id, b)
		}
	}
}

// TestChotKhongNhanLuotHong: mốc kết thúc của một lượt HỎNG không gắn với lúc
// request chốt, nên phép nhận lúc chốt không dùng nó.
func TestChotKhongNhanLuotHong(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-chot", "khoa-1", "cre-1", 1_000_000)
	id := dựngLượtMồCôi(t, db, "khoa-1", "cre-1", 1_000_500, 1_000)
	if _, err := db.SQL().Exec(`UPDATE attempts SET failed = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	e.claimOrphanAttempt("req-chot", "khoa-1", "cre-1", 1_001_600)

	if chủ, _ := chủCủaLượt(t, db, id); chủ != "" {
		t.Fatalf("lượt hỏng bị nhận về %q bằng mốc kết thúc", chủ)
	}
}

// TestNhanNguocKhongVaoRequestDaPhucVu: request chốt khớp mốc kết thúc nhưng
// đã có lượt thành công trên chính credential ấy. Một request chỉ được phục vụ
// một lần, nên bản ghi này không thuộc về nó.
func TestNhanNguocKhongVaoRequestDaPhucVu(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-da-phuc-vu", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-a", "khoa-1", "cre-1", 1_000_200)
	dựngRequest(t, db, "req-b", "khoa-1", "cre-1", 1_000_300)

	const batDau, thoiLuong = int64(1_000_700), int64(4_000)
	chốtRequest(t, db, "req-da-phuc-vu", batDau+thoiLuong+80)
	dựngLượt(t, db, "req-da-phuc-vu", "cre-1", false, 1_000_100)

	gửiBảnGhi(t, e, "cre-1", batDau, thoiLuong, false, "", "")

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "" {
		t.Fatalf("lượt bị nhận vào %q, request đã phục vụ hoặc còn hai ứng viên đang mở", b.request)
	}
	if b.lýDo != orphanAmbiguous {
		t.Fatalf("bằng chứng %+v: muốn giữ lý do mơ hồ của match", b)
	}
}
