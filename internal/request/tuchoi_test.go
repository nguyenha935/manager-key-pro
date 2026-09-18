package request

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// Bộ kiểm này canh phép ghép mã từ chối KHÔNG CẦN BẢN VÁ của máy chủ.
//
// Hook chọn credential của máy chủ bản nguyên gốc không mang mã request. Bản
// trước giải bằng một bản vá vào mã nguồn máy chủ; bản này ghép theo key và
// model trong bộ nhớ của chính plugin. Mọi đường không ghép được phải IM LẶNG
// lùi về nhãn cũ, chứ không được gắn bừa lên một hàng khác.

func engineThử(fs ...*flow) *Engine {
	e := &Engine{}
	for _, f := range fs {
		e.register(f)
	}
	return e
}

func TestGhépMãTừChốiTheoKeyVàModel(t *testing.T) {
	f := &flow{RequestID: "r1", KeyID: "k1", Model: "gpt-5.6-terra", StartedAt: 100}
	e := engineThử(f,
		&flow{RequestID: "r2", KeyID: "k-khac", Model: "gpt-5.6-terra", StartedAt: 100},
		&flow{RequestID: "r3", KeyID: "k1", Model: "model-khac", StartedAt: 100},
	)
	if !e.NoteSchedulerRefusalByKey("k1", "gpt-5.6-terra", outcome.CodeProviderNotAllowed) {
		t.Fatal("không ghép được, trong khi có đúng một hàng khớp cả key lẫn model")
	}
	if f.SchedulerRefusal != outcome.CodeProviderNotAllowed {
		t.Errorf("hàng khớp mang mã %q", f.SchedulerRefusal)
	}
	for _, khac := range []string{"r2", "r3"} {
		g, _ := e.lookup(khac)
		if g.SchedulerRefusal != "" {
			t.Errorf("%s bị gắn mã oan: %q", khac, g.SchedulerRefusal)
		}
	}
}

// HAI REQUEST CÙNG KEY CÙNG MODEL: mỗi lần gọi gắn cho đúng MỘT hàng, và hai
// lần gọi thì cả hai hàng đều mang mã.
//
// Đây là chỗ phép ghép bị nghi là mơ hồ, và cũng là chỗ nó đúng: mỗi request
// có lượt chọn credential riêng, nên N request bị từ chối sinh N lời gọi. Thứ
// tự ghép giữa hai hàng giống nhau không xác định, nhưng số hàng mang mã và mã
// trên từng hàng đều đúng.
func TestHaiRequestGiốngNhauMỗiLầnGọiGắnMộtHàng(t *testing.T) {
	a := &flow{RequestID: "ra", KeyID: "k1", Model: "m", StartedAt: 100}
	b := &flow{RequestID: "rb", KeyID: "k1", Model: "m", StartedAt: 200}
	e := engineThử(a, b)

	if !e.NoteSchedulerRefusalByKey("k1", "m", outcome.CodeBindingUnavailable) {
		t.Fatal("lần gọi thứ nhất không ghép được")
	}
	đếm := func() int {
		n := 0
		for _, f := range []*flow{a, b} {
			if f.SchedulerRefusal != "" {
				n++
			}
		}
		return n
	}
	if đếm() != 1 {
		t.Fatalf("sau một lần gọi có %d hàng mang mã, muốn đúng 1", đếm())
	}
	// Lấy cái MỚI NHẤT trước, vì hook nổ ngay sau khi hàng vừa mở.
	if b.SchedulerRefusal == "" {
		t.Error("lần đầu không gắn cho hàng mới nhất")
	}
	if !e.NoteSchedulerRefusalByKey("k1", "m", outcome.CodeBindingUnavailable) {
		t.Fatal("lần gọi thứ hai không ghép được")
	}
	if đếm() != 2 {
		t.Fatalf("sau hai lần gọi có %d hàng mang mã, muốn 2", đếm())
	}
	// Lần thứ ba không còn hàng nào để gắn: phải nhường, không được ghi đè.
	if e.NoteSchedulerRefusalByKey("k1", "m", outcome.CodeProviderNotAllowed) {
		t.Error("lần thứ ba vẫn ghép, trong khi không còn hàng nào chưa mang mã")
	}
	for _, f := range []*flow{a, b} {
		if f.SchedulerRefusal != outcome.CodeBindingUnavailable {
			t.Errorf("mã bị ghi đè thành %q", f.SchedulerRefusal)
		}
	}
}

// Hàng đã chốt thì không gắn: chốt xong rồi thì mã không còn tác dụng gì, và
// gắn vào đó là che mất một hàng khác đáng được gắn.
func TestHàngĐãChốtThìKhôngGắn(t *testing.T) {
	f := &flow{RequestID: "r1", KeyID: "k1", Model: "m", StartedAt: 100, Finalized: true}
	e := engineThử(f)
	if e.NoteSchedulerRefusalByKey("k1", "m", outcome.CodeProviderNotAllowed) {
		t.Error("gắn mã lên hàng đã chốt")
	}
	if f.SchedulerRefusal != "" {
		t.Errorf("hàng đã chốt mang mã %q", f.SchedulerRefusal)
	}
}

// Không có hàng nào của key ấy thì nhường, không gắn bừa sang key khác.
func TestKhôngCóHàngNàoThìNhường(t *testing.T) {
	g := &flow{RequestID: "r1", KeyID: "k-khac", Model: "m", StartedAt: 100}
	e := engineThử(g)
	if e.NoteSchedulerRefusalByKey("k1", "m", outcome.CodeProviderNotAllowed) {
		t.Error("ghép được trong khi không hàng nào thuộc key ấy")
	}
	if g.SchedulerRefusal != "" {
		t.Errorf("gắn oan sang key khác: %q", g.SchedulerRefusal)
	}
}

// Model rỗng ở một phía thì bỏ vế model, ghép theo key: thà ghép theo key còn
// hơn không ghép được gì.
func TestModelRỗngThìGhépTheoKey(t *testing.T) {
	f := &flow{RequestID: "r1", KeyID: "k1", Model: "gpt-5.6-terra", StartedAt: 100}
	e := engineThử(f)
	if !e.NoteSchedulerRefusalByKey("k1", "", outcome.CodeProviderNotAllowed) {
		t.Fatal("model rỗng mà không ghép theo key")
	}
	if f.SchedulerRefusal != outcome.CodeProviderNotAllowed {
		t.Errorf("mã trên hàng là %q", f.SchedulerRefusal)
	}
}

// Tên model đã giải nguỵ trang cũng phải khớp: hàng giữ cả Model lẫn
// ModelResolved, và cổng chọn credential có thể nói theo tên nào cũng được.
func TestKhớpCảModelResolved(t *testing.T) {
	f := &flow{RequestID: "r1", KeyID: "k1", Model: "ten-nguy-trang",
		ModelResolved: "gpt-5.6-terra", StartedAt: 100}
	e := engineThử(f)
	if !e.NoteSchedulerRefusalByKey("k1", "gpt-5.6-terra", outcome.CodeProviderNotAllowed) {
		t.Fatal("không khớp qua ModelResolved")
	}
}

// Thiếu key hoặc thiếu mã thì không làm gì cả.
func TestThiếuKeyHoặcMãThìKhôngLàmGì(t *testing.T) {
	f := &flow{RequestID: "r1", KeyID: "k1", Model: "m", StartedAt: 100}
	e := engineThử(f)
	if e.NoteSchedulerRefusalByKey("", "m", outcome.CodeProviderNotAllowed) {
		t.Error("thiếu key mà vẫn ghép")
	}
	if e.NoteSchedulerRefusalByKey("k1", "m", "") {
		t.Error("thiếu mã mà vẫn ghép")
	}
	if f.SchedulerRefusal != "" {
		t.Errorf("hàng mang mã %q", f.SchedulerRefusal)
	}
}
