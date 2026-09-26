package request

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDoTyLeBoThanCoDinhKemVaLuotCoSuyLuan: 40 lượt chữ thuần cho tỷ lệ 4,0 ở
// cả hai chiều. 40 lượt nữa cùng model cho 1,5 ở cả hai chiều, nhưng thân có
// đính kèm và lượt có suy luận: chúng không được kéo bản đo xuống.
func TestDoTyLeBoThanCoDinhKemVaLuotCoSuyLuan(t *testing.T) {
	db := newRatioDB(t)
	seedRatioRows(t, db, "mo-hinh-e", "claude", "openai-compatible-x", "independent", 40, 4.0)
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("mo-hinh-e-lech-%d", i)
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at,
				source_format, request_chars, auth_provider)
			VALUES (?, 'k', 'u', ?, 'claude', 1500, 'openai-compatible-x')`, id, store.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO request_attachments (request_id, attachment_chars, images, image_tokens)
			VALUES (?, 436372, 1, 1600)`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
				model, provider, uncached_input, cache_read, cache_write,
				output, reasoning, token_source, convention, served_chars, settled_at)
			VALUES (?, 'a', 'served', 'k', 'u', 'mo-hinh-e', 'openai-compatible-x',
				1000, 0, 0, 100, 900, 'upstream', 'independent', 1500, ?)`, id, store.Now()); err != nil {
			t.Fatal(err)
		}
	}

	state, err := MeasureRatios(db)
	if err != nil {
		t.Fatalf("đo tỷ lệ: %v", err)
	}
	r, ok := state.ByModel["mo-hinh-e|claude"]
	if !ok {
		t.Fatalf("thiếu bản riêng: %+v", state.ByModel)
	}
	if !nearRatio(r.Input, 4.0) {
		t.Errorf("vào = %v, muốn khoảng 4,0: thân có đính kèm vẫn vào mẫu", r.Input)
	}
	if !nearRatio(r.Output, 4.0) {
		t.Errorf("ra = %v, muốn khoảng 4,0: lượt có suy luận vẫn vào mẫu", r.Output)
	}
}
