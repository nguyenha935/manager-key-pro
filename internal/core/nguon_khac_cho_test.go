package core

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

const (
	thânẢnh = `{"model":"jev-1.13-free","state":"photo","questions":{"urgent":{"type":"noul","instructions":"?"}},"assets":%s}`
	mộtẢnh  = `{"photo":{"type":"image","format":"png","data_base64":"iVBORw0KGgo="}}`
)

// nhàChỉNhậnChữ dựng một nhà nói khuôn OpenAI Decisions, thứ không chở được ảnh.
func nhàChỉNhậnChữ(t *testing.T) (*nhàKhuôn, string) {
	return dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /v1/decisions": func(_ *http.Request, b map[string]any) (int, string) {
			if _, ok := b["state"]; ok {
				return 400, `{"error":{"message":"Unrecognized request argument supplied: state"}}`
			}
			return 200, `{"answers":[{"type":"predicate","name":"urgent","probability":0.9}],"usage":{"input_tokens":30,"output_tokens":1}}`
		},
	})
}

// TestSystemOneNguonKhongChoDuocAnhThiThuNguonKhac: khuôn của nguồn đứng trước không chở
// được ảnh là chuyện của nguồn ấy. Nguồn xếp sau nhận ảnh thì khách phải tới được nó, dù
// đứng trước là nhiều nguồn hơn số lần gọi tối đa.
func TestSystemOneNguonKhongChoDuocAnhThiThuNguonKhac(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	p, base := nhàChỉNhậnChữ(t)
	for i := range 4 {
		src := h.addSource(systemone.SourceInput{Name: fmt.Sprintf("Chữ %d", i), BaseURL: base,
			APIKey: fmt.Sprintf("khoa-chu-%d", i), Priority: 10})
		if r, err := h.svc.ProbeSource(context.Background(), src.ID, ""); err != nil || r.State != systemone.ProbeOK {
			t.Fatalf("gọi thử nguồn %d: %+v, lỗi %v", i, r, err)
		}
	}
	h.addSource(systemone.SourceInput{Name: "Nhận ảnh", APIKey: "khoa-anh"})

	// Khai assets mà không có ảnh nào thì vẫn là request chữ, nguồn đứng trước phục vụ được.
	for _, assets := range []string{`{}`, `null`} {
		if rec, _ := h.post(fmt.Sprintf(thânẢnh, assets)); rec.Code != 200 || len(h.up.gọi()) != 0 {
			t.Errorf("assets %s: mã %d, nguồn nhận ảnh bị gọi %d lần, thân %s", assets, rec.Code, len(h.up.gọi()), rec.Body)
		}
	}

	trước := len(p.lượt())
	rec, _ := h.post(fmt.Sprintf(thânẢnh, mộtẢnh))
	if rec.Code != 200 || len(h.up.gọi()) == 0 || len(p.lượt()) != trước {
		t.Fatalf("có ảnh: mã %d, nguồn nhận ảnh được gọi %d lần, nguồn chữ thêm %d lần, thân %s",
			rec.Code, len(h.up.gọi()), len(p.lượt())-trước, rec.Body)
	}

	// Lỗi thật của nguồn nhận ảnh không bị câu "không nhận ảnh" của nguồn khác che mất.
	h.up.trả = func(int, lượtSystemOne) (int, string) { return 402, lỗi402 }
	if rec, _ = h.post(fmt.Sprintf(thânẢnh, mộtẢnh)); rec.Code != http.StatusPaymentRequired {
		t.Errorf("nguồn nhận ảnh hết tiền: mã %d, muốn 402, thân %s", rec.Code, rec.Body)
	}
}

// TestSystemOneNguonChuaDoDuongVanTinhLuotGoi: nguồn chưa dò đường thì mỗi khoá có gửi thật
// vài lượt trước khi plugin từ chối, nên khoá ấy vẫn tính vào số lần gọi tối đa.
func TestSystemOneNguonChuaDoDuongVanTinhLuotGoi(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	p, base := nhàChỉNhậnChữ(t)
	keys := make([]extraprov.KeyInput, 8)
	for i := range keys {
		keys[i].APIKey = fmt.Sprintf("khoa-%d", i)
	}
	h.addSource(systemone.SourceInput{Name: "Nhiều khoá", BaseURL: base, Keys: keys})
	if rec, _ := h.post(fmt.Sprintf(thânẢnh, mộtẢnh)); rec.Code != 400 {
		t.Errorf("mã %d, muốn 400, thân %s", rec.Code, rec.Body)
	}
	dùng := map[string]bool{}
	for _, c := range p.lượt() {
		dùng[c.Headers.Get("Authorization")] = true
	}
	if len(dùng) > 3 {
		t.Errorf("một request gửi ra ngoài bằng %d khoá, muốn nhiều nhất 3", len(dùng))
	}
}

// TestEmbedNguonKhongChoDuocInputThiThuNguonKhac: mảng token chỉ có nghĩa với khuôn
// OpenAI. Model ấy có cả nguồn Gemini đứng trước thì khách vẫn tới được nguồn OpenAI.
func TestEmbedNguonKhongChoDuocInputThiThuNguonKhac(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.Secret = h.app.Secret
	host, err := catalog.ReadHostCredentials(h.svc.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	gemini := embed.ProviderInput{Name: "Google", Dialect: embed.DialectGemini, Priority: 10,
		Models: []catalog.ConfigModel{{Name: "gemini-embedding-2", Alias: "emb-chung"}}}
	for _, c := range host.Credentials {
		if c.Kind == "gemini:apikey" {
			gemini.BaseURL = c.BaseURL
		}
	}
	for i := range 4 {
		gemini.Keys = append(gemini.Keys, extraprov.KeyInput{APIKey: fmt.Sprintf("khoa-google-%d", i)})
	}
	for _, in := range []embed.ProviderInput{gemini, {Name: "OpenAI", Dialect: embed.DialectOpenAI, BaseURL: h.openaiURL(),
		APIKey: "khoa-openai", Models: []catalog.ConfigModel{{Name: "bge-m3", Alias: "emb-chung"}}}} {
		if _, err := h.svc.SaveProvider(in); err != nil {
			t.Fatal(err)
		}
	}
	h.svc.SyncNow(context.Background())
	google, openai := len(h.google.gọi()), len(h.openai.gọi())
	rec, _ := h.post(`{"model":"emb-chung","input":[[1,2,3]]}`)
	if rec.Code != 200 || len(h.google.gọi()) != google || len(h.openai.gọi()) != openai+1 {
		t.Fatalf("mã %d, Google thêm %d lượt, OpenAI thêm %d lượt, thân %s",
			rec.Code, len(h.google.gọi())-google, len(h.openai.gọi())-openai, rec.Body)
	}
	if c := h.openai.gọi()[openai]; c.Key != "khoa-openai" {
		t.Errorf("gọi bằng khoá %q", c.Key)
	}
	// Chữ thường vẫn đi nguồn đứng trước.
	if rec, _ = h.post(`{"model":"emb-chung","input":"a"}`); rec.Code != 200 || len(h.google.gọi()) != google+1 {
		t.Errorf("chữ: mã %d, Google thêm %d lượt", rec.Code, len(h.google.gọi())-google)
	}
}
