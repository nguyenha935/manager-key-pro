package extraprov

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// TestDanhSachRerankCloudflareChiLayReranker: Cloudflare xếp bge-reranker-base
// vào task "Text Classification" (trang model chính chủ, tra 2026-12-07), cùng
// task với model phân loại cảm xúc; danh sách Rerank chỉ được lấy reranker. Mượn
// khoá của nguồn Embeddings (gốc ".../ai/v1") vẫn hỏi đúng gốc ".../ai".
func TestDanhSachRerankCloudflareChiLayReranker(t *testing.T) {
	models := []map[string]any{
		cfModel("@cf/huggingface/distilbert-sst-2-int8", "Text Classification"),
		cfModel("@cf/baai/bge-reranker-base", "Text Classification"),
		cfModel("@cf/baai/bge-m3", "Text Embeddings"),
	}
	for _, ignoreTask := range []bool{false, true} {
		var mu sync.Mutex
		var seen []string
		srv := cloudflareSearch(t, models, &seen, &mu, ignoreTask)
		u, _ := url.Parse(srv.URL)
		cli := func(string) *http.Client { return &http.Client{Transport: toServer{u}} }
		db, _ := openTestDB(t)
		res, err := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, cli, FetchModelsRequest{
			Kind: KindRerank, BaseURL: "https://api.cloudflare.com/client/v4/accounts/" + cfAcct + "/ai/v1", APIKey: "cf-token-1"})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range res.Models {
			got = append(got, m.ID)
		}
		if !reflect.DeepEqual(got, []string{"@cf/baai/bge-reranker-base"}) || res.Source != "endpoint" {
			t.Errorf("ignoreTask=%v: Rerank Cloudflare = %v %+v", ignoreTask, got, res)
		}
		if len(seen) == 0 || !strings.Contains(seen[0], "/ai/models/search?") || !strings.Contains(seen[0], "task=Text+Classification") {
			t.Errorf("ignoreTask=%v: phải hỏi models/search lọc task Text Classification: %v", ignoreTask, seen)
		}
	}
}
