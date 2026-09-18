package quota

import (
	"context"
	"testing"
)

// MỘT HÀNG CŨ KHÔNG ĐƯỢC VÔ HIỆU HOÁ KHOẢNG NGHỈ.
//
// Đo trên máy thật: một credential có hàng từ nguồn bị động đã quá mốc làm mới,
// và hàng ấy chỉ tươi lại khi có request đi qua. Bản trước hỏi tới hạn bằng
// phép HOẶC trên từng hàng, nên hàng ấy luôn tới hạn, nên credential luôn tới
// hạn, nên khoảng nghỉ của những lần thất bại không bao giờ áp được: dò lỗi rồi
// lại dò lỗi, không nghỉ một lượt nào.
func TestHàngCũKhôngVôHiệuHoáKhoảngNghỉ(t *testing.T) {
	now := int64(10_000_000)
	quáMốc := Row{Observation: Observation{
		ObservedAt: now - 9_000_000, ResetAt: now - 8_000_000}}
	dấuLỗi := Row{AttemptedAt: now - 60_000, FailCount: 5}

	if !anyDue([]Row{quáMốc}, now, false) {
		t.Fatal("một hàng đã quá mốc làm mới mà không tới hạn: tiền đề của phép kiểm sai")
	}
	// Năm lần lỗi: sàn là 30 giây nhân 2^5, tức mười sáu phút. Mới sáu mươi
	// giây nên phải NGHỈ, dù hàng kia đã quá mốc.
	if anyDue([]Row{quáMốc, dấuLỗi}, now, false) {
		t.Error("hàng quá mốc vẫn vô hiệu hoá được khoảng nghỉ của lần thất bại")
	}
	// Và nút dò tay vẫn phải đi qua được, vì người bấm chỉ chịu sàn ba mươi giây.
	if !anyDue([]Row{quáMốc, dấuLỗi}, now, true) {
		t.Error("nút dò tay bị khoảng nghỉ của vòng định kỳ khoá")
	}
}

// MỘT LẦN THÀNH CÔNG XOÁ DẤU THẤT BẠI, NHƯNG KHÔNG XOÁ BỂ THẬT.
//
// Dấu thất bại và bể "nhà cung cấp không khai" DÙNG CHUNG phạm vi rỗng, nên
// một câu xoá chỉ lọc theo phạm vi sẽ xoá luôn cái bể mà cả gói này tồn tại để
// phân biệt với số không. Phép kiểm này canh đúng chỗ ấy: nó đã bắt được lỗi
// trong bản sửa đầu, trước khi nó ra máy thật.
func TestXoáDấuThấtBạiKhôngXoáBểThật(t *testing.T) {
	db := mởDB(t)

	// cre-1: chưa từng đọc được lần nào, chỉ có dấu thất bại.
	if err := MarkAttempt(db, "cre-1", "", 1000, "hỏng tạm"); err != nil {
		t.Fatalf("ghi dấu thất bại: %v", err)
	}
	// cre-2: nhà cung cấp ĐÃ trả lời, và lời trả lời là "không khai con số".
	// Đây là một bể thật, và nó cũng nằm ở phạm vi rỗng.
	không := NoReading(DimPercent)
	không.AuthID = "cre-2"
	không.Source = "probe:thử"
	if err := Save(db, không, 5000); err != nil {
		t.Fatalf("ghi bể không khai: %v", err)
	}

	if err := ClearFailureMark(db, "cre-1"); err != nil {
		t.Fatalf("xoá dấu cre-1: %v", err)
	}
	if err := ClearFailureMark(db, "cre-2"); err != nil {
		t.Fatalf("xoá dấu cre-2: %v", err)
	}

	một, _ := Load(db, "cre-1")
	if len(một) != 0 {
		t.Errorf("dấu thất bại còn lại sau một lần dò thành công: %+v", một)
	}
	hai, _ := Load(db, "cre-2")
	if len(hai) != 1 {
		t.Fatalf("xoá mất bể thật của cre-2, còn %d hàng", len(hai))
	}
	if hai[0].RemainingPercent != nil {
		t.Error("bể không khai bị biến thành có số")
	}
}

// Và đường dò phải thật sự gọi phép xoá ấy sau một lần thành công.
func TestRefreshXoáDấuSauKhiDòĐược(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "cre-1", "quota-thu-xoa-dau", "oauth", "")
	if err := MarkAttempt(db, "cre-1", "", 1000, "hỏng tạm"); err != nil {
		t.Fatalf("ghi dấu thất bại: %v", err)
	}
	trước, _ := Load(db, "cre-1")
	if len(trước) != 1 || trước[0].FailCount != 1 || trước[0].ObservedAt != 0 {
		t.Fatalf("tiền đề sai, dấu thất bại ra %+v", trước)
	}

	Register("quota-thu-xoa-dau", "", probeCóBể{})
	h := &fakeHost{status: 200, body: `{}`}
	rep := Refresh(context.Background(), db, h,
		[]Target{{AuthID: "cre-1", Provider: "quota-thu-xoa-dau"}}, 1_000_000)
	if rep.ĐãDò != 1 || rep.CóSố != 1 {
		t.Fatalf("không dò được: %s", rep)
	}
	sau, _ := Load(db, "cre-1")
	if len(sau) != 1 {
		t.Fatalf("mong đúng một bể sau khi dò, ra %d: %+v", len(sau), sau)
	}
	if sau[0].Scope != "chính" {
		t.Errorf("bể còn lại là %q, muốn bể thật; dấu phạm vi rỗng phải bị xoá",
			sau[0].Scope)
	}
}

// probeCóBể luôn trả một bể có phạm vi và có số, để phân biệt được với dấu thử.
type probeCóBể struct{}

func (probeCóBể) Kind() string     { return "probe:có-bể" }
func (probeCóBể) Cadence() Cadence { return CadenceShort }
func (probeCóBể) NeedsOAuth() bool { return false }
func (probeCóBể) Probe(_ context.Context, _ Host, cred Credential, _ int64) ([]Observation, error) {
	o := FromUsedTotal(1, 100, DimRequest)
	o.AuthID = cred.AuthID
	o.Scope = "chính"
	return []Observation{o}, nil
}

// CỬA SỔ MỖI LƯỢT PHẢI QUAY VÒNG.
//
// Bản trước xếp "chưa dò lần nào trước", và nó chỉ đúng ở lượt quét nguội đầu:
// khi mọi credential đã có hàng thì khoá xếp bằng nhau hết, thứ tự rơi về id, và
// cửa sổ tám credential ghim cứng vào đúng tám id đầu mãi mãi. Trên máy thật
// điều đó nghĩa là 39 credential kiro không bao giờ được dò lại nữa.
func TestCửaSổQuayVòngTheoMốcThửLầnCuối(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "aaa-vua-thu", "codex", "oauth", "")
	thêmCredential(t, db, "zzz-lau-chua-thu", "codex", "oauth", "")
	// Cả hai đều đã có hàng, nên khoá "đã dò chưa" không phân biệt được chúng.
	if err := MarkAttempt(db, "aaa-vua-thu", "", 9_000_000, "x"); err != nil {
		t.Fatal(err)
	}
	if err := MarkAttempt(db, "zzz-lau-chua-thu", "", 1_000, "x"); err != nil {
		t.Fatal(err)
	}
	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("mong 2 mục tiêu, ra %d", len(targets))
	}
	if targets[0].AuthID != "zzz-lau-chua-thu" {
		t.Errorf("mục tiêu đầu là %q, muốn credential lâu chưa thử nhất dù id"+
			" của nó xếp sau", targets[0].AuthID)
	}
}
