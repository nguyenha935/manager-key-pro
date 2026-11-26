package plans

import "testing"

func TestRefMatchesHaiHinhDang(t *testing.T) {
	refs := []string{"kiro", "codex:a.json", "claude:claude:apikey:fd74"}
	cases := []struct {
		provider, id string
		want         bool
	}{
		{"kiro", "bat-ky.json", true},
		{"codex", "a.json", true},
		{"codex", "b.json", false},
		{"claude", "claude:apikey:fd74", true},
		{"", "a.json", false},
		{"gemini", "", false},
	}
	for _, c := range cases {
		if got := RefMatches(refs, c.provider, c.id); got != c.want {
			t.Errorf("RefMatches(%s, %s) = %v, muốn %v", c.provider, c.id, got, c.want)
		}
	}
}

func dòngNguồn(id, ref string, total, used int64) KeyPackage {
	p := dòng(id, "", total, used)
	if ref != "" {
		p.ScopeRefs = []string{ref}
	}
	return p
}

// Dòng theo nguồn đầy KHÔNG chặn nhóm: nó chỉ loại nguồn của nó. Dòng chung đầy
// thì chặn.
func TestRouteForDongTheoNguon(t *testing.T) {
	g := Group{Members: []KeyPackage{dòngNguồn("chung", "", 1000, 0), dòngNguồn("kiro", "kiro", 10, 10)}}
	r := g.RouteFor(1, "m", "m")
	if !r.Serves || !r.Common || len(r.FullRefs) != 1 || r.FullRefs[0] != "kiro" || len(r.OpenRefs) != 0 {
		t.Fatalf("route %+v, muốn phục vụ, có dòng chung, kiro đầy", r)
	}
	g.Members[0].UsedRaw = 1000
	if g.RouteFor(1, "m", "m").Serves {
		t.Fatal("dòng chung đầy mà nhóm vẫn nhận lượt")
	}
}

// Nhóm chỉ có dòng theo nguồn: nhận lượt khi còn ít nhất một nguồn còn chỗ, và
// lượt chỉ chạy được trên các nguồn ấy.
func TestRouteForChiCoDongTheoNguon(t *testing.T) {
	g := Group{Members: []KeyPackage{dòngNguồn("kiro", "kiro", 10, 0), dòngNguồn("codex", "codex", 10, 10)}}
	r := g.RouteFor(1, "m", "m")
	if !r.Serves || r.Common || len(r.OpenRefs) != 1 || r.OpenRefs[0] != "kiro" {
		t.Fatalf("route %+v, muốn phục vụ qua kiro", r)
	}
	g.Members[0].UsedRaw = 10
	if g.RouteFor(1, "m", "m").Serves {
		t.Fatal("mọi nguồn đều đầy mà nhóm vẫn nhận lượt")
	}
}

func TestAppliesToCallKhopNguon(t *testing.T) {
	p := dòngNguồn("kiro", "kiro", 10, 0)
	if !p.AppliesToCall("m", "m", "kiro", "x.json") {
		t.Fatal("dòng nguồn kiro không tính cho lượt chạy trên kiro")
	}
	if p.AppliesToCall("m", "m", "codex", "x.json") {
		t.Fatal("dòng nguồn kiro tính cho lượt chạy trên codex")
	}
	if !dòngNguồn("chung", "", 10, 0).AppliesToCall("m", "m", "codex", "x.json") {
		t.Fatal("dòng chung không tính cho mọi nguồn")
	}
}

func TestTranTrenNguonKiemHinhDang(t *testing.T) {
	ok := SourceCap{Ref: "kiro", Dimension: DimensionCredit, Amount: 1, WindowHours: 24}
	if err := ValidateSourceCap(ok); err != nil {
		t.Fatalf("trần hợp lệ bị từ chối: %v", err)
	}
	for _, bad := range []SourceCap{
		{Ref: "", Dimension: DimensionCredit, Amount: 1, WindowHours: 24},
		{Ref: "kiro", Dimension: "lạ", Amount: 1, WindowHours: 24},
		{Ref: "kiro", Dimension: DimensionCredit, Amount: 0, WindowHours: 24},
		{Ref: "kiro", Dimension: DimensionCredit, Amount: 1, WindowHours: 0},
	} {
		if ValidateSourceCap(bad) == nil {
			t.Errorf("trần sai hình dạng mà qua: %+v", bad)
		}
	}
}
