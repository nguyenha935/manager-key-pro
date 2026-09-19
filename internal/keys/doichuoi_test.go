package keys

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// chốtThử gắn một dòng chốt tiền vào key, để phép kiểm hỏi được câu quan trọng
// nhất của việc đổi chuỗi: lịch sử có rời khỏi key hay không.
func chốtThử(t *testing.T, db *store.DB, keyID, userID string) {
	t.Helper()
	if _, err := db.SQL().Exec(
		`INSERT INTO requests (request_id, key_id, user_id, started_at)
		 VALUES (?, ?, ?, ?)`, "rq_thu", keyID, userID, store.Now()); err != nil {
		t.Fatalf("gắn hàng request: %v", err)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
			cost_micro, settled_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"rq_thu", "served", "charged", keyID, userID, 12345, store.Now()); err != nil {
		t.Fatalf("gắn dòng chốt tiền: %v", err)
	}
}

// TestDoiChuoiKeyGiuNguyenKeyVaLichSu là phép kiểm chính của Regenerate.
//
// Việc này tồn tại vì XOÁ RỒI TẠO MỚI không tương đương: dòng chốt tiền, hàng
// log, gói hạn mức đều trỏ về key_id.
func TestDoiChuoiKeyGiuNguyenKeyVaLichSu(t *testing.T) {
	db, userID := newDB(t)
	trước, cũ, err := Create(db, secret, CreateInput{
		ID: "k_thu", UserID: userID, Name: "Key thử", RPM: 42,
		ExpiresAt: 1234567890, AllowedModels: []string{"claude-opus-5"},
	})
	if err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	chốtThử(t, db, trước.ID, userID)

	sau, mới, errRegen := Regenerate(db, secret, trước.ID)
	if errRegen != nil {
		t.Fatalf("đổi chuỗi: %v", errRegen)
	}
	if mới == cũ {
		t.Fatal("chuỗi mới trùng chuỗi cũ")
	}

	// 1. Chuỗi MỚI tra được, chuỗi CŨ thì không. Đây là điều người dùng cần khi
	//    chuỗi bị lộ, và nó có hiệu lực ngay vì đường xác thực tra theo băm ở
	//    từng request.
	theoMới, errMới := ByHash(db, crypto.HashKey(mới))
	if errMới != nil {
		t.Fatalf("chuỗi mới không tra được: %v", errMới)
	}
	if theoMới.ID != trước.ID {
		t.Errorf("chuỗi mới trỏ sang key %q, muốn %q", theoMới.ID, trước.ID)
	}
	if _, errCũ := ByHash(db, crypto.HashKey(cũ)); !errors.Is(errCũ, store.ErrNotFound) {
		t.Errorf("chuỗi CŨ vẫn tra được, lỗi nhận được: %v", errCũ)
	}

	// 2. Chính key đó, không phải key khác.
	for _, c := range []struct {
		tên       string
		got, want any
	}{
		{"id", sau.ID, trước.ID},
		{"user_id", sau.UserID, trước.UserID},
		{"name", sau.Name, trước.Name},
		{"status", sau.Status, trước.Status},
		{"rpm", sau.RPM, trước.RPM},
		{"expires_at", sau.ExpiresAt, trước.ExpiresAt},
		{"created_at", sau.CreatedAt, trước.CreatedAt},
	} {
		if sub := c; sub.got != sub.want {
			t.Errorf("%s đổi thành %v, phải giữ %v", sub.tên, sub.got, sub.want)
		}
	}
	if len(sau.AllowedModels) != 1 || sau.AllowedModels[0] != "claude-opus-5" {
		t.Errorf("danh sách model cho phép đổi thành %v", sau.AllowedModels)
	}

	// 3. Phần hiện ra phải theo chuỗi mới, nếu không giao diện nói dối.
	if sau.Prefix != crypto.Prefix(mới) || sau.Last4 != crypto.Last4(mới) {
		t.Errorf("prefix/last4 = %q/%q, không khớp chuỗi mới", sau.Prefix, sau.Last4)
	}

	// 4. LỊCH SỬ KHÔNG RỜI KHỎI KEY.
	var số, tiền int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(cost_micro), 0) FROM settlements WHERE key_id = ?`,
		trước.ID).Scan(&số, &tiền); errRow != nil {
		t.Fatalf("đếm dòng chốt tiền: %v", errRow)
	}
	if số != 1 || tiền != 12345 {
		t.Errorf("sau khi đổi chuỗi còn %d dòng chốt tiền, tổng %d micro", số, tiền)
	}

	// 5. Lộ lại key phải ra chuỗi MỚI.
	lộ, errLộ := Reveal(db, secret, trước.ID)
	if errLộ != nil {
		t.Fatalf("lộ lại key: %v", errLộ)
	}
	if lộ != mới {
		t.Error("lộ lại key không ra chuỗi mới")
	}
}

func TestDoiChuoiKeyKhongCoThatBaoKhongTimThay(t *testing.T) {
	db, _ := newDB(t)
	if _, _, err := Regenerate(db, secret, "k_khong_co"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("lỗi nhận được %v, muốn ErrNotFound", err)
	}
	if _, _, err := Regenerate(db, secret, "   "); err == nil {
		t.Error("mã key rỗng vẫn đi qua")
	}
}

// TestKhoaMaHoaHongThiKhongDoiDuocChuoi canh thứ tự bên trong Regenerate.
//
// Mã hoá phải chạy TRƯỚC câu UPDATE. Nếu không, khoá hỏng để lại một hàng đã
// đổi băm mà bản mã thì không giải được - tức key chết hẳn, không ai gọi được
// và cũng không lộ lại được. Đây là một trong hai tuyến cần khoá mã hoá.
func TestKhoaMaHoaHongThiKhongDoiDuocChuoi(t *testing.T) {
	db, userID := newDB(t)
	trước, cũ, err := Create(db, secret, CreateInput{ID: "k_thu", UserID: userID})
	if err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	if _, _, errRegen := Regenerate(db, []byte("ngan"), trước.ID); errRegen == nil {
		t.Fatal("khoá 4 byte vẫn đổi được chuỗi")
	}
	theoCũ, errCũ := ByHash(db, crypto.HashKey(cũ))
	if errCũ != nil {
		t.Fatalf("chuỗi cũ mất hiệu lực dù phép đổi đã thất bại: %v", errCũ)
	}
	if theoCũ.ID != trước.ID {
		t.Errorf("chuỗi cũ trỏ sang %q", theoCũ.ID)
	}
}
