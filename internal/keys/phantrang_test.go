package keys

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CON TRỎ KEYSET, VÀ HAI LỖI NÓ SỬA.
//
// Bộ kiểm này không đo tốc độ. Nó đo hai câu trả lời SAI mà cách phân trang cũ
// cho ra, và cả hai đều im lặng: một hàng bị bỏ, hoặc một hàng hiện hai lần.

// gieoKey dựng một key với mốc tạo ĐẶT TAY, để phép kiểm dựng được ca trùng mốc.
func gieoKey(t *testing.T, db *store.DB, id string, createdAt int64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce,
			created_at, updated_at)
		VALUES (?, 'u_cu', ?, ?, ?, ?, ?)`,
		id, "hash-"+id, []byte("cipher"), []byte("nonce"), createdAt, createdAt); err != nil {
		t.Fatalf("gieo key %s: %v", id, err)
	}
}

// đọcHết đi hết mọi trang và trả danh sách mã theo đúng thứ tự đọc được.
func đọcHết(t *testing.T, db *store.DB, mỗiTrang int) []string {
	t.Helper()
	var mã []string
	var con Cursor
	for vòng := 0; vòng < 50; vòng++ {
		list, tiếp, err := Page(db, PageOpt{Limit: mỗiTrang, Cursor: con})
		if err != nil {
			t.Fatalf("đọc trang: %v", err)
		}
		for _, k := range list {
			mã = append(mã, k.ID)
		}
		if tiếp.Empty() {
			return mã
		}
		con = tiếp
	}
	t.Fatalf("đi quá 50 trang, con trỏ không tiến")
	return nil
}

// TestPhanTrangKhongBoKhongLapKhiTrungMocTao là phép kiểm trung tâm.
//
// `ORDER BY created_at DESC` một mình KHÔNG định nghĩa một thứ tự khi nhiều
// hàng cùng mốc: SQLite xếp chúng theo thứ tự nó thấy tiện, và thứ tự ấy không
// hứa giữ nguyên giữa hai câu. Ở ranh giới trang, hệ quả là một hàng bị bỏ hoặc
// hiện hai lần.
//
// Năm key CÙNG một mốc tạo là ca xấu nhất, và nó thật: mốc tạo tính bằng mili
// giây, nên một vòng tạo hàng loạt sinh ra đúng cảnh này.
func TestPhanTrangKhongBoKhongLapKhiTrungMocTao(t *testing.T) {
	db := dbThu(t)
	const mốc = 1_700_000_000_000
	muốn := map[string]bool{}
	for _, id := range []string{"k1", "k2", "k3", "k4", "k5"} {
		gieoKey(t, db, id, mốc)
		muốn[id] = true
	}

	mã := đọcHết(t, db, 2)

	if len(mã) != 5 {
		t.Fatalf("đọc được %d key qua các trang, muốn 5: %v", len(mã), mã)
	}
	thấy := map[string]int{}
	for _, id := range mã {
		thấy[id]++
	}
	for id := range muốn {
		switch thấy[id] {
		case 1:
		case 0:
			t.Fatalf("key %s bị BỎ QUA ở ranh giới trang: %v", id, mã)
		default:
			t.Fatalf("key %s hiện %d lần: %v", id, thấy[id], mã)
		}
	}
}

// TestKeyMoiChenVaoDauKhongLamBoHang là lý do con trỏ đi theo GIÁ TRỊ chứ không
// theo số thứ tự.
//
// Người vận hành mở trang một, rồi ai đó mua một gói và sinh key mới. Với OFFSET
// thì trang hai bỏ qua đúng bấy nhiêu hàng đã dịch xuống, nên hàng cuối của
// trang một bị đọc lại và hàng kế bị mất. Con trỏ mang mốc và mã của hàng cuối
// nên nó không dịch.
func TestKeyMoiChenVaoDauKhongLamBoHang(t *testing.T) {
	db := dbThu(t)
	for i, id := range []string{"k-cu-1", "k-cu-2", "k-cu-3", "k-cu-4"} {
		gieoKey(t, db, id, int64(1_000+i))
	}

	trang1, con, err := Page(db, PageOpt{Limit: 2})
	if err != nil {
		t.Fatalf("trang một: %v", err)
	}
	if len(trang1) != 2 || con.Empty() {
		t.Fatalf("trang một đọc %d hàng, con trỏ rỗng=%v", len(trang1), con.Empty())
	}

	// Key MỚI NHẤT chen vào đầu danh sách, sau khi trang một đã đọc.
	gieoKey(t, db, "k-moi", 9_999)

	trang2, _, errNext := Page(db, PageOpt{Limit: 2, Cursor: con})
	if errNext != nil {
		t.Fatalf("trang hai: %v", errNext)
	}

	đọcRa := map[string]bool{}
	for _, k := range append(append([]Key{}, trang1...), trang2...) {
		if đọcRa[k.ID] {
			t.Fatalf("key %s hiện hai lần sau khi có key mới chen vào", k.ID)
		}
		đọcRa[k.ID] = true
	}
	for _, id := range []string{"k-cu-1", "k-cu-2", "k-cu-3", "k-cu-4"} {
		if !đọcRa[id] {
			t.Fatalf("key %s bị mất vì có key mới chen vào đầu: đọc ra %v", id, đọcRa)
		}
	}
}

// TestConTroRongOTrangCuoi: màn hình dựa vào đó để ẩn nút tải thêm.
func TestConTroRongOTrangCuoi(t *testing.T) {
	db := dbThu(t)
	gieoKey(t, db, "k1", 1)
	gieoKey(t, db, "k2", 2)

	list, con, err := Page(db, PageOpt{Limit: 5})
	if err != nil {
		t.Fatalf("đọc trang: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("đọc %d hàng, muốn 2", len(list))
	}
	if !con.Empty() {
		t.Fatalf("còn con trỏ %+v trong khi đã hết hàng: màn hình sẽ mời tải thêm một trang rỗng", con)
	}
}

// TestPhanTrangLocTheoNguoiDung: nhánh của trang người dùng cũng phải phân trang,
// và nó không được thấy key của người khác.
func TestPhanTrangLocTheoNguoiDung(t *testing.T) {
	db := dbThu(t)
	gieoKey(t, db, "k-cu-1", 10)
	gieoKey(t, db, "k-cu-2", 11)
	if _, err := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k-nguoi-khac', 'u_moi', 'h', ?, ?, 12, 12)`,
		[]byte("c"), []byte("n")); err != nil {
		t.Fatalf("gieo key của người khác: %v", err)
	}

	mã := []string{}
	var con Cursor
	for {
		list, tiếp, err := Page(db, PageOpt{UserID: "u_cu", Limit: 1, Cursor: con})
		if err != nil {
			t.Fatalf("đọc trang: %v", err)
		}
		for _, k := range list {
			mã = append(mã, k.ID)
		}
		if tiếp.Empty() {
			break
		}
		con = tiếp
	}
	if len(mã) != 2 {
		t.Fatalf("đọc %d key của u_cu, muốn 2: %v", len(mã), mã)
	}
	for _, id := range mã {
		if id == "k-nguoi-khac" {
			t.Fatalf("trang của một người đọc ra key của người khác")
		}
	}
}
