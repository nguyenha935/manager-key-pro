package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Số máy chủ tự đếm ở khung mở đầu, đi hết đường chốt tiền: luồng đã dịch chạy
// trọn ghi số ấy lại để học hệ số, luồng bị cắt dùng số ấy nhân hệ số.

func (h *harness) sốMáyChủĐếm(requestID string) (int64, bool) {
	h.t.Helper()
	var n int64
	if err := h.db.SQL().QueryRow(`SELECT opening_input FROM request_opening_counts
		WHERE request_id = ?`, requestID).Scan(&n); err != nil {
		return 0, false
	}
	return n, true
}

// TestLuongDichChayTronGhiSoMayChuDem: luồng đã dịch ghi số máy chủ đếm, luồng
// Claude gốc thì không, vì ở đó khung mở đầu là lời khai thật.
func TestLuongDichChayTronGhiSoMayChuDem(t *testing.T) {
	h := newHarness(t)
	h.chuẩnBịHermes()
	h.admit("g1", true, `{"messages":[]}`)
	h.picked("g1", credHermes)
	h.chạyKhungDịch("g1")
	if n, ok := h.sốMáyChủĐếm("g1"); !ok || n != 1000 {
		t.Fatalf("số máy chủ đếm %d (%v), muốn 1.000", n, ok)
	}

	h.admit("g2", true, `{"messages":[]}`)
	h.picked("g2", "claude:oauth:B")
	h.chạyKhungDịch("g2")
	if n, ok := h.sốMáyChủĐếm("g2"); ok {
		t.Fatalf("luồng Claude gốc mà vẫn ghi số máy chủ đếm %d", n)
	}
}

// TestLuongDichBiCatNhanHeSoCuaModel: khách ngắt sau khi có chữ, trước khung
// usage cuối. Chiều vào là 1.000 × 0,8 chứ không phải 1.000 của khung mở đầu.
func TestLuongDichBiCatNhanHeSoCuaModel(t *testing.T) {
	cũ := tokens.CurrentState()
	t.Cleanup(func() { tokens.SetState(cũ) })
	tokens.SetState(tokens.State{OpeningFactors: map[string]tokens.OpeningFactor{
		testModel: {Value: 0.8, Samples: 50},
	}})

	h := newHarness(t)
	h.chuẩnBịHermes()
	h.admit("g3", true, `{"messages":[]}`)
	h.picked("g3", credHermes)
	h.chunk("g3", 0, frameStart(1000, 0))
	h.chunk("g3", 1, frameText("khách đã đọc đoạn này rồi mới ngắt"))
	h.complete("g3", "canceled", 0, "context canceled")

	var vào int64
	var nguồn, ghiChú string
	if err := h.db.SQL().QueryRow(`SELECT uncached_input + cache_read + cache_write,
		token_source, token_note FROM settlements
		WHERE request_id = 'g3' AND attempt_key = 'served'`).Scan(&vào, &nguồn, &ghiChú); err != nil {
		t.Fatal(err)
	}
	if vào != 800 || nguồn != "estimated" || !strings.Contains(ghiChú, "hệ số hiệu chỉnh 0.800") {
		t.Fatalf("token vào %d, nguồn %q, ghi chú %q; muốn 800 từ hệ số 0,8", vào, nguồn, ghiChú)
	}
}
