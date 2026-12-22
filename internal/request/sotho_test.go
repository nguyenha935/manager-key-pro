package request

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Bản ghi usage.handle đi qua ĐÚNG pipeline của đường phản hồi. Ba phép kiểm
// dưới đây là ba thứ đường cũ (gọi thẳng Classify) không làm được.

// dựngRequestCóThân dựng một request trình khách claude với thân dài reqChars
// ký tự. Dòng request ghi auth_provider claude, như request c95b4416.
func dựngRequestCóThân(t *testing.T, db *store.DB, id string, reqChars int64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, started_at,
			source_format, model_resolved, auth_provider, request_chars, request_bytes)
		VALUES (?, 'k', 'u', 'chat', ?, 'claude', 'mo-hinh-x', 'claude', ?, ?)`,
		id, store.Now(), reqChars, reqChars); err != nil {
		t.Fatalf("dựng request %s: %v", id, err)
	}
}

// TestSoThoDiTheoNhaCungCapCuaBanGhi dựng lại lượt gọi thành công của request
// c95b4416. Dòng request ghi auth_provider claude vì credential claude được
// chọn đầu tiên và trả rỗng, rồi relay box phục vụ. Bản ghi của máy chủ là số thô
// của relay box: 48.166 vào ĐÃ gồm 44.032 đệm, tổng 49.352.
//
// Đọc theo nhà cung cấp của dòng request (claude, tách rời) là cộng phần đệm
// thêm một lần. Đường này chốt tiền cho lượt hỏng mà đã trả chữ.
func TestSoThoDiTheoNhaCungCapCuaBanGhi(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequestCóThân(t, db, "req-c95b", 180000)

	var in UsagePayload
	in.Provider = "openai-compatible-relay box"
	in.Detail.InputTokens = 48166
	in.Detail.OutputTokens = 1186
	in.Detail.ReasoningTokens = 643
	in.Detail.CachedTokens = 44032
	in.Detail.CacheReadTokens = 44032
	in.Detail.TotalTokens = 49352

	r, _ := e.reconcileUpstream(in, "req-c95b")
	if r.Shape.UncachedInput != 48166-44032 || r.Shape.CacheRead != 44032 {
		t.Fatalf("vào tươi %d, đệm đọc %d; muốn %d và 44032: bản ghi của relay box"+
			" đã gồm phần đệm", r.Shape.UncachedInput, r.Shape.CacheRead, 48166-44032)
	}
	if r.Shape.Total != 49352 {
		t.Fatalf("tổng = %d, muốn 49352 là total máy chủ ghi", r.Shape.Total)
	}
	if r.Source != tokens.SourceUpstream {
		t.Fatalf("nguồn = %q, muốn upstream: không con số nào bị thay", r.Source)
	}

	// Bản ghi không mang tổng thì không trọng tài nào cứu được: quy ước phải tự
	// đúng, tức phải đi theo nhà cung cấp của bản ghi và theo biểu diễn thô.
	in.Detail.TotalTokens = 0
	r, _ = e.reconcileUpstream(in, "req-c95b")
	if r.Shape.UncachedInput != 48166-44032 {
		t.Fatalf("không có tổng: vào tươi = %d, muốn %d", r.Shape.UncachedInput, 48166-44032)
	}
}

// TestSoThoDiQuaTrongTaiTheoTong: nhãn nhà cung cấp nói tập con, bộ số khai
// theo lối tách rời, và tổng khai phân xử được. Đường cũ không có trọng tài
// nên đọc nó là tập con: 10.000 token vào tươi thay vì 40.000.
func TestSoThoDiQuaTrongTaiTheoTong(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequestCóThân(t, db, "req-trong-tai", 280000)

	var in UsagePayload
	in.Provider = "openai-compatible-x"
	in.Detail.InputTokens = 40000
	in.Detail.CacheReadTokens = 30000
	in.Detail.OutputTokens = 500
	in.Detail.TotalTokens = 70500

	r, _ := e.reconcileUpstream(in, "req-trong-tai")
	if r.Shape.Convention != tokens.ConventionIndependent {
		t.Fatalf("quy ước = %q, muốn độc lập theo tổng đã khai", r.Shape.Convention)
	}
	if r.Shape.UncachedInput != 40000 || r.Shape.Total != 70500 {
		t.Fatalf("vào tươi %d, tổng %d; muốn 40000 và 70500",
			r.Shape.UncachedInput, r.Shape.Total)
	}
	if !strings.Contains(r.Note, "tổng phân xử") {
		t.Fatalf("thiếu ghi chú của trọng tài: %q", r.Note)
	}
}

// TestSoThoThieuTokenVaoThiUocLuong: bản ghi chỉ khai token ra, trong khi thân
// request có 40.000 ký tự. Chiều vào không thể bằng 0, nên nó phải được ước
// lượng và dòng ấy phải nói rõ là ước lượng.
func TestSoThoThieuTokenVaoThiUocLuong(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequestCóThân(t, db, "req-thieu-vao", 40000)

	var in UsagePayload
	in.Provider = "claude"
	in.Detail.OutputTokens = 800
	in.Detail.TotalTokens = 800

	r, _ := e.reconcileUpstream(in, "req-thieu-vao")
	if r.Shape.UncachedInput < 1000 {
		t.Fatalf("vào tươi = %d: thân 40.000 ký tự mà chiều vào gần như không",
			r.Shape.UncachedInput)
	}
	if r.Shape.Output != 800 {
		t.Fatalf("ra = %d, muốn 800: lời khai chiều ra vẫn đúng", r.Shape.Output)
	}
	if r.Source != tokens.SourceEstimated || !strings.Contains(r.Note, tokens.NoteInputVang) {
		t.Fatalf("nguồn %q, ghi chú %q: phải là ước lượng và ghi rõ vì sao", r.Source, r.Note)
	}
}

// TestSoThoCongTokenAnhKhiUocLuong: đường số thô đọc token ảnh từ số đo đính
// kèm của request, như đường phản hồi đọc từ cổng vào. Hai request cùng số ký
// tự, một có ảnh 640 token: phần ước lượng chiều vào phải lệch đúng 640.
func TestSoThoCongTokenAnhKhiUocLuong(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequestCóThân(t, db, "req-co-anh", 40000)
	dựngRequestCóThân(t, db, "req-khong-anh", 40000)
	if _, err := db.SQL().Exec(`
		INSERT INTO request_attachments (request_id, attachment_chars, images, image_tokens)
		VALUES ('req-co-anh', 436372, 1, 640)`); err != nil {
		t.Fatal(err)
	}

	var in UsagePayload
	in.Provider = "claude"
	in.Detail.OutputTokens = 800
	coAnh, _ := e.reconcileUpstream(in, "req-co-anh")
	khongAnh, _ := e.reconcileUpstream(in, "req-khong-anh")
	if d := coAnh.Shape.UncachedInput - khongAnh.Shape.UncachedInput; d != 640 {
		t.Fatalf("chiều vào lệch %d, muốn 640 token ảnh", d)
	}
}
