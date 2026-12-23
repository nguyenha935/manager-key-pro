package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const cfAcctThu = "0123456789abcdef0123456789abcdef"

// TestRerankE2ECloudflareWorkersAI: nguồn Rerank khuôn cloudflare gọi
// POST {gốc}/run/{model} với {query, contexts:[{text}], top_k} và đọc
// {result:{response:[{id, score}]}} theo schema chính chủ của
// @cf/baai/bge-reranker-base. Workers AI không khai token nên lượt chốt theo
// ước lượng. Gốc của nguồn là gốc Embeddings ".../ai/v1" vẫn phải gọi ".../ai/run".
func TestRerankE2ECloudflareWorkersAI(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('@cf/baai/bge-reranker-base', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	var gotBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/client/v4/accounts/"+cfAcctThu+"/ai/run/@cf/baai/bge-reranker-base" ||
			r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":7000,"message":"No route for that URI"}]}`))
			return
		}
		hits.Add(1)
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotBody.Store(in)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"result":{"response":[{"id":0,"score":0.12},{"id":1,"score":0.93}]},"success":true,"errors":[],"messages":[]}`))
	}))
	defer srv.Close()

	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "Cloudflare", Dialect: rerank.DialectCloudflare,
		BaseURL: srv.URL + "/client/v4/accounts/" + cfAcctThu + "/ai/v1",
		APIKey:  "cf-token", Models: []catalog.ConfigModel{{Name: "@cf/baai/bge-reranker-base"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())

	req := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"@cf/baai/bge-reranker-base","query":"mèo","documents":["chó","mèo đen"],"top_n":1,"return_documents":true}`))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("/v1/rerank mã %d: %s (lượt tới nhà giả: %d)", rec.Code, rec.Body.String(), hits.Load())
	}
	var out struct {
		Results []struct {
			Index    int     `json:"index"`
			Score    float64 `json:"relevance_score"`
			Document struct {
				Text string `json:"text"`
			} `json:"document"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Results) != 1 ||
		out.Results[0].Index != 1 || out.Results[0].Score != 0.93 || out.Results[0].Document.Text != "mèo đen" {
		t.Fatalf("kết quả phải là tài liệu 1 điểm 0.93 (đã xếp, cắt top_n): %s", rec.Body.String())
	}
	in, _ := gotBody.Load().(map[string]any)
	ctxs, _ := in["contexts"].([]any)
	first, _ := ctxs[0].(map[string]any)
	if in["query"] != "mèo" || len(ctxs) != 2 || first["text"] != "chó" || in["top_k"] != float64(1) {
		t.Fatalf("thân gửi Workers AI sai: %v", in)
	}
	if _, ok := in["model"]; ok {
		t.Errorf("Workers AI đặt model trên đường dẫn, thân không mang model: %v", in)
	}
	var src string
	var cost int64
	_ = h.db.SQL().QueryRow(`SELECT token_source, cost_micro FROM settlements ORDER BY settled_at DESC, rowid DESC LIMIT 1`).Scan(&src, &cost)
	if src != "estimated" || cost <= 0 {
		t.Fatalf("Workers AI không khai token: source=%q cost=%d, muốn estimated và >0", src, cost)
	}
}
