package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// TestRerankE2EMoiTokenCloudflareGoiTaiKhoanCuaNo: một nguồn Rerank khuôn
// cloudflare chứa token của hai tài khoản. Token A bị giới hạn lượt (429) nên
// lượt chuyển sang token B; không lượt nào được gửi token của tài khoản này vào
// tài khoản kia (Account ID đi theo token, không theo nguồn).
func TestRerankE2EMoiTokenCloudflareGoiTaiKhoanCuaNo(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('@cf/baai/bge-reranker-base', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	const acctA, acctB = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	owner := map[string]string{"tok-a": acctA, "tok-b": acctB}
	var mu sync.Mutex
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		hits = append(hits, tok+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path != "/client/v4/accounts/"+owner[tok]+"/ai/run/@cf/baai/bge-reranker-base" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
			return
		}
		if tok == "tok-a" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":3040,"message":"Capacity temporarily exceeded"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":{"response":[{"id":1,"score":0.9},{"id":0,"score":0.2}]},"success":true,"errors":[]}`))
	}))
	defer srv.Close()
	root := func(acct string) string { return srv.URL + "/client/v4/accounts/" + acct + "/ai" }
	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "Cloudflare", Dialect: rerank.DialectCloudflare, BaseURL: extraprov.CloudflareAccountTemplate,
		Models: []catalog.ConfigModel{{Name: "@cf/baai/bge-reranker-base"}},
		Keys:   []extraprov.KeyInput{{APIKey: "tok-a", BaseURL: root(acctA)}, {APIKey: "tok-b", BaseURL: root(acctB)}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())
	mu.Lock()
	hits = nil
	mu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"@cf/baai/bge-reranker-base","query":"q","documents":["a","b"]}`))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	mu.Lock()
	defer mu.Unlock()
	if rec.Code != 200 {
		t.Fatalf("/v1/rerank mã %d: %s; lượt tới nhà giả %v", rec.Code, rec.Body.String(), hits)
	}
	sawA, sawB := false, false
	for _, hit := range hits {
		tok, path, _ := strings.Cut(hit, " ")
		if !strings.Contains(path, "/accounts/"+owner[tok]+"/") {
			t.Errorf("token %s gửi vào tài khoản khác: %s", tok, path)
		}
		sawA = sawA || tok == "tok-a"
		sawB = sawB || tok == "tok-b"
	}
	if !sawA || !sawB {
		t.Errorf("phải thử token A (429) rồi chuyển sang token B: %v", hits)
	}
}

// TestSystemOneE2EKhoaCoDiaChiRiengDungDuongDaDo: nguồn Decision mà mỗi khoá có
// địa chỉ riêng (tài nguyên Foundry, tài khoản Cloudflare). Khoá 1 dò ra đường
// gọi; khoá 2 dùng lại đường ấy ở GỐC CỦA NÓ, gọi thẳng không dò lại, và không
// khoá nào gọi vào địa chỉ của khoá kia.
func TestSystemOneE2EKhoaCoDiaChiRiengDungDuongDaDo(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	var mu sync.Mutex
	okK1 := 0
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		want := map[string]string{"k1": "/r1", "k2": "/r2"}[c.Key]
		if !strings.HasPrefix(c.Path, want+"/") {
			return 401, `{"error":{"message":"wrong resource"}}`
		}
		// Đường đúng là ứng viên thứ ba khi dò (/v1/decisions), nên dò lại tốn ba
		// lượt còn dùng lại đường đã dò chỉ một.
		if strings.TrimPrefix(c.Path, want) != "/v1/decisions" {
			return 404, `{"error":{"message":"not found"}}`
		}
		mu.Lock()
		defer mu.Unlock()
		if c.Key == "k1" {
			okK1++
			if okK1 > 1 {
				return 429, `{"error":{"message":"rate limited"}}`
			}
		}
		return 200, jevTrảLời(c)
	}
	srvBase := strings.TrimSuffix(h.base, "/inference/systemone")
	h.addSource(systemone.SourceInput{Name: "hai tai nguyen", BaseURL: srvBase + "/r1",
		Keys: []extraprov.KeyInput{
			{APIKey: "k1"},
			{APIKey: "k2", BaseURL: srvBase + "/r2"},
		}})

	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("lượt 1 mã %d: %s", rec.Code, rec.Body.String())
	}
	before := len(h.up.gọi())
	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("lượt 2 (khoá 1 bị 429, phải sang khoá 2) mã %d: %s; %+v", rec.Code, rec.Body.String(), h.up.gọi())
	}
	var k2 []string
	for _, c := range h.up.gọi()[before:] {
		if c.Key == "k2" {
			k2 = append(k2, c.Path)
		}
	}
	if len(k2) != 1 || k2[0] != "/r2/v1/decisions" {
		t.Fatalf("khoá 2 phải gọi thẳng đường đã dò ở gốc của nó, một lần: %v", k2)
	}
	for _, c := range h.up.gọi() {
		want := map[string]string{"k1": "/r1/", "k2": "/r2/"}[c.Key]
		if !strings.HasPrefix(c.Path, want) {
			t.Errorf("khoá %s gọi vào địa chỉ của khoá khác: %s", c.Key, c.Path)
		}
	}
}
