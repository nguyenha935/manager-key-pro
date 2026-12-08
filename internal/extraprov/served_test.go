package extraprov

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestSourceOwnedByQA3 kiểm tra SourceOwnedBy cho hồ sơ Cloudflare ({account_id}
// và địa chỉ ở từng khoá), Gemini chuẩn hoá thành "google", TypeSafe, và nhánh
// ProfileCompat / địa chỉ tuỳ chỉnh / IP nội bộ.
func TestSourceOwnedByQA3(t *testing.T) {
	cases := []struct {
		name string
		src  Source
		ep   Endpoint
		want string
	}{
		{
			name: "Cloudflare khuôn {account_id}",
			src:  Source{Kind: KindEmbed, Name: "CF", BaseURL: CloudflareAccountTemplate + "/v1"},
			want: "cloudflare",
		},
		{
			name: "Cloudflare địa chỉ ở từng khoá",
			src: Source{
				Kind: KindEmbed, Name: "CF Multi",
				Keys: []KeyView{{ID: "k1", BaseURL: "https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai/v1"}},
			},
			want: "cloudflare",
		},
		{
			name: "Gemini chuẩn hoá về google",
			src:  Source{Kind: KindSystemOne, Name: "Gemini", BaseURL: GeminiBaseURL},
			want: "google",
		},
		{
			name: "TypeSafe chính chủ",
			src:  Source{Kind: KindSystemOne, Name: "Jev", BaseURL: "https://api.typesafe.ai"},
			want: "typesafe",
		},
		{
			name: "ProfileCompat địa chỉ bên thứ ba",
			src:  Source{Kind: KindEmbed, Name: "SF", BaseURL: "https://api.siliconflow.cn/v1"},
			ep:   Endpoint{BaseURL: "https://api.siliconflow.cn/v1", Profile: Profile{ID: ProfileCompat}},
			want: "siliconflow",
		},
		{
			name: "IP nội bộ lùi về slug tên nguồn",
			src:  Source{Kind: KindEmbed, Name: "Local vLLM", BaseURL: "http://127.0.0.1:8080/v1"},
			ep:   Endpoint{BaseURL: "http://127.0.0.1:8080/v1", Profile: Profile{ID: ProfileCompat}},
			want: "local-vllm",
		},
		{
			name: "Trống hoàn toàn lùi về mkp",
			src:  Source{Kind: KindEmbed, Provider: "mkp-embed-deadbeef"},
			want: "mkp",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SourceOwnedBy(tc.src, tc.ep); got != tc.want {
				t.Fatalf("SourceOwnedBy = %q, muốn %q", got, tc.want)
			}
		})
	}
}

// TestListServedOwnModels_ForcePrefix_BorrowCPA_VaDisabledMembers kiểm tra
// ForceModelPrefix, mượn credential CPA từ HostCredentials (không giải mã cipher),
// và disabled_members trên hàng extra_targets.
func TestListServedOwnModels_ForcePrefix_BorrowCPA_VaDisabledMembers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	secret := []byte("0123456789abcdef0123456789abcdef")
	host := catalog.HostCredentials{
		ForceModelPrefix: true,
		Credentials: []catalog.ConfigCredential{
			{ID: "gemini:apikey:g1", Kind: "gemini:apikey", Provider: "gemini", APIKey: "AIza-1111"},
			{ID: "gemini:apikey:g2", Kind: "gemini:apikey", Provider: "gemini", APIKey: "AIza-2222"},
			{ID: "gemini:apikey:g3", Kind: "gemini:apikey", Provider: "gemini", APIKey: "AIza-3333", Disabled: true},
		},
	}

	// 1. Nguồn Decision mượn 2 khoá CPA Gemini đang bật (bỏ g3 disabled), khai prefix="gem".
	sysSrc, err := SaveSource(db, secret, KindSystemOne, SourceInput{
		Name:       "Gemini Decision",
		BaseURL:    GeminiBaseURL,
		Prefix:     "gem",
		Models:     []catalog.ConfigModel{{Name: "gemini-decision-1"}},
		BorrowRefs: []string{"gemini"},
	}, SaveOptions{Host: &host})
	if err != nil {
		t.Fatalf("lưu sysSrc: %v", err)
	}

	// 2. Nguồn Embed có 2 khoá riêng, nhưng extra_targets tắt cả 2 khoá qua disabled_members.
	embSrc, err := SaveSource(db, secret, KindEmbed, SourceInput{
		Name:    "Voyage",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "voyage-4"}},
		Keys: []KeyInput{
			{Label: "v1", APIKey: "pa-1111"},
			{Label: "v2", APIKey: "pa-2222"},
		},
	}, SaveOptions{})
	if err != nil {
		t.Fatalf("lưu embSrc: %v", err)
	}
	now := store.Now()
	disJSON := `["` + embSrc.Keys[0].ID + `","` + embSrc.Keys[1].ID + `"]`
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, enabled, disabled_members, seen_at)
		VALUES ('embed', ?, 'voyage-4', 'voyage-4', ?, 'openai', 'own', 'ok', 1, ?, ?)`,
		embSrc.ID, embSrc.Provider, disJSON, now); err != nil {
		t.Fatal(err)
	}

	got, err := ListServedOwnModels(db, host)
	if err != nil {
		t.Fatalf("ListServedOwnModels: %v", err)
	}
	byName := map[string]ServedOwnModel{}
	for _, m := range got {
		byName[m.Model] = m
	}

	// ForceModelPrefix=true -> chỉ có "gem/gemini-decision-1", không có tên trần "gemini-decision-1".
	if _, hasBare := byName["gemini-decision-1"]; hasBare {
		t.Fatalf("ForceModelPrefix=true nhưng vẫn ra tên trần: %+v", got)
	}
	dec, ok := byName["gem/gemini-decision-1"]
	if !ok {
		t.Fatalf("thiếu gem/gemini-decision-1: %+v", got)
	}
	if dec.OwnedBy != "google" {
		t.Errorf("OwnedBy = %q, muốn google", dec.OwnedBy)
	}
	if len(dec.Candidates) != 2 {
		t.Fatalf("số ứng viên sống = %d (%+v), muốn đúng 2 khoá CPA đang bật", len(dec.Candidates), dec.Candidates)
	}
	wantIDs := map[string]bool{
		VirtualBorrowID(sysSrc.ID, "gemini:apikey:g1"): true,
		VirtualBorrowID(sysSrc.ID, "gemini:apikey:g2"): true,
	}
	for _, c := range dec.Candidates {
		if !wantIDs[c.ID] || c.Provider != sysSrc.Provider {
			t.Errorf("ứng viên lạ: %+v", c)
		}
	}

	// voyage-4 bị disabled_members tắt sạch cả 2 khoá -> vẫn có mục nhưng 0 ứng viên sống.
	v4, ok := byName["voyage-4"]
	if !ok {
		t.Fatalf("thiếu mục voyage-4 (0 ứng viên): %+v", got)
	}
	if len(v4.Candidates) != 0 {
		t.Fatalf("voyage-4 có %d ứng viên, muốn 0 do disabled_members tắt hết", len(v4.Candidates))
	}
}
