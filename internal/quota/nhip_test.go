package quota

import (
	"context"
	"testing"
	"time"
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

	if !anyDue([]Row{quáMốc}, now, false, tuổiDài) {
		t.Fatal("một hàng đã quá mốc làm mới mà không tới hạn: tiền đề của phép kiểm sai")
	}
	// Năm lần lỗi: sàn là 30 giây nhân 2^5, tức mười sáu phút. Mới sáu mươi
	// giây nên phải NGHỈ, dù hàng kia đã quá mốc.
	if anyDue([]Row{quáMốc, dấuLỗi}, now, false, tuổiDài) {
		t.Error("hàng quá mốc vẫn vô hiệu hoá được khoảng nghỉ của lần thất bại")
	}
	// Và nút dò tay vẫn phải đi qua được, vì người bấm chỉ chịu sàn ba mươi giây.
	if !anyDue([]Row{quáMốc, dấuLỗi}, now, true, tuổiDài) {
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
		[]Target{{AuthID: "cre-1", Provider: "quota-thu-xoa-dau"}}, 1_000_000, 0)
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

// TestRefreshDungKhiPluginTat: tắt plugin thì lượt dò dừng ở credential kế tiếp,
// để Close không phải chờ hết cả lượt.
func TestRefreshDungKhiPluginTat(t *testing.T) {
	db := mởDB(t)
	Register("quota-thu-tat", "", probeCóBể{})
	var mụcTiêu []Target
	for _, id := range []string{"t-1", "t-2", "t-3"} {
		thêmCredential(t, db, id, "quota-thu-tat", "oauth", "")
		mụcTiêu = append(mụcTiêu, Target{AuthID: id, Provider: "quota-thu-tat"})
	}
	ctx, tắt := context.WithCancel(context.Background())
	tắt()
	if rep := Refresh(ctx, db, &fakeHost{status: 200, body: `{}`}, mụcTiêu, 1_000_000, 0); rep.ĐãDò != 0 {
		t.Errorf("plugin đã tắt mà vẫn dò %d credential", rep.ĐãDò)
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

// TRẦN MỖI LƯỢT ĐẾM SỐ LẦN DÒ THẬT, KHÔNG ĐẾM SỐ CREDENTIAL ĐƯỢC XÉT.
//
// Đo trên máy thật lúc 10:23: hai credential mang dấu thất bại xếp thứ 53 và 54
// trên 54, còn ba credential đứng ĐẦU hàng giữ mốc thử của gần hai ngày trước.
// Nguyên nhân: phần nối dây cắt targets[:8] trước khi Refresh hỏi anyDue, và
// credential chưa tới hạn bị bỏ qua mà không dịch mốc thử, nên lượt sau nó vẫn
// đứng đầu và vẫn chiếm một suất. Tám suất bị những credential không có việc gì
// làm chiếm hết.
func TestTrầnĐếmSốLầnDòChứKhôngĐếmSốCredentialXét(t *testing.T) {
	db := mởDB(t)
	Register("quota-thu-tran", "", probeCóBể{})

	// Ba credential CHƯA tới hạn: bản chụp còn tươi, mốc làm mới còn xa.
	// Chúng đứng đầu hàng và bản trước để chúng chiếm hết suất.
	for _, id := range []string{"a-tuoi-1", "a-tuoi-2", "a-tuoi-3"} {
		o := FromUsedTotal(1, 100, DimRequest)
		o.AuthID, o.Scope, o.Source = id, "chính", "probe:có-bể"
		o.ResetAt = 9_000_000_000_000
		if err := Save(db, o, 1_000); err != nil {
			t.Fatal(err)
		}
	}
	// Và hai credential THẬT SỰ tới hạn: chưa dò lần nào.
	mụcTiêu := []Target{
		{AuthID: "a-tuoi-1", Provider: "quota-thu-tran"},
		{AuthID: "a-tuoi-2", Provider: "quota-thu-tran"},
		{AuthID: "a-tuoi-3", Provider: "quota-thu-tran"},
		{AuthID: "z-toi-han-1", Provider: "quota-thu-tran"},
		{AuthID: "z-toi-han-2", Provider: "quota-thu-tran"},
	}

	h := &fakeHost{status: 200, body: `{}`}
	// Trần 2: phải dò ĐÚNG hai cái tới hạn, không phải đứng lại ở ba cái tươi.
	rep := Refresh(context.Background(), db, h, mụcTiêu, 2_000, 2)
	if rep.ĐãDò != 2 {
		t.Fatalf("dò %d lần, muốn đúng 2 theo trần: %s", rep.ĐãDò, rep)
	}
	if rep.ChưaĐếnH != 3 {
		t.Errorf("bỏ qua %d credential chưa tới hạn, muốn 3: trần không được"+
			" dừng lại ở chúng", rep.ChưaĐếnH)
	}
	for _, id := range []string{"z-toi-han-1", "z-toi-han-2"} {
		hàng, _ := Load(db, id)
		if len(hàng) == 0 {
			t.Errorf("%s tới hạn mà không được dò: trần vẫn đang đếm sai vế", id)
		}
	}
}

// Trần bằng 0 là không giới hạn, đường của người bấm nút dùng nó.
func TestTrầnBằngKhôngLàKhôngGiớiHạn(t *testing.T) {
	db := mởDB(t)
	Register("quota-thu-tran-0", "", probeCóBể{})
	mụcTiêu := make([]Target, 0, 5)
	for i := 0; i < 5; i++ {
		mụcTiêu = append(mụcTiêu, Target{
			AuthID: "cre-" + string(rune('a'+i)), Provider: "quota-thu-tran-0"})
	}
	h := &fakeHost{status: 200, body: `{}`}
	rep := Refresh(context.Background(), db, h, mụcTiêu, 1_000, 0)
	if rep.ĐãDò != 5 {
		t.Errorf("dò %d lần, muốn cả 5 vì trần bằng 0: %s", rep.ĐãDò, rep)
	}
}

// NGUỒN BỊ ĐỘNG KHÔNG ĐƯỢC DỊCH MỐC THỬ.
//
// attempted_at nghĩa là "ta đã GỌI API hạn mức của nhà cung cấp", và nó là cơ
// sở của sàn ba mươi giây cùng khoảng nghỉ sau thất bại. Một con số đọc từ tiêu
// đề của một phản hồi thường không gọi ai cả.
//
// Đo trên máy thật: hai credential codex mang dấu thất bại hơn hai vạn lần có
// attempted_at MỚI NHẤT trong cả đàn, chỉ vì một request thật vừa đi qua chúng,
// nên thứ tự "lâu chưa thử nhất trước" đẩy chúng xuống cuối và vòng dò không
// bao giờ tới. Bảy credential có nguồn bị động đều nằm trong hình ấy; kiro và
// antigravity thì không, vì chúng không có nguồn bị động. Vòng vẫn quay, nhưng
// quay thiếu đúng nhóm cần nhất.
func TestNguồnBịĐộngKhôngDịchMốcThử(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "cre-1", "codex", "oauth", "")

	// Một lần dò CHỦ ĐỘNG lúc 1.000: mốc thử phải là 1.000.
	chủ := FromRemainingPercent(50, DimPercent)
	chủ.AuthID, chủ.Scope, chủ.Source = "cre-1", "primary", "probe:codex"
	if err := Save(db, chủ, 1_000); err != nil {
		t.Fatalf("ghi bản chụp chủ động: %v", err)
	}
	hàng, _ := Load(db, "cre-1")
	if len(hàng) != 1 || hàng[0].AttemptedAt != 1_000 {
		t.Fatalf("sau lần dò chủ động, mốc thử = %+v, muốn 1000", hàng)
	}

	// Rồi một con số BỊ ĐỘNG tới lúc 9.000.000: observed_at phải tiến, mốc thử
	// phải ĐỨNG YÊN.
	bị := FromRemainingPercent(40, DimPercent)
	bị.AuthID, bị.Scope, bị.Source = "cre-1", "primary", "header:codex"
	if err := SaveObserved(db, bị, 9_000_000); err != nil {
		t.Fatalf("ghi bản chụp bị động: %v", err)
	}
	hàng, _ = Load(db, "cre-1")
	if len(hàng) != 1 {
		t.Fatalf("mong một bể, ra %d", len(hàng))
	}
	if hàng[0].ObservedAt != 9_000_000 {
		t.Errorf("observed_at = %d, muốn 9.000.000: con số bị động vẫn là một lần ĐỌC ĐƯỢC",
			hàng[0].ObservedAt)
	}
	if hàng[0].AttemptedAt != 1_000 {
		t.Errorf("attempted_at = %d, muốn giữ 1.000: nguồn bị động không gọi ai"+
			" nên không được dịch mốc thử", hàng[0].AttemptedAt)
	}
	if pct, _ := hàng[0].PercentUsed(); pct != 60 {
		t.Errorf("mức đã dùng = %v, muốn 60 của con số bị động mới", pct)
	}
}

// Và một credential CHỈ có nguồn bị động vẫn phải vào được vòng dò, chứ không
// bị mốc thử bằng không loại ra.
func TestChỉCóNguồnBịĐộngVẫnVàoVòngDò(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "aaa-co-bi-dong", "codex", "oauth", "")
	thêmCredential(t, db, "zzz-vua-do-chu-dong", "codex", "oauth", "")

	bị := FromRemainingPercent(40, DimPercent)
	bị.AuthID, bị.Scope, bị.Source = "aaa-co-bi-dong", "primary", "header:codex"
	if err := SaveObserved(db, bị, 9_000_000); err != nil {
		t.Fatal(err)
	}
	chủ := FromRemainingPercent(40, DimPercent)
	chủ.AuthID, chủ.Scope, chủ.Source = "zzz-vua-do-chu-dong", "primary", "probe:codex"
	if err := Save(db, chủ, 8_000_000); err != nil {
		t.Fatal(err)
	}

	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("mong 2 mục tiêu, ra %d", len(targets))
	}
	// Credential chỉ có nguồn bị động có mốc thử 0, tức LÂU NHẤT, nên nó đứng
	// đầu: nó là cái chưa từng được dò thật.
	if targets[0].AuthID != "aaa-co-bi-dong" {
		t.Errorf("mục tiêu đầu là %q, muốn credential chưa từng được dò chủ động",
			targets[0].AuthID)
	}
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

// probeTheoGiờ khai 1 trên 50 trong ngày đầu và 50 trên 50 từ ngày thứ hai, với mốc làm mới
// cách ba mươi ngày, như bể tháng của kiro.
type probeTheoGiờ struct {
	cadence Cadence
	gọi     *int
}

func (probeTheoGiờ) Kind() string       { return "probe:theo-giờ" }
func (p probeTheoGiờ) Cadence() Cadence { return p.cadence }
func (probeTheoGiờ) NeedsOAuth() bool   { return false }
func (p probeTheoGiờ) Probe(_ context.Context, _ Host, _ Credential, now int64) ([]Observation, error) {
	*p.gọi++
	dùng := 1.0
	if now >= mộtNgày {
		dùng = 50
	}
	o := FromUsedTotal(dùng, 50, DimRequest)
	o.Scope, o.ResetAt = "tháng", 30*mộtNgày
	return []Observation{o}, nil
}

const mộtNgày = int64(24 * time.Hour / time.Millisecond)

// TestSoHanMucKhongDungYenCaKy: con số phải được đọc lại giữa kỳ, không đợi tới mốc làm mới
// của nhà cung cấp, và đọc với nhịp vừa phải.
func TestSoHanMucKhongDungYenCaKy(t *testing.T) {
	for _, ca := range []struct {
		tên      string
		cadence  Cadence
		dùng     bool
		ítNhất   int
		nhiềuLắm int
	}{
		{"bể dài, đang dùng", CadenceLong, true, 8, 9},
		{"bể ngắn, nằm yên", CadenceShort, false, 8, 9},
		{"bể ngắn, đang dùng", CadenceShort, true, 90, 97},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			db := mởDB(t)
			gọi := 0
			Register("quota-thu-tuoi", "", probeTheoGiờ{ca.cadence, &gọi})
			mụcTiêu := []Target{{AuthID: "cre-1", Provider: "quota-thu-tuoi"}}
			for now := int64(1); now < 2*mộtNgày; now += (5 * time.Minute).Milliseconds() {
				if ca.dùng {
					thêmDòngChốt(t, db, "cre-1", now, 100)
				}
				Refresh(context.Background(), db, &fakeHost{status: 200, body: `{}`}, mụcTiêu, now, 8)
			}
			hàng, err := Load(db, "cre-1")
			if err != nil || len(hàng) != 1 {
				t.Fatalf("đọc bể: %+v %v", hàng, err)
			}
			if pct, _ := hàng[0].PercentUsed(); pct != 100 {
				t.Errorf("nhà cung cấp báo đã cạn mà bảng còn ghi %v%%", pct)
			}
			if gọi < ca.ítNhất || gọi > ca.nhiềuLắm {
				t.Errorf("gọi nhà cung cấp %d lần trong hai ngày, muốn từ %d tới %d", gọi, ca.ítNhất, ca.nhiềuLắm)
			}
		})
	}
}

// TestTieuDeVuaDocThiKhongGoi: tiêu đề phản hồi vừa cho con số mới thì không tốn lượt dò, dù
// lần dò trước đã lâu.
func TestTieuDeVuaDocThiKhongGoi(t *testing.T) {
	now := 10 * mộtNgày
	còn := FromRemainingPercent(40, DimPercent)
	còn.ObservedAt, còn.ResetAt = now-60_000, now+mộtNgày
	thử := now - mộtNgày
	if anyDue([]Row{{Observation: còn, AttemptedAt: thử}}, now, false, tuổiNgắn) {
		t.Error("con số vừa đọc từ tiêu đề mà vẫn dò lại")
	}
	còn.ObservedAt = thử
	if !anyDue([]Row{{Observation: còn, AttemptedAt: thử}}, now, false, tuổiNgắn) {
		t.Error("con số đã cũ một ngày mà không dò lại")
	}
}
