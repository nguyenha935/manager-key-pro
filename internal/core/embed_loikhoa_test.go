package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
)

const câuTàiKhoảnGốc = "You exceeded your quota, organization org-GOC123, key ending 9f2c"

// TestLoiKhoaKhongTatModel: một lượt gọi gặp 403 từng tắt model embedding với MỌI
// khách cho tới khi có người bấm "Gọi thử lại". Nay khoá nghỉ mười phút rồi thôi.
func TestLoiKhoaKhongTatModel(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.SyncNow(context.Background())
	tốt := h.openai.trả
	h.openai.trả = func(int, lượtGọiGiả) (int, string) {
		return 403, `{"error":{"message":"` + câuTàiKhoảnGốc + `"}}`
	}
	const thân = `{"model":"text-embedding-3-small","input":"xin chào"}`
	rec, _ := h.post(thân)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "org-GOC123") {
		t.Errorf("khách nhận %d %s; muốn 403 và không có câu của tài khoản gốc", rec.Code, rec.Body)
	}
	var ghi string
	if err := h.db.SQL().QueryRow(`SELECT error_detail FROM requests ORDER BY rowid DESC LIMIT 1`).Scan(&ghi); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ghi, "org-GOC123") {
		t.Errorf("log của người vận hành mất lý do thật: %q", ghi)
	}
	if v := h.mụcCủa("text-embedding-3-small"); v.State != embed.StateOK {
		t.Fatalf("model thành %s sau một lượt 403, muốn vẫn ok", v.State)
	}
	h.openai.trả = tốt
	if rec, _ = h.post(thân); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("khoá đang nghỉ mà trả %d %s", rec.Code, rec.Body)
	}
	// Người vận hành bấm gọi thử thì hết nghỉ và phục vụ lại.
	if err := h.svc.Reprobe(h.mụcCủa("text-embedding-3-small").CredentialID, "text-embedding-3-small"); err != nil {
		t.Fatal(err)
	}
	if rec, _ = h.post(thân); rec.Code != http.StatusOK {
		t.Errorf("hết nghỉ mà trả %d %s", rec.Code, rec.Body)
	}
}

// TestModelHongViKhoaTuGoiThuLai: khoá hết tiền lúc gọi thử thì model hỏng; nạp tiền
// xong lần quét sau tự gọi thử lại, không cần ai bấm. Hỏng vì model thì không.
func TestModelHongViKhoaTuGoiThuLai(t *testing.T) {
	h := newEmbedHarness(t)
	tốt := h.openai.trả
	h.openai.trả = func(_ int, c lượtGọiGiả) (int, string) {
		if c.Body["model"] == "text-embedding-3-small" {
			return 402, `{"error":{"message":"no credit"}}`
		}
		return 404, `{"error":{"message":"no such model"}}`
	}
	h.svc.SyncNow(context.Background())
	if a, b := h.mụcCủa("text-embedding-3-small"), h.mụcCủa("emb-lon"); a.State != embed.StateFailed || b.State != embed.StateFailed {
		t.Fatalf("tiền đề sai: %s, %s", a.State, b.State)
	}
	h.openai.trả = tốt
	if _, err := h.db.SQL().Exec(`UPDATE extra_targets SET state_at = 1`); err != nil {
		t.Fatal(err)
	}
	h.svc.SyncNow(context.Background())
	if a, b := h.mụcCủa("text-embedding-3-small"), h.mụcCủa("emb-lon"); a.State != embed.StateOK || b.State != embed.StateFailed {
		t.Errorf("hỏng vì khoá → %s, hỏng vì model → %s; muốn ok và failed", a.State, b.State)
	}
}

// TestKhoaGeminiChetThiDungKhoaKhac: Google báo khoá sai bằng HTTP 400. Khoá tốt phải
// được dùng, khách không nhận 400.
func TestKhoaGeminiChetThiDungKhoaKhac(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = func(_ int, c lượtGọiGiả) (int, string) {
		if c.Key == "gkey-a" {
			return 400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`
		}
		return 200, googleTrảVector(c)
	}
	for i := range 4 {
		if rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"xin chào"}`); rec.Code != http.StatusOK {
			t.Fatalf("lượt %d trả %d %s", i, rec.Code, rec.Body)
		}
	}
	chết := 0
	for _, c := range h.google.gọi() {
		if c.Key == "gkey-a" {
			chết++
		}
	}
	if chết > 1 {
		t.Errorf("khoá chết bị gọi %d lần, muốn nghỉ sau lần đầu", chết)
	}
}

// TestModelLoaiTruKhongGoiDuoc: model khớp "Loại trừ model" của nguồn không có trong
// danh sách, nên gọi thẳng tên nó cũng phải bị từ chối.
func TestModelLoaiTruKhongGoiDuoc(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.Secret = h.app.Secret
	if _, err := h.svc.SaveProvider(embed.ProviderInput{
		Name: "Nguồn", Dialect: embed.DialectOpenAI, BaseURL: h.openaiURL(), APIKey: "k", Excluded: []string{"*-preview"},
		Models: []catalog.ConfigModel{{Name: "bge-m3"}, {Name: "emb-x-preview"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, quét := range []bool{false, true} {
		if quét {
			h.svc.SyncNow(context.Background())
		}
		for model, mã := range map[string]int{"bge-m3": 200, "emb-x-preview": 404} {
			if rec, _ := h.post(`{"model":"` + model + `","input":"a"}`); rec.Code != mã {
				t.Errorf("quét=%v %s trả %d %s, muốn %d", quét, model, rec.Code, rec.Body, mã)
			}
		}
		if h.svc.OwnServes("emb-x-preview") || !h.svc.OwnServes("bge-m3") {
			t.Errorf("quét=%v: OwnServes sai", quét)
		}
	}
}

// TestRerankLoiKhoaVaHongKhuon: cùng luật ở đường rerank, và câu trả lời 200 hỏng
// khuôn không được tới khách dưới HTTP 200.
func TestRerankLoiKhoaVaHongKhuon(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	mã, thân := 200, `{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":10}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(mã)
		_, _ = w.Write([]byte(thân))
	}))
	defer srv.Close()
	p, err := svc.SaveProvider(rerank.ProviderInput{Name: "R", Dialect: rerank.DialectCohere, BaseURL: srv.URL, APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "rr"}, {Name: "rr-preview"}}, Excluded: []string{"*-preview"}})
	if err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())
	gọi := func(model string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/rerank", strings.NewReader(`{"model":"`+model+`","query":"q","documents":["a"]}`))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		return rec
	}
	trạngThái := func() (st string) {
		_ = h.db.SQL().QueryRow(`SELECT state FROM extra_targets WHERE model = 'rr'`).Scan(&st)
		return
	}
	if rec := gọi("rr-preview"); rec.Code != http.StatusNotFound {
		t.Errorf("model bị loại trừ trả %d", rec.Code)
	}
	thân = `khong phai json`
	if rec := gọi("rr"); rec.Code != http.StatusBadGateway {
		t.Errorf("câu trả lời hỏng khuôn tới khách bằng HTTP %d: %s", rec.Code, rec.Body)
	}
	svc.Reprobe(p.ID, "rr")
	mã, thân = 401, `{"message":"`+câuTàiKhoảnGốc+`"}`
	if rec := gọi("rr"); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "org-GOC123") {
		t.Errorf("khách nhận %d %s", rec.Code, rec.Body)
	}
	if st := trạngThái(); st == rerank.StateFailed {
		t.Error("một lượt 401 tắt model rerank với mọi khách")
	}
}

// TestHongViKhoaSauMotDuong404: đường đầu tiên máy chủ không có (404), đường sau hỏng vì
// khoá (401). Lần quét sau phải thử lại như mọi model hỏng vì khoá.
func TestHongViKhoaSauMotDuong404(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	chết := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/rerank":
			w.WriteHeader(404)
		case chết:
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"message":"no credit"}`))
		default:
			_, _ = w.Write([]byte(`[{"index":0,"score":0.9}]`))
		}
	}))
	defer srv.Close()
	if _, err := svc.SaveProvider(rerank.ProviderInput{Name: "T", Dialect: rerank.DialectOpenAI, BaseURL: srv.URL, APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "tei"}}}); err != nil {
		t.Fatal(err)
	}
	đọc := func() (st string, mã int) {
		_ = h.db.SQL().QueryRow(`SELECT state, http_status FROM extra_targets WHERE model = 'tei'`).Scan(&st, &mã)
		return
	}
	svc.SyncNow(context.Background())
	if st, mã := đọc(); st != rerank.StateFailed || mã != 401 {
		t.Fatalf("gọi thử ra %s mã %d, muốn failed 401", st, mã)
	}
	chết = false
	if _, err := h.db.SQL().Exec(`UPDATE extra_targets SET state_at = 1`); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())
	if st, _ := đọc(); st != rerank.StateOK {
		t.Errorf("khoá sống lại mà model vẫn %s", st)
	}
}

// TestTatKhoaDauThiKhoaSauVanPhucVu: tắt riêng khoá đầu của nguồn cho một model thì khách
// vẫn gọi được model ấy bằng khoá còn lại, và khoá đã tắt không nhận lượt nào.
func TestTatKhoaDauThiKhoaSauVanPhucVu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.Secret = h.app.Secret
	p, err := h.svc.SaveProvider(embed.ProviderInput{
		Name: "Hai khoá", Dialect: embed.DialectOpenAI, BaseURL: h.openaiURL(),
		Keys:   []extraprov.KeyInput{{APIKey: "khoa-dau"}, {APIKey: "khoa-sau"}},
		Models: []catalog.ConfigModel{{Name: "bge-m3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.SyncNow(context.Background())
	if err = h.svc.SetMemberEnabled(p.ID, "bge-m3", false); err != nil {
		t.Fatal(err)
	}
	trước := len(h.openai.gọi())
	for i := range 6 {
		if rec, _ := h.post(`{"model":"bge-m3","input":"a"}`); rec.Code != http.StatusOK {
			t.Fatalf("lượt %d trả %d %s", i, rec.Code, rec.Body)
		}
	}
	for _, c := range h.openai.gọi()[trước:] {
		if c.Key != "khoa-sau" {
			t.Errorf("khoá đã tắt vẫn nhận lượt")
		}
	}
	v := h.mụcCủa("bge-m3")
	if !v.Enabled || v.ActiveMembers != 1 || len(v.Members) != 2 || v.Members[0].Enabled || !v.Members[1].Enabled {
		t.Errorf("trang hiện bật=%v, %d khoá chạy, %+v", v.Enabled, v.ActiveMembers, v.Members)
	}
}
