package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// Lỗi của khoá không nói gì về model, lỗi của khách không nói gì về khoá lẫn model
// (extraprov.Verdict). Các phép kiểm ở đây chạy luật ấy trên đường thật của từng loại API.

// nhàNhiềuKhoá là một nhà cung cấp mà mỗi khoá có câu trả lời riêng. Khoá không có tên trong
// mã thì chạy tốt.
type nhàNhiềuKhoá struct {
	mu  sync.Mutex
	mã  map[string]int
	gọi map[string]int
	tốt string
}

func dựngNhàNhiềuKhoá(t *testing.T, tốt string, mã map[string]int) (*nhàNhiềuKhoá, string) {
	t.Helper()
	n := &nhàNhiềuKhoá{mã: mã, gọi: map[string]int{}, tốt: tốt}
	srv := httptest.NewServer(n)
	t.Cleanup(srv.Close)
	return n, srv.URL
}

func (n *nhàNhiềuKhoá) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	n.mu.Lock()
	n.gọi[k]++
	mã := n.mã[k]
	n.mu.Unlock()
	if mã == 0 {
		_, _ = w.Write([]byte(n.tốt))
		return
	}
	w.WriteHeader(mã)
	_, _ = fmt.Fprintf(w, `{"error":{"message":"lỗi %d"}}`, mã)
}

func (n *nhàNhiềuKhoá) đặt(mã map[string]int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.mã = mã
}

func (n *nhàNhiềuKhoá) sốLượt(k string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.gọi[k]
}

func bộKhoá(n int) []extraprov.KeyInput {
	out := make([]extraprov.KeyInput, n)
	for i := range out {
		out[i] = extraprov.KeyInput{APIKey: fmt.Sprintf("k%d", i)}
	}
	return out
}

func (h *harness) môHình(model string) (st string, mã int) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(`SELECT state, http_status FROM extra_targets WHERE model = ?`, model).Scan(&st, &mã); err != nil {
		h.t.Fatal(err)
	}
	return st, mã
}

// chỉDùngKhoáĐầu gán key của khách vào đúng khoá đầu tiên của nguồn.
func (h *harness) chỉDùngKhoáĐầu() {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO key_account_bindings (key_id, account_ref, created_at)
		SELECT ?, id, 1 FROM extra_source_keys ORDER BY seq LIMIT 1`, h.keyID); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) lùiMốc(tuổi time.Duration) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`UPDATE extra_targets SET state_at = ?`, time.Now().Add(-tuổi).UnixMilli()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) gọiRerank(svc *rerank.Service, thân string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/rerank", strings.NewReader(thân))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

const (
	vectorTốt = `{"data":[{"index":0,"embedding":[1,2]}],"usage":{"prompt_tokens":3}}`
	rerankTốt = `{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":3}}`
	hỏiRerank = `{"model":"rr","query":"q","documents":["a"]}`
)

// TestTepCuaKhachKhongChoKhoaNghi: khách trỏ tới một tệp Google không cho mở. Mọi khoá trả
// 403 hay 404 cho tệp ấy, và request sau của khách khác vẫn chạy ngay.
func TestTepCuaKhachKhongChoKhoaNghi(t *testing.T) {
	for _, mã := range []int{403, 404} {
		t.Run(fmt.Sprint(mã), func(t *testing.T) {
			h := newEmbedHarness(t)
			h.attachCredit(1_000_000_000)
			h.google.trả = func(_ int, c lượtGọiGiả) (int, string) {
				if thân, _ := json.Marshal(c.Body); strings.Contains(string(thân), "fileUri") {
					return mã, `{"error":{"message":"You do not have permission to access the File abc or it may not exist."}}`
				}
				return 200, googleTrảVector(c)
			}
			const chữ = `{"model":"Gemini Embedding 2","input":"xin chào"}`
			if rec, _ := h.post(chữ); rec.Code != 200 {
				t.Fatalf("tiền đề sai: %d %s", rec.Code, rec.Body)
			}
			rec, _ := h.post(`{"model":"Gemini Embedding 2","input":[{"type":"image_url","image_url":{"url":"https://generativelanguage.googleapis.com/v1beta/files/abc"}}]}`)
			if rec.Code != mã || !strings.Contains(rec.Body.String(), "địa chỉ tệp") {
				t.Errorf("khách nhận %d %s, muốn %d và lời nhắc kiểm địa chỉ tệp", rec.Code, rec.Body, mã)
			}
			for i := range 3 {
				if rec, _ := h.post(chữ); rec.Code != 200 {
					t.Fatalf("lượt chữ %d sau đó trả %d %s", i, rec.Code, rec.Body)
				}
			}
		})
	}
}

// Test403KhoaCuoiCungChiNghiNgan: nhà cung cấp Decision chặn nội dung bằng 403. Nguồn chỉ có
// một khoá thì khoá ấy nghỉ nửa phút, không phải mười phút.
func Test403KhoaCuoiCungChiNghiNgan(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Path != "/inference/systemone/v1/systemone" {
			return 404, `{"error":{"message":"not found"}}`
		}
		if strings.Contains(string(c.Raw), "bị chặn") {
			return 403, `{"error":{"message":"input flagged"}}`
		}
		return 200, jevTrảLời(c)
	}
	if _, err := h.svc.SaveSource(systemone.SourceInput{Name: "N", BaseURL: h.base, APIKey: "k", Models: []catalog.ConfigModel{{Name: "jev-1"}}}); err != nil {
		t.Fatal(err)
	}
	hỏi := func(state string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/systemone",
			strings.NewReader(`{"model":"jev-1","state":"`+state+`","questions":{"urgent":{"type":"noul","instructions":"?"}}}`))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		h.svc.ServeHTTP(rec, req)
		return rec
	}
	if rec := hỏi("bình thường"); rec.Code != 200 {
		t.Fatalf("tiền đề sai: %d %s", rec.Code, rec.Body)
	}
	if rec := hỏi("bị chặn"); rec.Code != 403 {
		t.Fatalf("nội dung bị chặn trả %d", rec.Code)
	}
	var chờ int
	_, _ = fmt.Sscan(hỏi("bình thường").Header().Get("Retry-After"), &chờ)
	if chờ < 1 || chờ > 30 {
		t.Errorf("mọi khách phải chờ %d giây sau một request bị chặn, muốn không quá 30", chờ)
	}
}

// TestBaKhoaChetDungDauKhongTatModel: ba khoá đầu của nguồn đã chết, các khoá sau vẫn sống. Gọi
// thử phải đi tới khoá sống, ở cả bốn loại API.
func TestBaKhoaChetDungDauKhongTatModel(t *testing.T) {
	chết := map[string]int{"k0": 401, "k1": 402, "k2": 403}
	t.Run("embeddings", func(t *testing.T) {
		h := newEmbedHarness(t)
		h.attachCredit(1_000_000_000)
		h.svc.Secret = h.app.Secret
		_, địaChỉ := dựngNhàNhiềuKhoá(t, vectorTốt, chết)
		if _, err := h.svc.SaveProvider(embed.ProviderInput{Name: "N", Dialect: embed.DialectOpenAI, BaseURL: địaChỉ + "/v1",
			Keys: bộKhoá(6), Models: []catalog.ConfigModel{{Name: "bge-m3"}}}); err != nil {
			t.Fatal(err)
		}
		h.svc.SyncNow(context.Background())
		if st, mã := h.môHình("bge-m3"); st != embed.StateOK {
			t.Errorf("model %s (HTTP %d) trong khi ba khoá vẫn sống", st, mã)
		}
	})
	t.Run("rerank", func(t *testing.T) {
		h, svc := newRerankTestHarness(t)
		_, địaChỉ := dựngNhàNhiềuKhoá(t, rerankTốt, chết)
		if _, err := svc.SaveProvider(rerank.ProviderInput{Name: "N", Dialect: rerank.DialectCohere, BaseURL: địaChỉ,
			Keys: bộKhoá(6), Models: []catalog.ConfigModel{{Name: "rr"}}}); err != nil {
			t.Fatal(err)
		}
		svc.SyncNow(context.Background())
		if st, mã := h.môHình("rr"); st != rerank.StateOK {
			t.Errorf("model %s (HTTP %d) trong khi ba khoá vẫn sống", st, mã)
		}
	})
	t.Run("decision", func(t *testing.T) {
		h := newSystemOneHarness(t)
		h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
			switch mã := chết[c.Key]; {
			case c.Path != "/inference/systemone/v1/systemone":
				return 404, `{}`
			case mã != 0 || c.Key == "":
				return max(mã, 401), `{"error":{"message":"khoá hỏng"}}`
			}
			return 200, jevTrảLời(c)
		}
		src, err := h.svc.SaveSource(systemone.SourceInput{Name: "N", BaseURL: h.base, Keys: bộKhoá(6), Models: []catalog.ConfigModel{{Name: "jev-1"}}})
		if err != nil {
			t.Fatal(err)
		}
		if p, err := h.svc.ProbeSource(context.Background(), src.ID, "jev-1"); err != nil || p.State != systemone.ProbeOK {
			t.Errorf("gọi thử: %s %s %v", p.State, p.Detail, err)
		}
	})
	t.Run("live", func(t *testing.T) {
		h := newHarness(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if mã := chết[r.Header.Get("X-Goog-Api-Key")]; mã != 0 {
				w.WriteHeader(mã)
				return
			}
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			_, _, _ = c.Read(r.Context())
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"setupComplete":{}}`))
			_, _, _ = c.Read(r.Context())
		}))
		defer srv.Close()
		svc := live.New(h.db, h.engine, func() string { return "" })
		svc.Secret = h.app.Secret
		p, err := svc.SaveProvider(live.ProviderInput{Name: "N", BaseURL: srv.URL, Keys: bộKhoá(6), Models: []catalog.ConfigModel{{Name: "g-live"}}})
		if err != nil {
			t.Fatal(err)
		}
		svc.SyncNow(context.Background())
		if v, err := svc.Probe(context.Background(), p.ID, "g-live"); err != nil || v.State != live.StateOK {
			t.Errorf("gọi thử: %s %s %v", v.State, v.Detail, err)
		}
	})
}

// TestMotKhoa404KhongTatModel: một khoá không được mở model trả 404, các khoá khác đang quá
// tải. Model vẫn chạy, và khoá 404 không bị gọi lại khi còn khoá khác.
func TestMotKhoa404KhongTatModel(t *testing.T) {
	kiểm := func(t *testing.T, h *harness, n *nhàNhiềuKhoá, model string, gọi func() int, gọiThửLại, quét func()) {
		if st, _ := h.môHình(model); st != extraprov.StateOK {
			t.Fatalf("tiền đề sai: %s", st)
		}
		n.đặt(map[string]int{"k0": 404, "k1": 404, "k2": 429, "k3": 429, "k4": 429})
		for range 3 {
			gọi()
		}
		if st, mã := h.môHình(model); st != extraprov.StateOK {
			t.Fatalf("model thành %s (HTTP %d) vì khoá riêng lẻ trả 404", st, mã)
		}
		gọiThửLại() // cho các khoá hết nghỉ
		n.đặt(map[string]int{"k0": 404})
		for i := range 10 {
			if mã := gọi(); mã != 200 {
				t.Fatalf("lượt %d trả %d trong khi bốn khoá đang tốt", i, mã)
			}
		}
		if trước := n.sốLượt("k0"); trước > 8 {
			t.Errorf("khoá 404 bị gọi %d lần", trước)
		}
		// Khách chỉ được dùng đúng khoá vừa trả 404: khoá ấy bị xếp SAU chứ không bị cấm.
		h.chỉDùngKhoáĐầu()
		n.đặt(nil)
		if mã := gọi(); mã != 200 {
			t.Errorf("khách gán vào khoá vừa trả 404 nhận %d dù khoá đã tốt", mã)
		}
		if _, err := h.db.SQL().Exec(`DELETE FROM key_account_bindings`); err != nil {
			t.Fatal(err)
		}
		// Mọi khoá cùng nói không có model thì mới là chuyện của model.
		n.đặt(map[string]int{"k0": 404, "k1": 404, "k2": 404, "k3": 404, "k4": 404})
		for range 3 {
			gọi()
		}
		if st, _ := h.môHình(model); st != extraprov.StateFailed {
			t.Errorf("mọi khoá trả 404 mà model vẫn %s", st)
		}
		// Một khoá chết hẳn không giữ model đã bị gỡ sống mãi: nó không bao giờ trả 404.
		gọiThửLại()
		n.đặt(nil)
		gọi()
		if st, _ := h.môHình(model); st != extraprov.StateOK {
			t.Fatalf("tiền đề sai: %s", st)
		}
		n.đặt(map[string]int{"k0": 401, "k1": 404, "k2": 404, "k3": 404, "k4": 404})
		for range 6 {
			gọi()
		}
		if st, mã := h.môHình(model); st != extraprov.StateFailed || mã != 401 {
			t.Errorf("mọi khoá sống trả 404, một khoá chết: model %s mã %d, muốn hỏng mang mã 401 của khoá chết", st, mã)
		}
		// Khoá chết có khi là khoá duy nhất mở được model, nên nó sống lại là model phải
		// chạy lại theo nhịp của khoá, không chờ trọn một ngày.
		n.đặt(map[string]int{"k1": 404, "k2": 404, "k3": 404, "k4": 404})
		h.lùiMốc(2 * time.Hour)
		quét()
		if st, _ := h.môHình(model); st != extraprov.StateOK {
			t.Errorf("khoá sống lại hai giờ trước mà model vẫn %s", st)
		}
	}
	t.Run("embeddings", func(t *testing.T) {
		h := newEmbedHarness(t)
		h.attachCredit(1_000_000_000)
		h.svc.Secret = h.app.Secret
		n, địaChỉ := dựngNhàNhiềuKhoá(t, vectorTốt, nil)
		p, err := h.svc.SaveProvider(embed.ProviderInput{Name: "N", Dialect: embed.DialectOpenAI, BaseURL: địaChỉ + "/v1",
			Keys: bộKhoá(5), Models: []catalog.ConfigModel{{Name: "bge-m3"}}})
		if err != nil {
			t.Fatal(err)
		}
		h.svc.SyncNow(context.Background())
		kiểm(t, h.harness, n, "bge-m3", func() int {
			rec, _ := h.post(`{"model":"bge-m3","input":"a"}`)
			return rec.Code
		}, func() { _ = h.svc.Reprobe(p.ID, "bge-m3") }, func() { h.svc.SyncNow(context.Background()) })
	})
	t.Run("rerank", func(t *testing.T) {
		h, svc := newRerankTestHarness(t)
		h.attachCredit(1_000_000_000)
		n, địaChỉ := dựngNhàNhiềuKhoá(t, rerankTốt, nil)
		p, err := svc.SaveProvider(rerank.ProviderInput{Name: "N", Dialect: rerank.DialectCohere, BaseURL: địaChỉ,
			Keys: bộKhoá(5), Models: []catalog.ConfigModel{{Name: "rr"}}})
		if err != nil {
			t.Fatal(err)
		}
		svc.SyncNow(context.Background())
		kiểm(t, h, n, "rr", func() int { return h.gọiRerank(svc, hỏiRerank).Code }, func() { _ = svc.Reprobe(p.ID, "rr") }, func() { svc.SyncNow(context.Background()) })
	})
}

// TestRequestHongKhongTatModelDangCho: model rerank còn chờ gọi thử nên plugin dò giao thức
// bằng chính request của khách. Nhà cung cấp chê request (400), các đường đoán sau trả 404:
// khách phải nhận đúng câu 400, và model vẫn phục vụ request sau.
func TestRequestHongKhongTatModelDangCho(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	bận := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			TopN int `json:"top_n"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch {
		case r.URL.Path != "/v1/rerank":
			w.WriteHeader(404)
		case bận:
			w.WriteHeader(429)
		case in.TopN > 5:
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"message":"top_n is too large"}`))
		default:
			_, _ = w.Write([]byte(rerankTốt))
		}
	}))
	defer srv.Close()
	if _, err := svc.SaveProvider(rerank.ProviderInput{Name: "N", Dialect: rerank.DialectOpenAI, BaseURL: srv.URL, APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "rr"}}}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())
	if st, _ := h.môHình("rr"); st != rerank.StatePending {
		t.Fatalf("tiền đề sai: %s", st)
	}
	bận = false
	rec := h.gọiRerank(svc, `{"model":"rr","query":"q","documents":["a"],"top_n":9}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "top_n is too large") {
		t.Errorf("khách nhận %d %s, muốn câu 400 của nhà cung cấp", rec.Code, rec.Body)
	}
	if st, mã := h.môHình("rr"); st != rerank.StatePending {
		t.Errorf("request hỏng của một khách đưa model về %s (HTTP %d)", st, mã)
	}
	if rec := h.gọiRerank(svc, hỏiRerank); rec.Code != 200 {
		t.Errorf("request đúng ngay sau đó trả %d %s", rec.Code, rec.Body)
	}
}

// TestModelDaHongTuSongLai: model bị ghi hỏng 404 từ trước được gọi thử lại mỗi ngày một lần,
// không sớm hơn.
func TestModelDaHongTuSongLai(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	n, địaChỉ := dựngNhàNhiềuKhoá(t, rerankTốt, map[string]int{"k0": 404})
	if _, err := svc.SaveProvider(rerank.ProviderInput{Name: "N", Dialect: rerank.DialectCohere, BaseURL: địaChỉ, Keys: bộKhoá(1),
		Models: []catalog.ConfigModel{{Name: "rr"}}}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())
	if st, _ := h.môHình("rr"); st != rerank.StateFailed {
		t.Fatalf("tiền đề sai: %s", st)
	}
	n.đặt(nil)
	for _, ca := range []struct {
		tuổi time.Duration
		muốn string
	}{{2 * time.Hour, rerank.StateFailed}, {25 * time.Hour, rerank.StateOK}} {
		h.lùiMốc(ca.tuổi)
		svc.SyncNow(context.Background())
		if st, _ := h.môHình("rr"); st != ca.muốn {
			t.Errorf("hỏng từ %s trước: %s, muốn %s", ca.tuổi, st, ca.muốn)
		}
	}
}

// TestDuongDoanCuaDecisionKhongChoKhoaNghi: nguồn chưa dò xong đường. Đường thật chê request của
// khách (400), các đường đoán sau trả 401. Khoá đã được nhận nên không được nghỉ.
func TestDuongDoanCuaDecisionKhongChoKhoaNghi(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		switch {
		case c.Path != "/inference/systemone/v1/systemone":
			return 401, `{"error":{"message":"unauthorized"}}`
		case strings.Contains(string(c.Raw), "hỏng"):
			return 400, `{"error":{"message":"state is not valid"}}`
		}
		return 200, jevTrảLời(c)
	}
	if _, err := h.svc.SaveSource(systemone.SourceInput{Name: "N", BaseURL: h.base, APIKey: "k", Models: []catalog.ConfigModel{{Name: "jev-1"}}}); err != nil {
		t.Fatal(err)
	}
	for _, ca := range []struct {
		state string
		mã    int
	}{{"hỏng", 400}, {"bình thường", 200}} {
		req := httptest.NewRequest(http.MethodPost, "/v1/systemone",
			strings.NewReader(`{"model":"jev-1","state":"`+ca.state+`","questions":{"urgent":{"type":"noul","instructions":"?"}}}`))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		h.svc.ServeHTTP(rec, req)
		if rec.Code != ca.mã {
			t.Errorf("state %q trả %d %s, muốn %d", ca.state, rec.Code, rec.Body, ca.mã)
		}
	}
}

// TestSetupTroToiThuCuaNguoiKhacKhongChoKhoaLiveNghi: khách mở phiên Live bằng một bộ nhớ đệm
// không thuộc khoá của plugin. Google đóng phiên ấy, và phiên thường ngay sau vẫn mở được.
func TestSetupTroToiThuCuaNguoiKhacKhongChoKhoaLiveNghi(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)
	h.giáLive()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_, setup, _ := c.Read(r.Context())
		if strings.Contains(string(setup), "cachedContent") {
			_ = c.Close(websocket.StatusPolicyViolation, "CachedContent not found (or permission denied)")
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"setupComplete":{}}`))
		_, _, _ = c.Read(r.Context())
	}))
	defer srv.Close()
	_, địaChỉ := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "k", base: srv.URL}))
	địaChỉ += "?key=" + h.plaintext
	lạ := nối(t, địaChỉ)
	gửi(t, lạ, `{"setup":{"model":"models/gemini-3.8-live","cachedContent":"cachedContents/cua-nguoi-khac"}}`)
	if err := đọcTới(t, lạ, "setupComplete"); err == nil {
		t.Fatal("tiền đề sai: phiên lạ mở được")
	}
	thường := nối(t, địaChỉ)
	gửi(t, thường, setupLive)
	if err := đọcTới(t, thường, "setupComplete"); err != nil {
		t.Errorf("phiên thường sau đó không mở được: %v", err)
	}
}

// TestSetupLamDutKetNoiKhongChoKhoaLiveNghi: setup của một khách làm nhà cung cấp cắt kết
// nối, lúc còn đang gửi (khung quá cỡ) hay ngay sau khi gửi xong. Lần lượt khoá nào nhận
// setup ấy cũng bị cắt, nên cho khoá nghỉ là một khách làm mọi khách mất Gemini Live.
func TestSetupLamDutKetNoiKhongChoKhoaLiveNghi(t *testing.T) {
	for tên, chữ := range map[string]string{
		"khung quá cỡ":    strings.Repeat("a", 3<<20),
		"cắt sau khi gửi": "cắt ngay",
	} {
		t.Run(tên, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(1_000_000_000)
			h.giáLive()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = c.CloseNow() }()
				c.SetReadLimit(64 << 10)
				if _, setup, err := c.Read(r.Context()); err != nil || strings.Contains(string(setup), chữ) {
					return
				}
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"setupComplete":{}}`))
				_, _, _ = c.Read(r.Context())
			}))
			defer srv.Close()
			var khối []liveKhối
			for _, key := range []string{"k1", "k2", "k3"} {
				khối = append(khối, liveKhối{key: key, base: srv.URL})
			}
			_, địaChỉ := cổngLive(t, h, viếtConfigLive(t, khối...))
			địaChỉ += "?key=" + h.plaintext
			lạ := nối(t, địaChỉ)
			gửi(t, lạ, `{"setup":{"model":"models/gemini-3.8-live","systemInstruction":{"parts":[{"text":"`+chữ+`"}]}}}`)
			if err := đọcTới(t, lạ, "setupComplete"); err == nil {
				t.Fatal("tiền đề sai: phiên lạ mở được")
			}
			thường := nối(t, địaChỉ)
			gửi(t, thường, setupLive)
			if err := đọcTới(t, thường, "setupComplete"); err != nil {
				t.Errorf("phiên thường sau đó không mở được: %v", err)
			}
		})
	}
}
