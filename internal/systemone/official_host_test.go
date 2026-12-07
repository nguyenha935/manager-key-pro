package systemone

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDiaChiChinhChuGoiDungKieuDungDuong dựng lại lượt gọi thử đo ngày
// 2026-12-08 trên nguồn Decision Gemini điền sẵn Base URL Google: MKP thử 9
// đường sai và gửi khoá Google bằng Authorization: Bearer trước khi tới
// /v1beta/decisions. Địa chỉ chính chủ thì chỉ gửi khoá theo kiểu của nhà ấy
// và thử đường của nhà ấy trước, dù Base URL điền tay hay lấy từ khoá mượn.
func TestDiaChiChinhChuGoiDungKieuDungDuong(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, nil, func() string { return "" })
	if s.Secret, err = crypto.ParseSecret(strings.Repeat("cd", 32)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, base, auth string
		first            callCandidate
	}{
		{"Gemini", extraprov.GeminiBaseURL, AuthGoogle,
			callCandidate{extraprov.GeminiBaseURL + "/v1beta/decisions", KindGoogle}},
		{"Cloudflare", "https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai", AuthBearer,
			callCandidate{"https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai/run/" + modelSlot, KindSystemOne}},
		{"ScaleDown", "https://api.scaledown.ai", AuthXAPIKey,
			callCandidate{"https://api.scaledown.ai/v1/scaledown", KindSystemOne}},
	}
	for _, c := range cases {
		saved, err := s.SaveSource(SourceInput{Name: c.name, BaseURL: c.base, APIKey: "khoa-" + c.name,
			Models: []catalog.ConfigModel{{Name: "m"}}})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		src, err := extraprov.GetSource(db, extraprov.KindSystemOne, saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		ups, why := s.upstreamsOfSource(src, catalog.HostCredentials{}, nil)
		if why != "" || len(ups) != 1 {
			t.Fatalf("%s: %q %d", c.name, why, len(ups))
		}
		if ups[0].Auth != c.auth {
			t.Errorf("%s điền tay địa chỉ chính chủ: kiểu gửi khoá %q, muốn chỉ %q", c.name, ups[0].Auth, c.auth)
		}
		if len(ups[0].Candidates) == 0 || ups[0].Candidates[0] != c.first {
			t.Errorf("%s: đường thử đầu %v, muốn %v", c.name, ups[0].Candidates[:1], c.first)
		}
	}
	// Địa chỉ lạ (cổng trung gian): vẫn dò đủ kiểu gửi khoá như trước.
	saved, err := s.SaveSource(SourceInput{Name: "proxy", BaseURL: "https://cong.example", APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "m"}}})
	if err != nil {
		t.Fatal(err)
	}
	src, _ := extraprov.GetSource(db, extraprov.KindSystemOne, saved.ID)
	if ups, _ := s.upstreamsOfSource(src, catalog.HostCredentials{}, nil); len(ups) != 1 || ups[0].Auth != "" {
		t.Errorf("địa chỉ lạ không được khoá cứng kiểu gửi khoá: %+v", ups)
	}
}
