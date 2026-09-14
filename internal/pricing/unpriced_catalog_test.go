package pricing

import "testing"

// Bộ kiểm này canh đúng một điều: màn hình "chưa có giá" phải trả lời câu hỏi
// "model nào đang thiếu giá", không phải "model nào đã KỊP thiếu giá".
//
// Bản trước đọc mỗi bảng ghi nhận, mà bảng đó chỉ có hàng khi cổng vào gặp một
// cái tên. Một model máy chủ đang phục vụ nhưng chưa ai gọi thì vô hình, và
// người vận hành chỉ biết nó thiếu giá SAU KHI đã phục vụ nó không công.

func rowOf(rows []UnpricedRow, model string) (UnpricedRow, bool) {
	for _, r := range rows {
		if r.Model == model {
			return r, true
		}
	}
	return UnpricedRow{}, false
}

// TestModelChuaAiGoiVanHienTrenManHinh là phép kiểm chính của mục này.
func TestModelChuaAiGoiVanHienTrenManHinh(t *testing.T) {
	db := newDB(t)
	putHostModel(t, db, "bao-an")

	rows, errUnpriced := Unpriced(db)
	if errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}
	row, found := rowOf(rows, "bao-an")
	if !found {
		t.Fatalf("model máy chủ đang phục vụ mà không hiện: %+v", rows)
	}
	if row.Hits != 0 {
		t.Fatalf("chưa ai gọi mà đếm %d lượt", row.Hits)
	}
	if !row.Served {
		t.Fatal("không đánh dấu là model máy chủ đang phục vụ")
	}
	if row.LookupNames == "" {
		t.Fatal("không nói đã tra dưới những tên nào, tức người vận hành không biết bắt đầu từ đâu")
	}
	if row.LastSeen == 0 {
		t.Fatal("không có mốc thời gian nào, hàng sẽ tụt xuống đáy danh sách")
	}
}

// TestModelDaCoGiaThiKhongHien canh vế ngược: đặt giá xong là hàng biến mất,
// kể cả khi nó vẫn nằm trong danh mục máy chủ.
func TestModelDaCoGiaThiKhongHien(t *testing.T) {
	db := newDB(t)
	putHostModel(t, db, "bao-an")
	putAdmin(t, db, "bao-an", 1, 2)

	rows, errUnpriced := Unpriced(db)
	if errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}
	if _, found := rowOf(rows, "bao-an"); found {
		t.Fatalf("model đã có giá vẫn nằm trong danh sách chưa có giá: %+v", rows)
	}
}

// TestHangDaGhiNhanGiuNguyenSoLuot canh phép hợp không nuốt mất dữ liệu cũ.
func TestHangDaGhiNhanGiuNguyenSoLuot(t *testing.T) {
	db := newDB(t)
	putHostModel(t, db, "bao-an")
	for i := 0; i < 3; i++ {
		if errNote := NoteUnpriced(db, "bao-an"); errNote != nil {
			t.Fatalf("ghi nhận lượt %d: %v", i, errNote)
		}
	}

	rows, errUnpriced := Unpriced(db)
	if errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}
	row, found := rowOf(rows, "bao-an")
	if !found {
		t.Fatalf("mất hàng đã ghi nhận: %+v", rows)
	}
	if row.Hits != 3 {
		t.Fatalf("đếm %d lượt, mong 3", row.Hits)
	}
	if !row.Served {
		t.Fatal("hàng đã ghi nhận mất dấu 'máy chủ đang phục vụ'")
	}
	// Một model chỉ được hiện MỘT hàng, dù nó nằm trong cả hai nguồn.
	count := 0
	for _, r := range rows {
		if r.Model == "bao-an" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("model hiện %d hàng, mong 1", count)
	}
}

// TestModelChiCoRequestHoiToiVanHien: nguồn cũ không được mất khi thêm nguồn mới.
func TestModelChiCoRequestHoiToiVanHien(t *testing.T) {
	db := newDB(t)
	if errNote := NoteUnpriced(db, "model-khach-tu-goi"); errNote != nil {
		t.Fatalf("ghi nhận: %v", errNote)
	}

	rows, errUnpriced := Unpriced(db)
	if errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}
	row, found := rowOf(rows, "model-khach-tu-goi")
	if !found {
		t.Fatalf("mất model chỉ có request hỏi tới: %+v", rows)
	}
	if row.Served {
		t.Fatal("đánh dấu nhầm là máy chủ đang phục vụ")
	}
}

// TestHangDaGiaiDuocBiDonKhoiBang canh việc bảng tự co lại.
func TestHangDaGiaiDuocBiDonKhoiBang(t *testing.T) {
	db := newDB(t)
	if errNote := NoteUnpriced(db, "model-sap-co-gia"); errNote != nil {
		t.Fatalf("ghi nhận: %v", errNote)
	}
	putAdmin(t, db, "model-sap-co-gia", 1, 2)

	if _, errUnpriced := Unpriced(db); errUnpriced != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", errUnpriced)
	}

	var con int64
	if errRow := db.SQL().QueryRow(
		`SELECT count(*) FROM unpriced_models WHERE model = ?`, "model-sap-co-gia").Scan(&con); errRow != nil {
		t.Fatalf("đếm hàng còn lại: %v", errRow)
	}
	if con != 0 {
		t.Fatalf("hàng đã có giá còn %d dòng trong bảng", con)
	}
}
