package request

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hệ số hiệu chỉnh số máy chủ tự đếm ở khung mở đầu, và luật giữ số đo của lần
// trước khi lần đo này không đủ mẫu.

// seedOpeningRows dựng n luồng đã dịch chạy trọn: số máy chủ đếm quanh 10.000,
// lời khai cuối bằng số ấy nhân factor, với một chút dao động.
func seedOpeningRows(t *testing.T, db *store.DB, tag, model, source string, n int, factor float64) {
	t.Helper()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%d", tag, i)
		opening := int64(10_000 + i)
		declared := int64(float64(opening) * factor * (1 + float64(i%5)*0.01))
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at,
				source_format, request_chars, auth_provider)
			VALUES (?, 'k', 'u', ?, 'claude', 40000, 'openai-compatible-x')`, id, store.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
				model, provider, uncached_input, cache_read, cache_write,
				output, reasoning, token_source, convention, served_chars, settled_at)
			VALUES (?, 'served', 'served', 'k', 'u', ?, 'openai-compatible-x',
				?, 0, 0, 100, 0, ?, 'independent', 300, ?)`,
			id, model, declared, source, store.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO request_opening_counts (request_id, opening_input) VALUES (?, ?)`,
			id, opening); err != nil {
			t.Fatal(err)
		}
	}
}

// TestHocHeSoKhungMoDauTheoModel: hệ số học theo từng model, bỏ thân có đính
// kèm và luồng không có lời khai, và model chưa đủ ba mươi mẫu thì chưa có.
func TestHocHeSoKhungMoDauTheoModel(t *testing.T) {
	db := newRatioDB(t)
	seedOpeningRows(t, db, "a", "mo-hinh-a", "upstream", 40, 0.75)
	seedOpeningRows(t, db, "b", "mo-hinh-b", "upstream", 40, 1.0)
	seedOpeningRows(t, db, "c", "mo-hinh-c", "upstream", 20, 0.9)
	// Luồng bị cắt mang nguồn ước lượng: con số của nó không phải lời khai.
	seedOpeningRows(t, db, "a-cat", "mo-hinh-a", "estimated", 40, 3.0)
	// Thân có đính kèm: lời khai gồm token ảnh mà máy chủ không đếm.
	seedOpeningRows(t, db, "a-anh", "mo-hinh-a", "upstream", 40, 2.0)
	for i := 0; i < 40; i++ {
		if _, err := db.SQL().Exec(`
			INSERT INTO request_attachments (request_id, attachment_chars, images, image_tokens)
			VALUES (?, 90000, 1, 1600)`, fmt.Sprintf("a-anh-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatal(err)
	}
	a, okA := state.OpeningFactors["mo-hinh-a"]
	if !okA || !nearRatio(a.Value, 0.75) || a.Samples != 40 {
		t.Fatalf("hệ số model a %+v (%v), muốn khoảng 0,75 trên 40 mẫu", a, okA)
	}
	if b := state.OpeningFactors["mo-hinh-b"]; !nearRatio(b.Value, 1.0) {
		t.Fatalf("hệ số model b %+v, muốn khoảng 1,0", b)
	}
	if c, ok := state.OpeningFactors["mo-hinh-c"]; ok {
		t.Fatalf("model c chỉ có 20 mẫu mà đã có hệ số %+v", c)
	}
}

// TestGiuSoDoCuKhiKhongDuMau: xoá lịch sử không được kéo bản đo về hằng số mặc
// định. Khoá đủ mẫu mới thì số mới thay số cũ; khoá đủ mẫu mà bị loại vì tản
// thì không giữ số cũ.
func TestGiuSoDoCuKhiKhongDuMau(t *testing.T) {
	db := newRatioDB(t)
	seedRatioRows(t, db, "mo-hinh-x", "claude", "openai-compatible-x", "independent", 160, 3.0)
	seedOpeningRows(t, db, "a", "mo-hinh-a", "upstream", 40, 0.75)
	seedOpeningRows(t, db, "b", "mo-hinh-b", "upstream", 40, 1.0)
	first, err := MeasureRatios(db)
	if err != nil {
		t.Fatal(err)
	}

	// Xoá sạch lịch sử, như bước dọn log cũ.
	if _, err := db.SQL().Exec(`DELETE FROM requests`); err != nil {
		t.Fatal(err)
	}
	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := state.ByModel["mo-hinh-x|claude"]; !ok || !nearRatio(r.Input, 3.0) {
		t.Fatalf("bản riêng sau khi xoá lịch sử %+v (%v), muốn giữ 3,0", r, ok)
	}
	if state.Global.Input != first.Global.Input || state.Samples["vào"] != first.Samples["vào"] {
		t.Fatalf("bản chung %v trên %d mẫu, muốn giữ %v trên %d mẫu", state.Global.Input,
			state.Samples["vào"], first.Global.Input, first.Samples["vào"])
	}
	if f := state.OpeningFactors["mo-hinh-a"]; !nearRatio(f.Value, 0.75) {
		t.Fatalf("hệ số model a sau khi xoá lịch sử %+v, muốn giữ 0,75", f)
	}

	// Model a có đủ mẫu mới: số mới thay số cũ. Model b đủ mẫu nhưng tản quá
	// trần: không có số nào, kể cả số cũ.
	seedOpeningRows(t, db, "a-moi", "mo-hinh-a", "upstream", 40, 1.2)
	seedOpeningRows(t, db, "b-thap", "mo-hinh-b", "upstream", 20, 0.5)
	seedOpeningRows(t, db, "b-cao", "mo-hinh-b", "upstream", 20, 2.0)
	state, err = MeasureRatios(db)
	if err != nil {
		t.Fatal(err)
	}
	if f := state.OpeningFactors["mo-hinh-a"]; !nearRatio(f.Value, 1.2) || f.Samples != 40 {
		t.Fatalf("hệ số model a %+v, muốn số mới 1,2 trên 40 mẫu", f)
	}
	if f, ok := state.OpeningFactors["mo-hinh-b"]; ok {
		t.Fatalf("model b tản quá trần mà vẫn giữ hệ số %+v", f)
	}

	// Phép đo trên dữ liệu trước một mốc không được mượn số đã lưu, vì số ấy học
	// cả trên dữ liệu sau mốc.
	if _, err := db.SQL().Exec(`DELETE FROM requests`); err != nil {
		t.Fatal(err)
	}
	before, err := MeasureRatiosBefore(db, store.Now()+1)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.OpeningFactors) != 0 || len(before.ByModel) != 0 {
		t.Fatalf("phép đo trước mốc mượn số đã lưu: %+v %+v", before.OpeningFactors, before.ByModel)
	}
}
