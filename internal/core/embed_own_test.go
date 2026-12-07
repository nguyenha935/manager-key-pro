package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
)

const khoáRiêng = "khoa-rieng-bi-mat-9f2c"

// thêmNguồnRiêng thêm một nguồn OpenAI trỏ vào cổng giả của harness.
func (h *embedHarness) thêmNguồnRiêng(baseURL string) embed.Provider {
	h.t.Helper()
	h.svc.Secret = h.app.Secret
	p, err := h.svc.SaveProvider(embed.ProviderInput{
		Name: "Jina", Dialect: embed.DialectOpenAI, BaseURL: baseURL, APIKey: khoáRiêng,
		Models: []catalog.ConfigModel{{Name: "jina-embeddings-v3", Alias: "emb-jina"}},
	})
	if err != nil {
		h.t.Fatalf("thêm nguồn: %v", err)
	}
	return p
}

func (h *embedHarness) openaiURL() string {
	h.t.Helper()
	// Lấy địa chỉ cổng giả từ chính config.yaml của harness: khối thu trỏ vào đó.
	host, err := catalog.ReadHostCredentials(h.svc.ConfigPath())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, c := range host.Credentials {
		if c.Kind == "openai-compatibility:thu" {
			return c.BaseURL
		}
	}
	h.t.Fatal("không thấy khối thu")
	return ""
}

func TestEmbedNguonRiengGoiTinhTienVaKhongLoKhoa(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	p := h.thêmNguồnRiêng(h.openaiURL())
	if !strings.HasPrefix(p.ID, embed.OwnProvider+":") || !p.HasKey || p.KeyLast4 != "9f2c" {
		t.Fatalf("nguồn vừa thêm: %+v", p)
	}

	// Khoá KHÔNG có ở bản rõ trong cơ sở dữ liệu, và không có trong thứ trang
	// quản trị nhận.
	var cipher []byte
	if err := h.db.SQL().QueryRow(`SELECT key_cipher FROM extra_source_keys WHERE source_id = ?`, p.ID).Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	if len(cipher) == 0 || strings.Contains(string(cipher), khoáRiêng) {
		t.Errorf("khoá lưu dạng bản rõ hoặc không lưu: %d byte", len(cipher))
	}
	h.svc.SyncNow(context.Background())
	ov, err := h.svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ov)
	if strings.Contains(string(raw), khoáRiêng) {
		t.Fatal("trang quản trị nhận được khoá của nguồn riêng")
	}
	// Trang đọc m.name và m.alias viết thường. Đo ngày 2026-10-16: thiếu thẻ
	// json thì Go trả Name/Alias, hộp sửa hiện ô model trống và lần lưu sau bị
	// từ chối "cần ít nhất một model".
	if !strings.Contains(string(raw), `"models":[{"name":"jina-embeddings-v3","alias":"emb-jina"}]`) {
		t.Errorf("danh sách model của nguồn không theo khuôn trang đọc: %s", raw)
	}
	var thấy bool
	for _, v := range ov.Targets {
		if v.CredentialID == p.ID && v.Model == "emb-jina" {
			thấy = v.State == "ok" && v.DetectedBy == embed.DetectedByOwn && v.Dialect == embed.DialectOpenAI && v.Label == "Jina …9f2c"
		}
	}
	if !thấy {
		t.Fatalf("cặp của nguồn riêng sau gọi thử: %+v", ov.Targets)
	}

	before := len(h.openai.gọi())
	rec, out := h.post(`{"model":"emb-jina","input":["một","hai"]}`)
	if rec.Code != 200 || out["model"] != "emb-jina" {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.openai.gọi()[before:]
	if len(calls) != 1 || calls[0].Key != khoáRiêng || calls[0].Body["model"] != "jina-embeddings-v3" {
		t.Fatalf("lượt gọi nguồn riêng: %+v", calls)
	}
	id, kind, outcome, _, auth := h.lastRequest()
	s, _ := h.settlement(id, "served")
	if kind != "embed" || outcome != "ok" || auth != p.ID || s.Provider != p.Provider || s.TotalTokens != 80 {
		t.Errorf("hàng request %s/%s auth=%s, dòng chốt %+v", kind, outcome, auth, s)
	}
}

func TestEmbedNguonRiengSuaGiuKhoaXoaThiGone(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	p := h.thêmNguồnRiêng(h.openaiURL())

	// Sửa mà không gửi khoá: GIỮ khoá cũ.
	sửa, err := h.svc.SaveProvider(embed.ProviderInput{
		ID: p.ID, Name: "Jina mới", Dialect: embed.DialectOpenAI, BaseURL: p.BaseURL,
		Models: []catalog.ConfigModel{{Name: "jina-embeddings-v3", Alias: "emb-jina"}},
	})
	if err != nil || !sửa.HasKey || sửa.KeyLast4 != "9f2c" || sửa.Name != "Jina mới" {
		t.Fatalf("sửa không gửi khoá: %+v, lỗi %v", sửa, err)
	}
	h.svc.SyncNow(context.Background())
	if rec, _ := h.post(`{"model":"emb-jina","input":"x"}`); rec.Code != 200 {
		t.Fatalf("sau khi sửa: mã %d", rec.Code)
	}
	if calls := h.openai.gọi(); calls[len(calls)-1].Key != khoáRiêng {
		t.Errorf("sau khi sửa gọi bằng khoá khác khoá cũ")
	}

	// Xoá: hàng danh mục thành gone, model không còn phục vụ.
	if err := h.svc.DeleteProvider(p.ID); err != nil {
		t.Fatal(err)
	}
	var st string
	if err := h.db.SQL().QueryRow(`SELECT status FROM upstream_accounts WHERE id = ?`, p.ID).Scan(&st); err != nil || st != catalog.StatusGone {
		t.Errorf("credential sau khi xoá nguồn: %q %v", st, err)
	}
	h.svc.SyncNow(context.Background())
	if rec, _ := h.post(`{"model":"emb-jina","input":"x"}`); rec.Code != 404 {
		t.Errorf("model của nguồn đã xoá trả %d, muốn 404", rec.Code)
	}
}

func TestEmbedNguonRiengKhoaMaHoaSaiThiBaoLoi(t *testing.T) {
	h := newEmbedHarness(t)
	p := h.thêmNguồnRiêng(h.openaiURL())
	h.svc.Secret = []byte("ffffffffffffffffffffffffffffffff")
	h.svc.SyncNow(context.Background())
	ov, _ := h.svc.Overview()
	for _, v := range ov.Providers {
		if v.ID == p.ID && v.Error == "" {
			t.Error("khoá mã hoá sai mà nguồn không báo lỗi")
		}
	}
	for _, v := range ov.Targets {
		if v.CredentialID == p.ID {
			t.Errorf("nguồn không giải được khoá vẫn có cặp phục vụ: %+v", v)
		}
	}
	// Không có khoá mã hoá dùng được thì không lưu được khoá mới, và câu lỗi
	// nói đúng lý do cho người vận hành, không phải lỗi thư viện mã hoá.
	h.svc.Secret = nil
	_, err := h.svc.SaveProvider(embed.ProviderInput{Name: "x", Dialect: embed.DialectOpenAI,
		BaseURL: "https://x.example/v1", APIKey: "k", Models: []catalog.ConfigModel{{Name: "m"}}})
	if err == nil || !strings.Contains(err.Error(), "khoá mã hoá của plugin không dùng được") {
		t.Errorf("lưu khi không có khoá mã hoá: %v", err)
	}
}

func TestEmbedNguonRiengTuChoiNhapSai(t *testing.T) {
	h := newEmbedHarness(t)
	h.svc.Secret = h.app.Secret
	cases := []embed.ProviderInput{
		{Name: "", Dialect: "openai", BaseURL: "https://x/v1", Models: []catalog.ConfigModel{{Name: "m"}}},
		{Name: "a", Dialect: "cohere", BaseURL: "https://x/v1", Models: []catalog.ConfigModel{{Name: "m"}}},
		{Name: "a", Dialect: "openai", BaseURL: "", Models: []catalog.ConfigModel{{Name: "m"}}},
		{Name: "a", Dialect: "openai", BaseURL: "khong-phai-url", Models: []catalog.ConfigModel{{Name: "m"}}},
		{Name: "a", Dialect: "openai", BaseURL: "https://x/v1"},
		{Name: "a", Dialect: "openai", BaseURL: "https://x/v1", Models: []catalog.ConfigModel{{Name: "m1", Alias: "x"}, {Name: "m2", Alias: "x"}}},
	}
	for i, in := range cases {
		if _, err := h.svc.SaveProvider(in); !errors.Is(err, embed.ErrInvalid) {
			t.Errorf("ca %d: lỗi %v, muốn ErrInvalid", i, err)
		}
	}
	// Gemini không cần base URL; nguồn không khoá (máy chủ nội bộ) lưu được.
	if _, err := h.svc.SaveProvider(embed.ProviderInput{Name: "g", Dialect: "gemini",
		Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}}); err != nil {
		t.Errorf("gemini không base URL: %v", err)
	}
}

// TestEmbedNguonRiengChayKhiChuaCoConfigCPA: chưa tìm thấy config.yaml của CPA
// thì nguồn riêng vẫn phục vụ được.
func TestEmbedNguonRiengChayKhiChuaCoConfigCPA(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	url := h.openaiURL()
	h.svc.ConfigPath = func() string { return "" }
	h.thêmNguồnRiêng(url)
	h.svc.SyncNow(context.Background())
	rec, _ := h.post(`{"model":"emb-jina","input":"x"}`)
	if rec.Code != 200 {
		t.Errorf("không có config.yaml: mã %d, thân %s", rec.Code, rec.Body.String())
	}
}
