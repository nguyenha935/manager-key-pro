package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// quotaKhongBaoGioLamMoi là cổng hạn mức thật, trừ đúng một điều: lượt làm mới
// chu kỳ không làm gì cả.
//
// Nó dựng lại kịch bản tệ nhất mà bản trước gục ngã: không ai đẩy cửa sổ tới.
type quotaKhongBaoGioLamMoi struct{ quotaAdapter }

func (quotaKhongBaoGioLamMoi) RenewDue(string, int64) error { return nil }

// TestDungDanKhongPhuThuocVaoLuotLamMoi là phép kiểm quý nhất của đợt sửa này.
//
// Nó không hỏi "lượt làm mới có chạy không". Nó hỏi thẳng: NẾU KHÔNG AI LÀM MỚI
// GÌ CẢ thì một gói vừa đi qua ranh giới chu kỳ có còn phục vụ đúng không.
//
// Bản trước trả lời không, và 57 lượt từ chối oan trên production là cái giá.
// Bản này phải trả lời có, vì cửa sổ đang chạy được TÍNH chứ không được nhớ, và
// phần đã dùng của cửa sổ đã đóng bị đưa về 0 ngay trong chính câu trừ.
//
// Nếu một ngày nào đó phép kiểm này đỏ, nghĩa là tính đúng đắn đã lại trôi về
// phụ thuộc vào việc nhớ gọi một hàm trước khi đọc.
func TestDungDanKhongPhuThuocVaoLuotLamMoi(t *testing.T) {
	h := newHarness(t)
	h.engine = &request.Engine{
		DB:       h.db,
		Ledger:   money.Ledger{Quota: quotaKhongBaoGioLamMoi{quotaAdapter{db: h.db}}, Wallet: walletAdapter{}},
		Gate:     gateAdapter{db: h.db, served: func(string) (bool, bool) { return true, true }},
		Served:   alwaysServed{},
		Settings: settingsAdapter{db: h.db},
	}

	const window = int64(3600_000)
	id := h.attachRolling(1_000_000_000, 1)
	h.expireCycle(id, window)

	// Và cho hẳn phần đã dùng CẠN SẠCH trong cửa sổ đã đóng, để không còn đường
	// nào cho phép kiểm này qua một cách tình cờ.
	if _, err := h.db.SQL().Exec(
		`UPDATE key_packages SET used_amount = total_amount, used_cycle = cycle_start WHERE id = ?`,
		id); err != nil {
		t.Fatalf("đẩy cửa sổ đã đóng về trạng thái cạn: %v", err)
	}

	raw := h.admit("r50", true, `{}`)
	if đãChặn(raw) {
		t.Fatalf("không ai làm mới và request bị chặn: %s", raw)
	}
	if row := h.requestRow("r50"); row.ErrorCode == string(outcome.CodeQuotaExhausted) {
		t.Fatal("trả quota_exhausted cho một gói vừa bước sang cửa sổ mới")
	}

	// Phần đã dùng phải là của LƯỢT NÀY, không phải của cửa sổ đã đóng. Cổng
	// nhận không trừ trước, nên phải chạy xong lượt thì mới có phần dùng thật.
	h.picked("r50", "claude:oauth:A")
	h.body("r50", 200, thânXong)
	var used int64
	if err := h.db.SQL().QueryRow(
		`SELECT used_amount FROM key_packages WHERE id = ?`, id).Scan(&used); err != nil {
		t.Fatalf("đọc phần đã dùng: %v", err)
	}
	if used != giáMộtLượt {
		t.Fatalf("phần đã dùng = %d, muốn đúng phần của lượt này %d (không mang con số của cửa sổ đã đóng)", used, giáMộtLượt)
	}
}

// TestCanHanMucTrongCuaSoDangChayThiVanChan canh chiều ngược, để phép sửa không thành lỗ hổng:
// tiêu hết trong CHÍNH cửa sổ đang chạy thì vẫn phải bị chặn.
func TestCanHanMucTrongCuaSoDangChayThiVanChan(t *testing.T) {
	h := newHarness(t)
	id := h.attachRolling(1_000, 1)

	// Cạn sạch, và nhãn mang đúng cửa sổ đang chạy.
	if _, err := h.db.SQL().Exec(`
		UPDATE key_packages
		   SET used_amount = total_amount, used_cycle = ?
		 WHERE id = ?`, store.Now(), id); err != nil {
		t.Fatalf("đẩy dòng về trạng thái cạn: %v", err)
	}

	if raw := h.admit("r51", true, `{}`); !đãChặn(raw) {
		t.Fatal("gói cạn trong cửa sổ đang chạy mà request vẫn được cho qua")
	}
	if row := h.requestRow("r51"); row.ErrorCode != string(outcome.CodeQuotaExhausted) {
		t.Fatalf("mã lỗi = %q, muốn %q", row.ErrorCode, outcome.CodeQuotaExhausted)
	}
}
