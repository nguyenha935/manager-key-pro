package plans

import "testing"

func dòng(id, scope string, total, used int64) KeyPackage {
	t := total
	p := KeyPackage{ID: id, Dimension: DimensionCredit, QuotaMode: ModeLifetime,
		TotalAmount: &t, UsedRaw: used, Status: StatusActive, ValidUntil: NoDeadline}
	if scope != "" {
		p.ScopeModels = []string{scope}
	}
	return p
}

// Nhóm "tổng 1000, trong đó opus 200": opus tính vào cả hai, model khác chỉ
// tính vào dòng tổng; dòng opus đầy thì chỉ opus bị chặn.
func TestNhomPhucVuTheoPhamViModel(t *testing.T) {
	g := Group{Members: []KeyPackage{dòng("tong", "", 1000, 100), dòng("opus", "claude-opus-*", 200, 200)}}
	if g.ServesModel(1, "claude-opus-5", "claude-opus-5") {
		t.Fatal("dòng opus đã đầy mà nhóm vẫn nhận lượt opus")
	}
	if !g.ServesModel(1, "gpt-6", "gpt-6") {
		t.Fatal("dòng opus đầy chặn luôn model khác")
	}
	// Tên khách gọi khớp phạm vi dù tên đã giải không khớp: như gate model của gói.
	if g.ServesModel(1, "claude-opus-5", "anthropic/opus") {
		t.Fatal("phạm vi phải khớp bằng tên khách gọi hoặc tên đã giải")
	}
	g.Members[1].UsedRaw = 0
	if !g.ServesModel(1, "claude-opus-5", "claude-opus-5") {
		t.Fatal("dòng opus còn chỗ mà nhóm từ chối lượt opus")
	}
	g.Members[0].UsedRaw = 1000
	if g.ServesModel(1, "gpt-6", "gpt-6") {
		t.Fatal("dòng tổng đầy mà nhóm vẫn nhận lượt")
	}
}

// Nhóm chỉ có dòng riêng cho model khác thì không phục vụ lượt này: nếu không,
// lượt ấy chạy mà không dòng nào đếm.
func TestNhomKhongCoDongChoModelThiKhongPhucVu(t *testing.T) {
	g := Group{Members: []KeyPackage{dòng("opus", "claude-opus-*", 200, 0)}}
	if g.ServesModel(1, "gpt-6", "gpt-6") {
		t.Fatal("nhóm chỉ có dòng opus mà nhận lượt gpt")
	}
	if !g.ServesModel(1, "claude-opus-5", "") {
		t.Fatal("nhóm chỉ có dòng opus mà từ chối lượt opus")
	}
}

func TestChuanHoaPhamVi(t *testing.T) {
	got := NormalizeScopeModels([]string{" b ", "a", "", "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("chuẩn hoá ra %v, muốn [a b]", got)
	}
}

// Cùng đơn vị, cùng chu kỳ: khác phạm vi thì hợp lệ, cùng phạm vi thì trùng.
func TestDongCungChuKyKhacPhamViHopLe(t *testing.T) {
	n := int64(1)
	ok := []Window{{Dimension: DimensionToken, WindowHours: 24, TotalAmount: &n},
		{Dimension: DimensionToken, WindowHours: 24, TotalAmount: &n, ScopeModels: []string{"claude-opus-*"}}}
	if err := ValidateWindows(ok); err != nil {
		t.Fatalf("hai dòng khác phạm vi bị từ chối: %v", err)
	}
	trùng := append(ok, Window{Dimension: DimensionToken, WindowHours: 24, TotalAmount: &n,
		ScopeModels: []string{" claude-opus-* "}})
	if err := ValidateWindows(trùng); err == nil {
		t.Fatal("hai dòng cùng phạm vi mà không bị coi là trùng")
	}
}
