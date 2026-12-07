package extraprov

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// Credential CPA giống config.yaml thật trên máy chủ (đo 2026-12-07): nhóm
// gemini "AI Studio" để trống base-url, nhóm claude đặt base-url là một cổng
// trung gian, và các nhóm openai-compatibility.
func testHost(compatA, compatB string) catalog.HostCredentials {
	return catalog.HostCredentials{Credentials: []catalog.ConfigCredential{
		{ID: "gemini:apikey:g1", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIzaGEMINI1111"},
		{ID: "gemini:apikey:g2", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIzaGEMINI2222"},
		{ID: "claude:apikey:c1", Provider: "claude", Kind: "claude:apikey", APIKey: "sk-ant-official"},
		{ID: "openai-compatibility:a:1", Provider: "openai-compatible-a", Kind: "openai-compatibility:a", BaseURL: compatA, APIKey: "sk-aaaa1111"},
		{ID: "openai-compatibility:b:1", Provider: "openai-compatible-b", Kind: "openai-compatibility:b", BaseURL: compatB, APIKey: "sk-bbbb2222"},
	}}
}

func TestCredentialEndpointTheoMacDinhCuaCPA(t *testing.T) {
	ep := CredentialEndpoint(catalog.ConfigCredential{Kind: "gemini:apikey"})
	if ep.BaseURL != GeminiBaseURL || !ep.Known || ep.Auth() != AuthGoogle {
		t.Fatalf("gemini để trống base-url: %+v, muốn %s, biết chắc, x-goog-api-key", ep, GeminiBaseURL)
	}
	if ep.Supports(KindRerank) || !ep.Supports(KindEmbed) || !ep.Supports(KindSystemOne) || !ep.Supports(KindLive) {
		t.Fatalf("Gemini chính chủ phục vụ sai loại API: %+v", ep.Profile.Formats)
	}
	proxy := CredentialEndpoint(catalog.ConfigCredential{Kind: "gemini:apikey", BaseURL: "https://cong.example/"})
	if proxy.BaseURL != "https://cong.example" || proxy.Known || proxy.Auth() != AuthGoogle || !proxy.Supports(KindRerank) {
		t.Fatalf("gemini sau cổng trung gian: %+v, muốn chỉ biết khuôn (không ẩn loại API nào)", proxy)
	}
	claude := CredentialEndpoint(catalog.ConfigCredential{Kind: "claude:apikey"})
	if claude.BaseURL != "https://api.anthropic.com" || claude.Supports(KindEmbed) || claude.Auth() != AuthXAPI {
		t.Fatalf("claude chính chủ: %+v", claude)
	}
	compat := CredentialEndpoint(catalog.ConfigCredential{Kind: "openai-compatibility:x", BaseURL: "https://x.example/v1"})
	if compat.Known || compat.Auth() != AuthBearer || compat.Dialect(KindRerank) != "openai" {
		t.Fatalf("openai-compatibility: %+v", compat)
	}
	if got := CredentialEndpoint(catalog.ConfigCredential{Kind: "vertex:apikey"}); got.BaseURL != "" {
		t.Fatalf("vertex không có địa chỉ chung, nhận %q", got.BaseURL)
	}
}

// TestCayMuonKhoaGhiLyDoNhomBietChacKhongHop: nhóm khoá biết chắc không phục
// vụ loại API vẫn hiện trong cây, xếp cuối và kèm lý do (trước 2026-12-07 nhóm
// ấy bị ẩn hẳn, nên khoá thêm ở tab khác biến mất không lời giải thích).
func TestCayMuonKhoaGhiLyDoNhomBietChacKhongHop(t *testing.T) {
	db, _ := openTestDB(t)
	host := testHost("https://a.example/v1", "https://b.example/v1")
	provs := func(kind string) map[string]BorrowableProvider {
		opts, err := BuildBorrowable(db, host, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]BorrowableProvider{}
		for _, p := range opts.Providers {
			out[p.Provider] = p
		}
		return out
	}
	rr := provs(KindRerank)
	if rr["gemini"].Unsupported != "Google Gemini không có Rerank" {
		t.Errorf("nhóm Gemini ở Rerank phải kèm lý do: %+v", rr["gemini"])
	}
	if rr["claude"].Unsupported != "Anthropic không có Rerank" {
		t.Errorf("nhóm Anthropic ở Rerank phải kèm lý do: %+v", rr["claude"])
	}
	if g, ok := rr["openai-compatible-a"]; !ok || g.Unsupported != "" {
		t.Errorf("nhóm OpenAI-compatible chưa biết phải dùng được: %+v", g)
	}
	opts, _ := BuildBorrowable(db, host, "", KindRerank)
	var order []string
	for _, g := range opts.Providers {
		order = append(order, g.Provider)
	}
	if strings.Join(order, ",") != "openai-compatible-a,openai-compatible-b,claude,gemini" {
		t.Errorf("nhóm dùng được phải đứng trước: %v", order)
	}
	so := provs(KindSystemOne)
	g, ok := so["gemini"]
	if !ok {
		t.Fatal("tab Decision phải có nhóm Gemini")
	}
	if g.BaseURL != GeminiBaseURL || g.Profile != ProfileGemini || len(g.Credentials) != 2 || !g.Credentials[0].BaseDefault {
		t.Fatalf("nhóm Gemini phải hiện địa chỉ thật (mặc định của CPA): %+v", g)
	}
	if all := provs(""); len(all) != 4 {
		t.Fatalf("không lọc theo loại thì phải đủ 4 nhóm, nhận %d", len(all))
	}
}

func TestLuuNguonChiMuonMotNhom(t *testing.T) {
	db, sec := openTestDB(t)
	host := testHost("https://a.example/v1", "https://b.example/v1")
	opts := SaveOptions{Host: &host, RequireBaseURL: true, DefaultDialect: "openai",
		AllowedDialects: []string{"openai", "cohere", "voyage", "tei"}}
	models := []catalog.ConfigModel{{Name: "rerank-x"}}
	_, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "tron", Models: models,
		BorrowRefs: []string{"openai-compatible-a", "openai-compatible-b"}}, opts)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "MỘT nhà cung cấp") {
		t.Fatalf("mượn trộn hai nhóm phải bị từ chối, nhận %v", err)
	}
	_, err = SaveSource(db, sec, KindRerank, SourceInput{Name: "gem", Models: models,
		BorrowRefs: []string{"gemini"}}, opts)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("mượn khoá Gemini chính chủ cho Rerank phải bị từ chối, nhận %v", err)
	}
	src, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "mot nhom", Models: models,
		BorrowRefs: []string{"openai-compatible-a"}}, opts)
	if err != nil {
		t.Fatalf("mượn một nhóm, để trống Base URL phải lưu được: %v", err)
	}
	if src.BaseURL != "" {
		t.Fatalf("để trống địa chỉ phải lưu rỗng (theo khoá), nhận %q", src.BaseURL)
	}
	mems, _ := ResolveSourceMembers(db, sec, host, src)
	u := OwnScanUnit(src, mems)
	if u.BaseURL != "https://a.example/v1" || u.Dialect != "openai" || len(u.Members) != 1 {
		t.Fatalf("nguồn mượn khoá phải gọi địa chỉ của khoá: %+v", u)
	}
	EnrichSourceView(db, sec, host, nil, &src)
	if src.EffectiveBaseURL != "https://a.example/v1" || src.BaseFrom != "borrow" {
		t.Fatalf("bản xem phải nói địa chỉ theo khoá: %q %q", src.EffectiveBaseURL, src.BaseFrom)
	}
	if _, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "khong khoa", Models: models}, opts); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Rerank không mượn khoá mà để trống Base URL vẫn phải báo thiếu, nhận %v", err)
	}
}

func TestEmbedMuonGeminiDeTrongDiaChiTheoKhuonKhoa(t *testing.T) {
	db, sec := openTestDB(t)
	host := testHost("https://a.example/v1", "https://b.example/v1")
	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "gem", Dialect: "openai",
		Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}, BorrowRefs: []string{"gemini"}},
		SaveOptions{Host: &host, RequireBaseURL: true, AllowedDialects: []string{"openai", "gemini"}})
	if err != nil {
		t.Fatalf("Embeddings mượn khoá Gemini, để trống Base URL phải lưu được: %v", err)
	}
	if src.Dialect != "gemini" {
		t.Fatalf("khuôn phải theo khoá mượn (gemini), nhận %q", src.Dialect)
	}
	mems, _ := ResolveSourceMembers(db, sec, host, src)
	if u := OwnScanUnit(src, mems); u.BaseURL != GeminiBaseURL || u.Dialect != "gemini" || len(u.Members) != 2 {
		t.Fatalf("phải gọi Google bằng khuôn gemini, cả 2 khoá: %+v", u)
	}
}

func TestLayDanhSachModelMuonKhoaHoiDungNha(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"rerank-a1"}]}`))
	}))
	defer srv.Close()
	db, sec := openTestDB(t)
	host := testHost(srv.URL+"/v1", "https://b.example/v1")
	res, err := FetchModels(context.Background(), db, sec, host, nil, FetchModelsRequest{
		Kind: KindRerank, BorrowRefs: []string{"openai-compatible-a"}})
	if err != nil || len(res.Models) != 1 || res.Models[0].ID != "rerank-a1" {
		t.Fatalf("lấy danh sách theo khoá mượn: %+v %v", res, err)
	}
	if len(seen) == 0 || seen[0] != "/v1/models Bearer sk-aaaa1111" {
		t.Fatalf("phải hỏi /v1/models của chính nhóm khoá, bằng khoá ấy: %v", seen)
	}
	seen = nil
	res, _ = FetchModels(context.Background(), db, sec, host, nil, FetchModelsRequest{
		Kind: KindRerank, BorrowRefs: []string{"openai-compatible-a", "openai-compatible-b"}})
	if len(seen) != 0 || !strings.Contains(res.Detail, "MỘT nhà cung cấp") {
		t.Fatalf("mượn trộn phải báo lỗi và không gửi khoá đi đâu: %v %+v", seen, res)
	}
}

func TestCayMuonKhoaGuiHoSoVaKhuonChoForm(t *testing.T) {
	db, _ := openTestDB(t)
	host := testHost("https://a.example/v1", "https://b.example/v1")
	opts, err := BuildBorrowable(db, host, "", KindEmbed)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range opts.Providers {
		if g.Provider == "gemini" && g.Dialect != "gemini" {
			t.Errorf("nhóm Gemini ở Embeddings phải mang khuôn gemini, nhận %q", g.Dialect)
		}
		if g.Provider == "openai-compatible-a" && g.Dialect != "openai" {
			t.Errorf("nhóm OpenAI-compatible ở Embeddings phải mang khuôn openai, nhận %q", g.Dialect)
		}
	}
}

// TestBonTabCungMotDanhSachNhaCungCap canh phàn nàn ngày 2026-12-07: tab này
// có Cohere, tab kia có Cloudflare, tab khác không, nên khoá Cohere thêm ở
// Rerank không thấy đâu ở Embeddings. Giờ cả bốn tab nhận CÙNG một danh sách,
// và bảng loại API của từng nhà khớp tài liệu chính chủ (Cohere có Embeddings,
// Cloudflare có Rerank).
func TestBonTabCungMotDanhSachNhaCungCap(t *testing.T) {
	db, _ := openTestDB(t)
	host := testHost("https://a.example/v1", "https://b.example/v1")
	want := map[string]string{
		KindEmbed:     "gemini,cohere,voyage,jina,openai,cloudflare,openai-compatible",
		KindRerank:    "cohere,voyage,jina,cloudflare,tei,openai-compatible",
		KindLive:      "gemini",
		KindSystemOne: "gemini,openai,typesafe,scaledown,foundry,cloudflare,openai-compatible",
	}
	var first string
	for _, kind := range []string{KindEmbed, KindRerank, KindLive, KindSystemOne} {
		opts, err := BuildBorrowable(db, host, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		var all, has []string
		for _, p := range opts.Profiles {
			all = append(all, p.ID)
			if _, ok := p.Formats[kind]; ok {
				has = append(has, p.ID)
			}
		}
		if first == "" {
			first = strings.Join(all, ",")
		} else if got := strings.Join(all, ","); got != first {
			t.Errorf("%s: danh sách nhà cung cấp khác tab đầu:\n%s\n%s", kind, got, first)
		}
		if got := strings.Join(has, ","); got != want[kind] {
			t.Errorf("%s: nhà có loại API này = %s, muốn %s", kind, got, want[kind])
		}
	}
}
