package api

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDatGiaThiBoTenGoiKhacCuaChinhModelDo canh đúng lỗi "một model hai loại
// giá" mà bảng tên gọi khác tạo ra.
//
// Bảng tên gọi khác được hỏi TRƯỚC bảng giá admin, nên một hàng alias còn sót
// lại che đúng cái giá vừa lưu: phép tra đi tiếp sang model đích và trả giá của
// model kia. Lượt quét có bước dọn cho chuyện này nhưng chỉ chạy mỗi 6 giờ, nên
// giữa hai lượt màn hình báo đã lưu mà giá không có hiệu lực.
func TestDatGiaThiBoTenGoiKhacCuaChinhModelDo(t *testing.T) {
	app := newTestApp(t)

	// Model đích có giá thật, và một hàng tự map trỏ tên lạ về nó.
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
		VALUES ('models.dev', 'model-dich', 3, 15, 0.3, 3.75, 1, ?)`,
		store.Now()); err != nil {
		t.Fatalf("mồi bảng giá nền: %v", err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO pricing_alias (alias, target, note, origin, auto_reason, updated_at)
		VALUES ('ten-la', 'model-dich', 'tự map', ?, '{}', ?)`,
		pricing.AliasAuto, store.Now()); err != nil {
		t.Fatalf("mồi tên gọi khác: %v", err)
	}

	truoc, errTruoc := pricing.Resolve(app.DB, "ten-la")
	if errTruoc != nil {
		t.Fatalf("giải giá qua tên gọi khác: %v", errTruoc)
	}
	if truoc.InputPerMtok != 3_000_000 {
		t.Fatalf("giá qua tên gọi khác = %v, muốn 3000000", truoc.InputPerMtok)
	}

	// Admin đặt giá RIÊNG cho chính tên lạ ấy.
	than, errJSON := json.Marshal(map[string]any{
		"model": "ten-la", "input_per_mtok": 9_000_000, "output_per_mtok": 45_000_000,
	})
	if errJSON != nil {
		t.Fatal(errJSON)
	}
	status, body := call(t, app, "POST", "/pricing", than)
	if status != 200 {
		t.Fatalf("lưu giá trả %d: %s", status, body)
	}
	var ra struct {
		AliasRemoved string `json:"alias_removed"`
	}
	if err := json.Unmarshal(body, &ra); err != nil {
		t.Fatalf("đọc trả lời: %v", err)
	}
	if ra.AliasRemoved != "model-dich" {
		t.Errorf("trả lời không báo đã bỏ tên gọi khác: %q", ra.AliasRemoved)
	}

	// Hàng tên gọi khác phải biến mất, và XOÁ HẲN chứ không để bia mộ: model đã
	// có giá riêng thì nó không còn nằm trong danh sách model cần map nữa, nên
	// bia mộ chỉ còn tác dụng chặn phép tự map về sau nếu admin bỏ giá.
	var con int
	if err := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM pricing_alias WHERE alias = 'ten-la'`).Scan(&con); err != nil {
		t.Fatal(err)
	}
	if con != 0 {
		t.Errorf("còn %d hàng tên gọi khác sau khi đặt giá riêng", con)
	}

	sau, errSau := pricing.Resolve(app.DB, "ten-la")
	if errSau != nil {
		t.Fatalf("giải giá sau khi đặt: %v", errSau)
	}
	if sau.InputPerMtok != 9_000_000 {
		t.Fatalf("giá sau khi đặt = %v, muốn 9000000: tên gọi khác vẫn đang che giá admin",
			sau.InputPerMtok)
	}
}
