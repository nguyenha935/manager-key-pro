package extraprov

import (
	"errors"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// quét giả một lần quét của đường embeddings trên cấu hình cho trước, và trả các hàng trang
// quản trị hiện.
func quét(t *testing.T, db *store.DB, units []ScanUnit, at int64) map[string]TargetRow {
	t.Helper()
	byID := map[string]ScanUnit{}
	var muốn []DesiredTarget
	for _, u := range units {
		byID[u.UnitID] = u
		for _, m := range u.Models {
			muốn = append(muốn, DesiredTarget{UnitID: u.UnitID, Model: m.Exposed(), Upstream: m.Name,
				Provider: u.Provider, Dialect: "openai", DetectedBy: DetectedByName})
		}
	}
	if _, err := SyncTargets(db, KindEmbed, muốn, byID, at); err != nil {
		t.Fatalf("SyncTargets: %v", err)
	}
	rows, err := ListTargets(db, KindEmbed)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]TargetRow{}
	for _, r := range rows {
		if r.SeenAt != 0 {
			out[r.Provider+"|"+r.Model] = r
		}
	}
	return out
}

func khối(nhà string, khoá []string, headers map[string]string, models ...string) []catalog.ConfigCredential {
	var out []catalog.ConfigCredential
	for _, k := range khoá {
		c := catalog.ConfigCredential{ID: nhà + ":" + k, Provider: nhà, Kind: "openai-compatibility", APIKey: k, Headers: headers}
		for _, m := range models {
			c.Models = append(c.Models, catalog.ConfigModel{Name: m})
		}
		out = append(out, c)
	}
	return out
}

// TestCongTacSongQuaDoiCauHinh: mã của cụm CPA băm từ khối cấu hình, nên thêm một
// model hay một header là mọi hàng của khối thành hàng mới, và model người vận hành
// đã tắt từng tự bật lại.
func TestCongTacSongQuaDoiCauHinh(t *testing.T) {
	hai := []string{"k1", "k2"}
	for tên, ca := range map[string]struct {
		tắt     string // rỗng: tắt cả đơn vị
		sau     []catalog.ConfigCredential
		bật     bool
		tắtLẻ   int
		đơnVịMớ bool
	}{
		"thêm model":                 {"", khối("nha-a", hai, nil, "e1", "e2"), false, 0, true},
		"thêm header":                {"", khối("nha-a", hai, map[string]string{"X-A": "1"}, "e1"), false, 0, true},
		"còn một khoá":               {"", khối("nha-a", hai[:1], nil, "e1"), false, 0, true},
		"không đổi gì":               {"", khối("nha-a", hai, nil, "e1"), false, 0, false},
		"tắt một khoá, thêm model":   {"nha-a:k2", khối("nha-a", hai, nil, "e1", "e2"), true, 1, true},
		"tắt một khoá, chỉ còn nó":   {"nha-a:k2", khối("nha-a", hai[1:], nil, "e1"), false, 1, true},
		"tắt một khoá, chỉ còn kia":  {"nha-a:k2", khối("nha-a", hai[:1], nil, "e1"), true, 0, true},
		"nhà khác không bị kéo theo": {"", append(khối("nha-a", hai, nil, "e1", "e2"), khối("nha-b", hai, nil, "e1")...), false, 0, true},
	} {
		t.Run(tên, func(t *testing.T) {
			db, _ := openTestDB(t)
			trước := BuildCPAScanUnits(catalog.HostCredentials{Credentials: khối("nha-a", hai, nil, "e1")})
			cũ := quét(t, db, trước, 1000)["nha-a|e1"]
			tắt := ca.tắt
			if tắt == "" {
				tắt = cũ.UnitID
			}
			if err := SetEnabled(db, KindEmbed, trước, tắt, "e1", false); err != nil {
				t.Fatal(err)
			}
			units := BuildCPAScanUnits(catalog.HostCredentials{Credentials: ca.sau})
			sau := quét(t, db, units, 2000)
			r := sau["nha-a|e1"]
			if (r.UnitID != cũ.UnitID) != ca.đơnVịMớ {
				t.Fatalf("tiền đề sai: đơn vị %s -> %s", cũ.UnitID, r.UnitID)
			}
			if r.Enabled != ca.bật || len(r.DisabledMembers) != ca.tắtLẻ {
				t.Errorf("e1 bật=%v, khoá tắt lẻ %v; muốn bật=%v, %d khoá", r.Enabled, r.DisabledMembers, ca.bật, ca.tắtLẻ)
			}
			for tên, r := range sau {
				if tên != "nha-a|e1" && !r.Enabled {
					t.Errorf("%s bị tắt theo", tên)
				}
			}
			// Lần quét sau không đổi gì thêm.
			if lại := quét(t, db, units, 3000)["nha-a|e1"]; lại.Enabled != r.Enabled || len(lại.DisabledMembers) != len(r.DisabledMembers) {
				t.Errorf("lần quét kế đổi công tắc: %+v", lại)
			}
			// Và bật lại được.
			if err := SetEnabled(db, KindEmbed, units, r.UnitID, "e1", true); err != nil {
				t.Fatal(err)
			}
			if lại := quét(t, db, units, 4000)["nha-a|e1"]; !lại.Enabled {
				t.Error("bật lại rồi mà lần quét sau tắt mất")
			}
		})
	}
}

// TestKhoaLeBiGoKhongTatCumKhac: cùng một lần quét gỡ một khoá lẻ đang tắt và sửa một cụm
// đang bật. Cụm chưa từng chứa khoá ấy nên vẫn bật; khoá lẻ được thay bằng khoá mới thì
// vẫn tắt.
func TestKhoaLeBiGoKhongTatCumKhac(t *testing.T) {
	riêng := map[string]string{"X-Rieng": "1"}
	for tên, ca := range map[string]struct {
		trước, sau []catalog.ConfigCredential
		bật        bool
	}{
		"cụm khác":     {append(khối("nha", []string{"k1", "k2"}, nil, "e1"), khối("nha", []string{"k3"}, riêng, "e1")...), khối("nha", []string{"k1", "k2"}, nil, "e1", "e2"), true},
		"thay khoá lẻ": {khối("nha", []string{"k3"}, riêng, "e1"), khối("nha", []string{"k9"}, riêng, "e1"), false},
		"thay khoá lẻ bằng một cụm, cùng lúc gỡ khoá đang bật": {append(khối("nha", []string{"k5"}, nil, "e1"), khối("nha", []string{"k3"}, riêng, "e1")...),
			khối("nha", []string{"k8", "k9"}, riêng, "e1"), false},
	} {
		db, _ := openTestDB(t)
		units := BuildCPAScanUnits(catalog.HostCredentials{Credentials: ca.trước})
		quét(t, db, units, 1000)
		if err := SetEnabled(db, KindEmbed, units, "nha:k3", "e1", false); err != nil {
			t.Fatal(err)
		}
		if r := quét(t, db, BuildCPAScanUnits(catalog.HostCredentials{Credentials: ca.sau}), 2000)["nha|e1"]; r.Enabled != ca.bật {
			t.Errorf("%s: e1 bật=%v, muốn %v", tên, r.Enabled, ca.bật)
		}
	}
}

// TestKhoaMuonDaTatVanTatKhiNguonChoMuonVe: nguồn có khoá riêng và mượn thêm một khoá.
// Khoá mượn đã tắt cho một model thì vẫn tắt sau khi nguồn cho mượn tắt rồi bật lại.
func TestKhoaMuonDaTatVanTatKhiNguonChoMuonVe(t *testing.T) {
	db, sec := openTestDB(t)
	mẫu := []catalog.ConfigModel{{Name: "m"}}
	opts := SaveOptions{RequireBaseURL: true}
	vay := SourceInput{Name: "Cho mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", APIKey: "jk-1", Models: mẫu}
	chủ, err := SaveSource(db, sec, KindEmbed, vay, opts)
	if err != nil {
		t.Fatal(err)
	}
	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "Mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1",
		APIKey: "jk-2", BorrowRefs: []string{chủ.Provider}, Models: mẫu}, opts)
	if err != nil {
		t.Fatal(err)
	}
	đơnVị := func() []ScanUnit {
		mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
		return []ScanUnit{OwnScanUnit(src, mems)}
	}
	quét(t, db, đơnVị(), 1000)
	đủ := đơnVị()[0]
	if len(đủ.Members) != 2 {
		t.Fatalf("tiền đề sai: nguồn có %d khoá", len(đủ.Members))
	}
	mượn := đủ.Members[1].ID
	if err = SetEnabled(db, KindEmbed, đơnVị(), mượn, "m", false); err != nil {
		t.Fatal(err)
	}
	for i, tắt := range []bool{true, false} {
		vay.ID, vay.APIKey, vay.Disabled = chủ.ID, "", tắt
		if _, err = SaveSource(db, sec, KindEmbed, vay, opts); err != nil {
			t.Fatal(err)
		}
		quét(t, db, đơnVị(), int64(2000+i*1000))
	}
	r := quét(t, db, đơnVị(), 5000)[src.Provider+"|m"]
	if còn := ActiveMembers(đủ, r.DisabledMembers); len(còn) != 1 || còn[0].ID == mượn {
		t.Errorf("khoá mượn đã tắt được bật lại: còn dùng %d khoá", len(còn))
	}
	// Mã còn sót không làm sai lần bật một khoá của đơn vị đang tắt hẳn.
	vay.Disabled = true
	if _, err = SaveSource(db, sec, KindEmbed, vay, opts); err != nil {
		t.Fatal(err)
	}
	quét(t, db, đơnVị(), 6000)
	if err = SetEnabled(db, KindEmbed, đơnVị(), src.ID, "m", false); err != nil {
		t.Fatal(err)
	}
	if err = SetEnabled(db, KindEmbed, đơnVị(), đủ.Members[0].ID, "m", true); err != nil {
		t.Fatal(err)
	}
	if r = quét(t, db, đơnVị(), 7000)[src.Provider+"|m"]; !r.Enabled || len(ActiveMembers(đủ, r.DisabledMembers)) != 1 {
		t.Errorf("bật khoá riêng: bật=%v, khoá tắt %v; muốn chỉ khoá riêng chạy", r.Enabled, r.DisabledMembers)
	}
}

// TestBatMotKhoaCuaDonViDangTat: đơn vị đang tắt hẳn thì trang hiện mọi khoá đều tắt, kể
// cả khi trước đó có một khoá tắt riêng. Bật một khoá thì chỉ khoá ấy chạy.
func TestBatMotKhoaCuaDonViDangTat(t *testing.T) {
	db, _ := openTestDB(t)
	units := BuildCPAScanUnits(catalog.HostCredentials{Credentials: khối("nha", []string{"k1", "k2", "k3"}, nil, "e1")})
	quét(t, db, units, 1000)
	for _, bước := range []struct {
		id  string
		bật bool
	}{{"nha:k2", false}, {units[0].UnitID, false}, {"nha:k1", true}} {
		if err := SetEnabled(db, KindEmbed, units, bước.id, "e1", bước.bật); err != nil {
			t.Fatal(err)
		}
	}
	r := quét(t, db, units, 2000)["nha|e1"]
	if còn := ActiveMembers(units[0], r.DisabledMembers); !r.Enabled || len(còn) != 1 || còn[0].ID != "nha:k1" {
		t.Errorf("bật riêng k1 mà chạy %d khoá: tắt %v", len(còn), r.DisabledMembers)
	}
}

// TestKhoaMuonDaTatKhongChayKhiConMotMinh: khoá mượn đã tắt cho một model. Tắt khoá riêng
// của nguồn thì khoá mượn thành khoá duy nhất và đổi mã, nhưng công tắc vẫn phải giữ nó.
func TestKhoaMuonDaTatKhongChayKhiConMotMinh(t *testing.T) {
	db, sec := openTestDB(t)
	mẫu := []catalog.ConfigModel{{Name: "m"}}
	opts := SaveOptions{RequireBaseURL: true}
	chủ, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "Cho mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", APIKey: "jk-1", Models: mẫu}, opts)
	if err != nil {
		t.Fatal(err)
	}
	in := SourceInput{Name: "Mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", Keys: []KeyInput{{APIKey: "jk-2"}},
		BorrowRefs: []string{chủ.Provider}, Models: mẫu}
	src, err := SaveSource(db, sec, KindEmbed, in, opts)
	if err != nil {
		t.Fatal(err)
	}
	đơnVị := func() ScanUnit {
		mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
		return OwnScanUnit(src, mems)
	}
	đủ := đơnVị()
	quét(t, db, []ScanUnit{đủ}, 1000)
	if err = SetEnabled(db, KindEmbed, []ScanUnit{đủ}, đủ.Members[1].ID, "m", false); err != nil {
		t.Fatal(err)
	}
	in.ID, in.Keys = src.ID, []KeyInput{{ID: src.Keys[0].ID, Disabled: true}}
	if src, err = SaveSource(db, sec, KindEmbed, in, opts); err != nil {
		t.Fatal(err)
	}
	một := đơnVị()
	if len(một.Members) != 1 || một.Members[0].APIKey != "jk-1" {
		t.Fatalf("tiền đề sai: %d khoá", len(một.Members))
	}
	r := quét(t, db, []ScanUnit{một}, 2000)[src.Provider+"|m"]
	if n := len(ActiveMembers(một, r.DisabledMembers)); n != 0 {
		t.Errorf("khoá mượn đã tắt chạy lại khi còn một mình")
	}
	rao, err := ListServedOwnModels(db, catalog.HostCredentials{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rao {
		for _, c := range m.Candidates {
			if strings.HasPrefix(c.ID, src.ID) {
				t.Errorf("khoá đã tắt vẫn đứng tên phục vụ: %+v", m)
			}
		}
	}
	// Bật lại cả nguồn thì khoá ấy chạy.
	if err = SetEnabled(db, KindEmbed, []ScanUnit{một}, src.ID, "m", true); err != nil {
		t.Fatal(err)
	}
	r = quét(t, db, []ScanUnit{một}, 3000)[src.Provider+"|m"]
	if n := len(ActiveMembers(một, r.DisabledMembers)); n != 1 || !r.Enabled {
		t.Errorf("bật lại mà còn %d khoá chạy, bật=%v", n, r.Enabled)
	}
}

// TestCongTacKhoaDauCuaNguonRieng: khoá riêng đầu tiên mang cùng mã với nguồn, nên gạt
// công tắc của nó từng tắt cả model. Nay chỉ tắt đúng khoá ấy, và công tắc của cả model
// vẫn chạy như cũ.
func TestCongTacKhoaDauCuaNguonRieng(t *testing.T) {
	db, sec := openTestDB(t)
	in := SourceInput{Name: "N", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", Models: []catalog.ConfigModel{{Name: "m"}},
		Keys: []KeyInput{{APIKey: "khoa-1"}, {APIKey: "khoa-2"}, {APIKey: "khoa-3"}}}
	src, err := SaveSource(db, sec, KindEmbed, in, SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	units := func() []ScanUnit {
		mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
		return []ScanUnit{OwnScanUnit(src, mems)}
	}
	at := int64(1000)
	// chạy trả các khoá đang chạy sau một lần quét, nối bằng dấu phẩy.
	chạy := func() string {
		at += 1000
		u := units()
		r := quét(t, db, u, at)[src.Provider+"|m"]
		if !r.Enabled {
			return "tắt cả"
		}
		var ds []string
		for _, m := range ActiveMembers(u[0], r.DisabledMembers) {
			ds = append(ds, m.APIKey)
		}
		return strings.Join(ds, ",")
	}
	đầu := src.Keys[0].ID
	if chạy() != "khoa-1,khoa-2,khoa-3" || đầu != src.ID {
		t.Fatalf("tiền đề sai: khoá đầu %s, nguồn %s", đầu, src.ID)
	}
	for _, bước := range []struct {
		tên   string
		riêng bool
		id    string
		bật   bool
		muốn  string
	}{
		{"tắt riêng khoá đầu", true, đầu, false, "khoa-2,khoa-3"},
		{"bật lại khoá đầu", true, đầu, true, "khoa-1,khoa-2,khoa-3"},
		{"tắt cả model", false, src.ID, false, "tắt cả"},
		{"đang tắt cả, bật riêng khoá đầu", true, đầu, true, "khoa-1"},
		{"tắt nốt khoá đầu", true, đầu, false, "tắt cả"},
		{"bật cả model", false, src.ID, true, "khoa-1,khoa-2,khoa-3"},
		{"tắt riêng khoá đầu lần nữa", true, đầu, false, "khoa-2,khoa-3"},
	} {
		đặt := SetEnabled
		if bước.riêng {
			đặt = SetMemberEnabled
		}
		if err := đặt(db, KindEmbed, units(), bước.id, "m", bước.bật); err != nil {
			t.Fatalf("%s: %v", bước.tên, err)
		}
		if got := chạy(); got != bước.muốn {
			t.Errorf("%s: chạy %q, muốn %q", bước.tên, got, bước.muốn)
		}
	}
	// Sửa chuỗi của khoá đầu thì vẫn là khoá ấy, công tắc giữ nguyên.
	in.ID = src.ID
	in.Keys = []KeyInput{{ID: src.Keys[0].ID, APIKey: "khoa-1b"}, {ID: src.Keys[1].ID}, {ID: src.Keys[2].ID}}
	if src, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := chạy(); got != "khoa-2,khoa-3" {
		t.Errorf("sửa chuỗi khoá đầu: chạy %q", got)
	}
	// Gỡ khoá đầu rồi thêm khoá MỚI vào chỗ ấy: khoá mới nhận lại mã, không nhận công tắc.
	in.Keys = []KeyInput{{APIKey: "khoa-moi"}, {ID: src.Keys[1].ID}, {ID: src.Keys[2].ID}}
	if src, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := chạy(); got != "khoa-moi,khoa-2,khoa-3" {
		t.Errorf("thay khoá đầu bằng khoá mới: chạy %q", got)
	}
	// Tắt khoá đầu rồi bỏ hết khoá: nguồn thành nguồn nội bộ không khoá và phải chạy.
	if err = SetMemberEnabled(db, KindEmbed, units(), src.ID, "m", false); err != nil {
		t.Fatal(err)
	}
	in.Keys = []KeyInput{}
	if src, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{}); err != nil {
		t.Fatal(err)
	}
	u := units()
	if r := quét(t, db, u, at+1000)[src.Provider+"|m"]; !r.Enabled || len(ActiveMembers(u[0], r.DisabledMembers)) != 1 {
		t.Errorf("bỏ hết khoá: bật=%v, công tắc sót %v", r.Enabled, r.DisabledMembers)
	}
	if err = SetMemberEnabled(db, KindEmbed, units(), "khong-co", "m", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("khoá lạ trả %v", err)
	}
}

// TestCongTacCuaNguonRiengDangTat: tắt nguồn rồi bật lại thì model đã tắt vẫn tắt, và
// trong lúc nguồn tắt, trang không vẽ hàng nào của nó.
func TestCongTacCuaNguonRiengDangTat(t *testing.T) {
	db, sec := openTestDB(t)
	in := SourceInput{Name: "Jina", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", APIKey: "jk-1",
		Models: []catalog.ConfigModel{{Name: "j1"}, {Name: "j2"}}}
	src, err := SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatal(err)
	}
	đơnVị := func() []ScanUnit {
		mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
		return []ScanUnit{OwnScanUnit(src, mems)}
	}
	quét(t, db, đơnVị(), 1000)
	if err = SetEnabled(db, KindEmbed, đơnVị(), src.ID, "j1", false); err != nil {
		t.Fatal(err)
	}
	in.ID, in.APIKey, in.Disabled = src.ID, "", true
	if _, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true}); err != nil {
		t.Fatal(err)
	}
	if còn := quét(t, db, nil, 2000); len(còn) != 0 {
		t.Errorf("nguồn đang tắt mà trang còn %d hàng", len(còn))
	}
	in.Disabled = false
	if src, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true}); err != nil {
		t.Fatal(err)
	}
	sau := quét(t, db, đơnVị(), 3000)
	if a, b := sau[src.Provider+"|j1"], sau[src.Provider+"|j2"]; a.Enabled || !b.Enabled {
		t.Errorf("bật nguồn lại: j1 bật=%v, j2 bật=%v; muốn j1 vẫn tắt", a.Enabled, b.Enabled)
	}
	// Gỡ model khỏi nguồn đang bật thì hàng của nó mất, công tắc không giữ lại.
	src.Models = src.Models[1:]
	if sau = quét(t, db, đơnVị(), 4000); len(sau) != 1 {
		t.Errorf("gỡ model khỏi nguồn mà còn %d hàng", len(sau))
	}
}

// TestLuuNguonGoiThuLai: lưu nguồn đưa model đang hỏng về hàng chờ; đổi địa chỉ thì
// cả model đang chạy cũng dò lại, vì giao thức đã dò là của máy chủ trước.
func TestLuuNguonGoiThuLai(t *testing.T) {
	db, sec := openTestDB(t)
	in := SourceInput{Name: "Jina", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", APIKey: "sai",
		Models: []catalog.ConfigModel{{Name: "hong"}, {Name: "chay"}}}
	src, err := SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatal(err)
	}
	mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
	quét(t, db, []ScanUnit{OwnScanUnit(src, mems)}, 1000)
	đặt := func() {
		for m, st := range map[string]string{"hong": StateFailed, "chay": StateOK} {
			if err := UpdateTargetOutcome(db, KindEmbed, src.ID, m, st, 401, "x", 0, false, 1000,
				[]ProtocolRow{{Protocol: "openai", State: st}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	đọc := func() (hỏng, chạy string, giaoThức int) {
		rows, _ := ListTargets(db, KindEmbed)
		for _, r := range rows {
			if r.Model == "hong" {
				hỏng = r.State
			} else {
				chạy = r.State
			}
		}
		_ = db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_protocols`).Scan(&giaoThức)
		return
	}
	đặt()
	in.ID, in.APIKey = src.ID, "dung"
	if _, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true}); err != nil {
		t.Fatal(err)
	}
	if h, c, n := đọc(); h != StatePending || c != StateOK || n != 1 {
		t.Errorf("sửa khoá: hỏng→%s, chạy→%s, còn %d giao thức", h, c, n)
	}
	đặt()
	in.APIKey, in.BaseURL = "", "https://api2.jina.ai/v1"
	if _, err = SaveSource(db, sec, KindEmbed, in, SaveOptions{RequireBaseURL: true}); err != nil {
		t.Fatal(err)
	}
	if h, c, n := đọc(); h != StatePending || c != StatePending || n != 0 {
		t.Errorf("sửa địa chỉ: hỏng→%s, chạy→%s, còn %d giao thức", h, c, n)
	}
}

// TestSuaNguonKhiKhoaMuonDangTat: nguồn cho mượn đang tắt thì sửa tên nguồn mượn vẫn
// lưu được, giữ nguyên khoá mượn, và không bị gán địa chỉ mặc định.
func TestSuaNguonKhiKhoaMuonDangTat(t *testing.T) {
	db, sec := openTestDB(t)
	mẫu := []catalog.ConfigModel{{Name: "m"}}
	choVay := SourceInput{Name: "Cho mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1", APIKey: "jk-1", Models: mẫu}
	chủ, err := SaveSource(db, sec, KindEmbed, choVay, SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatal(err)
	}
	opts := SaveOptions{RequireBaseURL: true, DefaultBaseURL: "https://mac-dinh.example/v1"}
	in := SourceInput{Name: "Mượn", Dialect: "openai", BorrowRefs: []string{chủ.Provider}, Models: mẫu}
	mượn, err := SaveSource(db, sec, KindRerank, in, opts)
	if err != nil {
		t.Fatal(err)
	}
	choVay.ID, choVay.APIKey, choVay.Disabled = chủ.ID, "", true
	if _, err = SaveSource(db, sec, KindEmbed, choVay, SaveOptions{RequireBaseURL: true}); err != nil {
		t.Fatal(err)
	}
	in.ID, in.Name = mượn.ID, "Tên mới"
	if _, err = SaveSource(db, sec, KindRerank, in, opts); err != nil {
		t.Fatalf("sửa tên khi khoá mượn đang tắt: %v", err)
	}
	sau, err := GetSourceByID(db, mượn.ID)
	if err != nil || sau.Name != "Tên mới" || sau.BaseURL != "" || len(sau.BorrowRefs) != 1 {
		t.Errorf("sau khi sửa: %+v (%v)", sau, err)
	}
	in.ID = ""
	if mới, errMới := SaveSource(db, sec, KindRerank, in, SaveOptions{RequireBaseURL: true}); errMới == nil {
		t.Errorf("nguồn MỚI mượn khoá không đọc được mà không có địa chỉ vẫn lưu: %+v", mới)
	}
}

func TestMemberStatus(t *testing.T) {
	for _, ca := range []struct {
		mã   int
		câu  string
		muốn int
	}{
		{400, "API key not valid. Please pass a valid API key.", 401},
		{400, "API key expired. Please renew the API key.", 401},
		{400, "Authentication failed", 401},
		{400, `Invalid value at 'content': "API key not valid"`, 400},
		{400, "Model x is not supported", 400},
		{429, "API key not valid", 429},
		{200, "", 200},
	} {
		if got := MemberStatus(ca.mã, ca.câu); got != ca.muốn {
			t.Errorf("%d %q ra %d, muốn %d", ca.mã, ca.câu, got, ca.muốn)
		}
	}
}
