package extraprov

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// khoáChạy trả các khoá đang được gọi cho model e1 sau một lần quét, viết liền nhau.
func khoáChạy(t *testing.T, db *store.DB, units []ScanUnit, at int64) string {
	t.Helper()
	quét(t, db, units, at)
	rows, err := ListTargets(db, KindEmbed)
	if err != nil {
		t.Fatal(err)
	}
	var chạy []string
	for _, r := range rows {
		i := slices.IndexFunc(units, func(u ScanUnit) bool { return u.UnitID == r.UnitID })
		if i < 0 {
			if r.SeenAt != 0 {
				t.Errorf("trang còn hàng của đơn vị vắng mặt %s", r.UnitID)
			}
			continue
		}
		if r.Model != "e1" || !r.Enabled {
			continue
		}
		for _, m := range ActiveMembers(units[i], r.DisabledMembers) {
			chạy = append(chạy, m.APIKey)
		}
	}
	slices.Sort(chạy)
	return strings.Join(chạy, "")
}

// TestCongTacSongQuaLucKhoaVangMat: công tắc của người vận hành đi theo KHOÁ. Khoá đã tắt
// cho một model vắng mặt một thời gian rồi về, dù về một mình, về cụm cũ hay vào cụm mới,
// thì vẫn tắt, còn khoá khác không bị tắt theo.
func TestCongTacSongQuaLucKhoaVangMat(t *testing.T) {
	type bước struct {
		có   string // các khoá đang khai, mỗi chữ một khoá; chữ hoa là khoá khai thêm header
		gạt  string // "-a" tắt khoá a, "+a" bật, "-*" và "+*" là cả đơn vị
		muốn string
	}
	for tên, kịchBản := range map[string][]bước{
		"khoá đơn":                           {{"a", "-a", ""}, {"", "", ""}, {"", "", ""}, {"a", "", ""}},
		"cả cụm":                             {{"ab", "-*", ""}, {"", "", ""}, {"", "", ""}, {"ab", "", ""}},
		"một khoá trong cụm":                 {{"ab", "-a", "b"}, {"", "", ""}, {"", "", ""}, {"ab", "", "b"}},
		"chỉ khoá đã tắt vắng mặt":           {{"ab", "-a", "b"}, {"b", "", "b"}, {"b", "", "b"}, {"ab", "", "b"}},
		"cụm vẫn còn khi khoá đã tắt vắng":   {{"abc", "-a", "bc"}, {"bc", "", "bc"}, {"abc", "", "bc"}},
		"bật cả cụm lúc khoá đã tắt vắng":    {{"abc", "-a", "bc"}, {"bc", "-*", ""}, {"bc", "+*", "bc"}, {"abc", "", "bc"}},
		"tắt nốt khoá kia lúc khoá đầu vắng": {{"ab", "-a", "b"}, {"b", "-b", ""}, {"ab", "", ""}},
		"tắt từng khoá rồi bật cả cụm":       {{"abc", "-a", "bc"}, {"bc", "-b", "c"}, {"bc", "-c", ""}, {"bc", "+*", "bc"}, {"abc", "", "bc"}},
		"về từng khoá một":                   {{"ab", "-a", "b"}, {"", "", ""}, {"b", "", "b"}, {"ab", "", "b"}},
		"khoá đã tắt về trước, một mình":     {{"ab", "-a", "b"}, {"", "", ""}, {"a", "", ""}},
		"có thêm khoá lúc nó vắng":           {{"a", "-a", ""}, {"", "", ""}, {"b", "", "b"}, {"ab", "", "b"}},
		"vào cụm lập lúc nó vắng":            {{"a", "-a", ""}, {"", "", ""}, {"bc", "", "bc"}, {"abc", "", "bc"}},
		"có khoá khác thay chỗ rồi về":       {{"a", "-a", ""}, {"b", "", ""}, {"b", "+*", "b"}, {"ab", "", "b"}},
		"về cùng một khoá mới":               {{"a", "-a", ""}, {"", "", ""}, {"ab", "", "b"}},
		"khoá mới không bị tắt oan":          {{"a", "-a", ""}, {"", "", ""}, {"c", "", "c"}},
		"rời cụm này sang cụm kia":           {{"abCD", "-a", "bcd"}, {"bACD", "", "bcd"}},
		"rời cụm vẫn còn sang cụm kia":       {{"abeCD", "-a", "bcde"}, {"beACD", "", "bcde"}, {"beACD", "+a", "abcde"}, {"abeCD", "", "abcde"}},
		"đi và về từng khoá một":             {{"ab", "-a", "b"}, {"b", "", "b"}, {"", "", ""}, {"a", "", ""}, {"ab", "", "b"}},
		"cả cụm tắt, đi và về từng khoá":     {{"ab", "-*", ""}, {"b", "", ""}, {"", "", ""}, {"a", "", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}},
		"cả cụm tắt, chỉ một khoá đi rồi về": {{"ab", "-*", ""}, {"b", "", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}},
		"cả cụm tắt, bật lại khoá về trước":  {{"ab", "-*", ""}, {"", "", ""}, {"a", "+*", "a"}, {"ab", "", "a"}},
		// Công tắc gạt sau cùng thắng: đã bật lại thì không hàng cũ nào tắt được nó nữa.
		"đơn thành cụm rồi về lại":      {{"a", "-a", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}, {"AB", "", "ab"}, {"a", "", "a"}},
		"bật lại sau khi về":            {{"ab", "-a", "b"}, {"", "", ""}, {"ab", "+a", "ab"}, {"", "", ""}, {"ab", "", "ab"}},
		"bật lại ở chỗ khác":            {{"ab", "-a", "b"}, {"", "", ""}, {"a", "+*", "a"}, {"ab", "", "ab"}},
		"sửa khối, bật lại, rồi sửa về": {{"ab", "-*", ""}, {"AB", "", ""}, {"AB", "+*", "ab"}, {"ab", "", "ab"}},
		"sửa khối, tắt, rồi sửa về":     {{"abc", "-a", "bc"}, {"bc", "", "bc"}, {"BC", "", "bc"}, {"BC", "-*", ""}, {"bc", "", ""}},
	} {
		t.Run(tên, func(t *testing.T) {
			db, _ := openTestDB(t)
			var at int64
			for i, b := range kịchBản {
				var creds []catalog.ConfigCredential
				for _, k := range b.có {
					var hdr map[string]string
					if k < 'a' {
						hdr = map[string]string{"X-Rieng": "1"}
					}
					creds = append(creds, khối("nha", []string{strings.ToLower(string(k))}, hdr, "e1")...)
				}
				units := BuildCPAScanUnits(catalog.HostCredentials{Credentials: creds})
				at += 1000
				khoáChạy(t, db, units, at)
				if b.gạt != "" {
					id := "nha:" + b.gạt[1:]
					if b.gạt[1:] == "*" {
						id = units[0].UnitID
					}
					if err := SetEnabled(db, KindEmbed, units, id, "e1", b.gạt[0] == '+'); err != nil {
						t.Fatal(err)
					}
				}
				at += 1000
				if chạy := khoáChạy(t, db, units, at); chạy != b.muốn {
					t.Errorf("bước %d (có %q, gạt %q): khoá chạy %q, muốn %q", i+1, b.có, b.gạt, chạy, b.muốn)
				}
			}
		})
	}
}

// TestDonViConDoMaModelVangMat: khối của CPA vẫn còn mà không khai model nào (cách trang CPA
// tắt một khoá Gemini: loại trừ mọi model). Công tắc phải giữ nguyên, khoá thêm cùng lúc
// không bị tắt theo, và không hàng nào của khối ấy hiện ra.
func TestDonViConDoMaModelVangMat(t *testing.T) {
	db, _ := openTestDB(t)
	đủ := BuildCPAScanUnits(catalog.HostCredentials{Credentials: khối("nha", []string{"a"}, nil, "e1")})
	khoáChạy(t, db, đủ, 1000)
	if err := SetEnabled(db, KindEmbed, đủ, "nha:a", "e1", false); err != nil {
		t.Fatal(err)
	}
	trống := khối("nha", []string{"a"}, nil)
	có := BuildCPAScanUnits(catalog.HostCredentials{Credentials: append(trống, khối("nha", []string{"b"}, nil, "e1")...)})
	for at := int64(2000); at < 5000; at += 1000 {
		if chạy := khoáChạy(t, db, có, at); chạy != "b" {
			t.Errorf("khoá a đang bị loại mọi model: chạy %q, muốn \"b\"", chạy)
		}
		if hiện := quét(t, db, có, at); len(hiện) != 1 {
			t.Errorf("trang hiện %d hàng, muốn 1", len(hiện))
		}
	}
	if chạy := khoáChạy(t, db, đủ, 5000); chạy != "" {
		t.Errorf("khoá a được khai model lại: chạy %q, muốn vẫn tắt", chạy)
	}
}

// TestGoKhoaLeKhongMatCongTac: khoá lẻ đang tắt bị gỡ cùng lúc một cụm khác của nhà ấy được
// sửa. Cụm không nhận công tắc của nó, nên công tắc phải còn khi khoá về.
func TestGoKhoaLeKhongMatCongTac(t *testing.T) {
	db, _ := openTestDB(t)
	lẻ := khối("nha", []string{"c"}, map[string]string{"X-Rieng": "1"}, "e1")
	cụm := BuildCPAScanUnits(catalog.HostCredentials{Credentials: append(khối("nha", []string{"a", "b"}, nil, "e1"), lẻ...)})
	khoáChạy(t, db, cụm, 1000)
	if err := SetEnabled(db, KindEmbed, cụm, "nha:c", "e1", false); err != nil {
		t.Fatal(err)
	}
	sửa := khối("nha", []string{"a", "b"}, nil, "e1", "e2")
	if chạy := khoáChạy(t, db, BuildCPAScanUnits(catalog.HostCredentials{Credentials: sửa}), 2000); chạy != "ab" {
		t.Errorf("cụm vừa sửa chạy %q, muốn \"ab\"", chạy)
	}
	if chạy := khoáChạy(t, db, BuildCPAScanUnits(catalog.HostCredentials{Credentials: append(sửa, lẻ...)}), 3000); chạy != "ab" {
		t.Errorf("khoá lẻ về: chạy %q, muốn \"ab\"", chạy)
	}
}

// TestNguonDaXoaKhongDeLaiHang: nguồn riêng không còn thì hàng của nó mất hẳn, dù có công tắc.
func TestNguonDaXoaKhongDeLaiHang(t *testing.T) {
	db, _ := openTestDB(t)
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, enabled, seen_at)
		VALUES ('embed', 'mkp-embed:da-xoa', 'e1', 'e1', 'mkp-embed-da-xoa', 0, 500)`); err != nil {
		t.Fatal(err)
	}
	quét(t, db, nil, 1000)
	if rows, _ := ListTargets(db, KindEmbed); len(rows) != 0 {
		t.Errorf("còn %d hàng của nguồn đã xoá", len(rows))
	}
}

// TestHangVangMatKhongChiemHangDoiDo: hàng của đơn vị vắng mặt chỉ giữ công tắc. Nó xếp đầu
// theo mốc gọi thử cũ mà không gọi thử được, nên lọt vào hàng đợi là chiếm chỗ mãi mãi.
func TestHangVangMatKhongChiemHangDoiDo(t *testing.T) {
	db, sec := openTestDB(t)
	vắng := khối("cu", []string{"a", "b"}, nil, "e1", "e2", "e3")
	còn := khối("moi", []string{"c"}, nil, "e9")

	// Nguồn riêng mượn khoá: nguồn cho mượn tắt thì nó cũng vắng mặt.
	mẫu := []catalog.ConfigModel{{Name: "r1"}}
	chủ, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "Cho mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1",
		APIKey: "jk-1", Models: mẫu}, SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "Mượn", Dialect: "openai", BaseURL: "https://api.jina.ai/v1",
		Keys: []KeyInput{{APIKey: "jk-2"}}, BorrowRefs: []string{chủ.Provider}, Models: mẫu}, SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
	riêng := OwnScanUnit(src, mems)

	đủ := append(BuildCPAScanUnits(catalog.HostCredentials{Credentials: append(vắng, còn...)}), riêng)
	quét(t, db, đủ, 1000)
	for _, u := range đủ {
		if len(u.Members) < 2 {
			continue
		}
		for _, m := range u.Models {
			if err = SetEnabled(db, KindEmbed, đủ, u.Members[1].ID, m.Name, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	quét(t, db, BuildCPAScanUnits(catalog.HostCredentials{Credentials: còn}), 2000)
	due, err := DueProbes(db, KindEmbed, time.Hour.Milliseconds(), time.Minute, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0] != [2]string{"moi:c", "e9"} {
		t.Errorf("hàng đợi gọi thử %v, muốn chỉ e9 của khoá đang có", due)
	}
	quét(t, db, đủ, 3000)
	if due, _ = DueProbes(db, KindEmbed, time.Hour.Milliseconds(), time.Minute, 50); len(due) != 5 {
		t.Errorf("mọi đơn vị về lại mà hàng đợi có %d cặp, muốn 5: %v", len(due), due)
	}
}
