package extraprov

import (
	"errors"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

const (
	acctA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	acctB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func cfRoot(acct string) string {
	return "https://api.cloudflare.com/client/v4/accounts/" + acct + "/ai"
}

// TestCloudflareAccountIDTheoTungKhoa: token Cloudflare thuộc một tài khoản,
// nên một nguồn nhiều token của nhiều tài khoản phải gọi mỗi token vào đúng
// tài khoản của nó (trước 2026-12-07 Account ID nằm ở địa chỉ chung của nguồn).
func TestCloudflareAccountIDTheoTungKhoa(t *testing.T) {
	db, sec := openTestDB(t)
	opts := SaveOptions{RequireBaseURL: true, DefaultDialect: "openai", AllowedDialects: []string{"openai"}}
	models := []catalog.ConfigModel{{Name: "@cf/baai/bge-m3"}}
	tpl := CloudflareAccountTemplate + "/v1"

	// Thiếu Account ID ở một khoá đang bật: từ chối, nói rõ khoá nào.
	_, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: "tok-a", BaseURL: cfRoot(acctA)}, {APIKey: "tok-b"}}}, opts)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "khoá thứ 2 chưa có Account ID") {
		t.Fatalf("khoá thiếu Account ID phải bị từ chối, nhận %v", err)
	}
	// Account ID sai độ dài: từ chối.
	_, err = SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: "tok-a", BaseURL: "https://api.cloudflare.com/client/v4/accounts/abc/ai"}}}, opts)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Account ID 32") {
		t.Fatalf("Account ID sai phải bị từ chối, nhận %v", err)
	}

	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: "tok-a", BaseURL: cfRoot(acctA) + "/v1"}, {APIKey: "tok-b", BaseURL: cfRoot(acctB)}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(src.Keys) != 2 || src.Keys[0].BaseURL != cfRoot(acctA) || src.Keys[1].BaseURL != cfRoot(acctB) {
		t.Fatalf("mỗi khoá phải lưu gốc tài khoản của nó: %+v", src.Keys)
	}
	mems, why := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
	if why != "" || len(mems) != 2 {
		t.Fatalf("giải khoá: %q %+v", why, mems)
	}
	u := OwnScanUnit(src, mems)
	got := map[string]string{}
	for _, m := range u.Members {
		got[m.APIKey] = m.BaseURL
	}
	if got["tok-a"] != cfRoot(acctA)+"/v1" || got["tok-b"] != cfRoot(acctB)+"/v1" {
		t.Fatalf("Embeddings: mỗi token gọi .../ai/v1 của tài khoản mình: %v", got)
	}
	if IsAccountTemplate(u.BaseURL) {
		t.Fatalf("đơn vị không được mang khuôn {account_id} làm địa chỉ gọi: %s", u.BaseURL)
	}

	// Nguồn Rerank mượn hai khoá ấy: mỗi khoá giữ tài khoản của nó, gốc .../ai.
	rr, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "cf rr", Models: []catalog.ConfigModel{{Name: "@cf/baai/bge-reranker-base"}},
		BorrowRefs: []string{src.ID}}, SaveOptions{DefaultDialect: "openai", AllowedDialects: []string{"openai", "cloudflare"}})
	if err != nil {
		t.Fatal(err)
	}
	if rr.Dialect != "cloudflare" {
		t.Errorf("mượn khoá Cloudflare cho Rerank phải lấy khuôn cloudflare, nhận %q", rr.Dialect)
	}
	rmems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, rr)
	ru := OwnScanUnit(rr, rmems)
	got = map[string]string{}
	for _, m := range ru.Members {
		got[m.APIKey] = m.BaseURL
	}
	if got["tok-a"] != cfRoot(acctA) || got["tok-b"] != cfRoot(acctB) {
		t.Fatalf("Rerank mượn khoá: mỗi token gọi .../ai của tài khoản mình: %v", got)
	}

	// Xoá nguồn thì địa chỉ riêng của khoá đi theo.
	if err := DeleteSource(db, KindRerank, rr.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteSource(db, KindEmbed, src.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_source_key_bases`).Scan(&n)
	if n != 0 {
		t.Fatalf("xoá nguồn còn sót %d địa chỉ riêng của khoá", n)
	}
}

// TestMuonNhieuTaiKhoanCloudflareTuCPA: khoá Cloudflare trong config.yaml của
// CPA khác Account ID vẫn là MỘT nhà cung cấp: mượn chung được, mỗi khoá gọi
// tài khoản của nó.
func TestMuonNhieuTaiKhoanCloudflareTuCPA(t *testing.T) {
	db, sec := openTestDB(t)
	host := catalog.HostCredentials{Credentials: []catalog.ConfigCredential{
		{ID: "openai-compatibility:cf:1", Provider: "cf", Kind: "openai-compatibility:cf", BaseURL: cfRoot(acctA) + "/v1", APIKey: "tok-a"},
		{ID: "openai-compatibility:cf:2", Provider: "cf", Kind: "openai-compatibility:cf", BaseURL: cfRoot(acctB) + "/v1", APIKey: "tok-b"},
	}}
	src, err := SaveSource(db, sec, KindSystemOne, SourceInput{Name: "cf dec", Models: []catalog.ConfigModel{{Name: "@cf/cloudflare/clef"}},
		BorrowRefs: []string{"cf"}}, SaveOptions{Host: &host})
	if err != nil {
		t.Fatalf("mượn hai tài khoản Cloudflare của CPA phải lưu được: %v", err)
	}
	mems, _ := ResolveSourceMembers(db, sec, host, src)
	if _, _, errB := BorrowedEndpoint(mems, KindSystemOne); errB != nil {
		t.Fatalf("hai tài khoản Cloudflare là một nhóm: %v", errB)
	}
	got := map[string]string{}
	for _, m := range mems {
		got[m.APIKey] = MemberEndpoint(src, m).BaseURL
	}
	if got["tok-a"] != cfRoot(acctA) || got["tok-b"] != cfRoot(acctB) {
		t.Fatalf("Decision: mỗi token gọi .../ai của tài khoản mình: %v", got)
	}
}

// TestDiaChiRiengCuaKhoaMayChuTuHost: nhà không có địa chỉ chung (Foundry, máy
// chủ tự host): khoá có địa chỉ riêng gọi địa chỉ ấy, khoá để trống gọi Base
// URL của nguồn.
func TestDiaChiRiengCuaKhoaMayChuTuHost(t *testing.T) {
	db, sec := openTestDB(t)
	src, err := SaveSource(db, sec, KindRerank, SourceInput{Name: "tei", BaseURL: "http://tei-1.local:8080", Dialect: "tei",
		Models: []catalog.ConfigModel{{Name: "bge"}},
		Keys:   []KeyInput{{APIKey: "k1"}, {APIKey: "k2", BaseURL: "http://tei-2.local:8080/"}}},
		SaveOptions{RequireBaseURL: true, DefaultDialect: "tei", AllowedDialects: []string{"tei"}})
	if err != nil {
		t.Fatal(err)
	}
	mems, _ := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src)
	u := OwnScanUnit(src, mems)
	got := map[string]string{}
	for _, m := range u.Members {
		got[m.APIKey] = m.BaseURL
	}
	if got["k1"] != "http://tei-1.local:8080" || got["k2"] != "http://tei-2.local:8080" {
		t.Fatalf("địa chỉ gọi từng khoá: %v", got)
	}
}
