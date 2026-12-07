package extraprov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

const cfAcct = "0123456789abcdef0123456789abcdef"

// toServer chuyển mọi yêu cầu sang máy chủ giả, giữ nguyên đường dẫn và
// truy vấn: mã thật vẫn dựng địa chỉ api.cloudflare.com như trên prod.
type toServer struct{ base *url.URL }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = t.base.Scheme, t.base.Host
	return http.DefaultTransport.RoundTrip(r)
}

// cloudflareSearch dựng GET /client/v4/accounts/{id}/ai/models/search theo đúng
// khuôn wrangler đọc (cloudflare/workers-sdk packages/wrangler/src/ai): phong bì
// {success, result}, mỗi mục {id: UUID, name, task{name}}, 50 mục một trang.
func cloudflareSearch(t *testing.T, models []map[string]any, seen *[]string, mu *sync.Mutex, ignoreTask bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*seen = append(*seen, r.URL.RequestURI()+" auth="+r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path != "/client/v4/accounts/"+cfAcct+"/ai/models/search" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10404,"message":"No route for that URI"}],"result":null}`))
			return
		}
		var list []map[string]any
		for _, m := range models {
			if task := r.URL.Query().Get("task"); task != "" && !ignoreTask {
				if tk, _ := m["task"].(map[string]any); tk == nil || tk["name"] != task {
					continue
				}
			}
			list = append(list, m)
		}
		var page, per int
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		fmt.Sscan(r.URL.Query().Get("per_page"), &per)
		lo, hi := (page-1)*per, page*per
		if lo > len(list) {
			lo = len(list)
		}
		if hi > len(list) {
			hi = len(list)
		}
		body, _ := json.Marshal(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": list[lo:hi]})
		_, _ = w.Write(body)
	}))
}

func cfModel(name, task string) map[string]any {
	m := map[string]any{"id": "uuid-" + name, "name": name, "source": 1, "tags": []string{}}
	if task != "" {
		m["task"] = map[string]any{"id": "t", "name": task, "description": ""}
	} else {
		m["task"] = nil
	}
	return m
}

func TestDanhSachCloudflareTheoDungDuongCuaWrangler(t *testing.T) {
	var models []map[string]any
	for i := 0; i < 55; i++ {
		models = append(models, cfModel(fmt.Sprintf("@cf/meta/llama-%02d", i), "Text Generation"))
	}
	models = append(models,
		cfModel("@cf/baai/bge-m3", "Text Embeddings"),
		cfModel("@cf/qwen/qwen3-embedding-0.6b", "Text Embeddings"),
		cfModel("@cf/cloudflare/clef", ""),
		cfModel("@cf/cloudflare/clef-flash", ""),
	)
	var mu sync.Mutex
	var seen []string
	srv := cloudflareSearch(t, models, &seen, &mu, false)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cli := func(string) *http.Client { return &http.Client{Transport: toServer{u}} }
	db, _ := openTestDB(t)
	ids := func(kind, base string) ([]string, FetchModelsResult) {
		res, err := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, cli, FetchModelsRequest{
			Kind: kind, BaseURL: base, APIKey: "cf-token-1"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range res.Models {
			out = append(out, m.ID)
		}
		return out, res
	}
	root := "https://api.cloudflare.com/client/v4/accounts/" + cfAcct + "/ai"
	got, res := ids(KindEmbed, root+"/v1")
	if !reflect.DeepEqual(got, []string{"@cf/baai/bge-m3", "@cf/qwen/qwen3-embedding-0.6b"}) || res.Source != "endpoint" {
		t.Fatalf("Embeddings Cloudflare: %v %+v", got, res)
	}
	if len(seen) != 1 || !strings.Contains(seen[0], "task=Text+Embeddings") || !strings.Contains(seen[0], "auth=Bearer cf-token-1") {
		t.Fatalf("phải hỏi models/search lọc task, bằng Bearer: %v", seen)
	}
	seen = nil
	got, _ = ids(KindSystemOne, root)
	if !reflect.DeepEqual(got, []string{"@cf/cloudflare/clef", "@cf/cloudflare/clef-flash"}) {
		t.Fatalf("Decision Cloudflare: %v", got)
	}
	if len(seen) != 2 || !strings.Contains(seen[1], "page=2") || !strings.Contains(seen[0], "per_page=50") {
		t.Fatalf("phải lật trang như wrangler (59 mục: trang 1 đủ 50, trang 2 còn 9): %v", seen)
	}
	// Danh sách không có model quyết định nào: rơi về danh sách có sẵn, nói rõ.
	srv2 := cloudflareSearch(t, models[:3], &seen, &mu, false)
	defer srv2.Close()
	u2, _ := url.Parse(srv2.URL)
	res2, _ := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, func(string) *http.Client {
		return &http.Client{Transport: toServer{u2}}
	}, FetchModelsRequest{Kind: KindSystemOne, BaseURL: root, APIKey: "cf-token-1"})
	if res2.Source != "builtin" || len(res2.Models) != 4 || res2.Models[0].ID != "@cf/cloudflare/clef" {
		t.Fatalf("không liệt kê được thì dùng danh sách có sẵn: %+v", res2)
	}
	// Cloudflare bỏ qua tham số task (chuỗi task không được tài liệu chốt):
	// MKP vẫn phải tự giữ đúng model embeddings.
	srv3 := cloudflareSearch(t, models, &seen, &mu, true)
	defer srv3.Close()
	u3, _ := url.Parse(srv3.URL)
	res3, _ := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, func(string) *http.Client {
		return &http.Client{Transport: toServer{u3}}
	}, FetchModelsRequest{Kind: KindEmbed, BaseURL: root + "/v1", APIKey: "cf-token-1"})
	if len(res3.Models) != 2 || res3.Models[0].ID != "@cf/baai/bge-m3" {
		t.Fatalf("Cloudflare không lọc task thì MKP phải tự lọc: %+v", res3)
	}
}

func TestLuuNguonCloudflarePhaiCoAccountID(t *testing.T) {
	db, sec := openTestDB(t)
	models := []catalog.ConfigModel{{Name: "@cf/cloudflare/clef"}}
	save := func(kind, base string) error {
		_, err := SaveSource(db, sec, kind, SourceInput{Name: "cf", BaseURL: base, APIKey: "cf-token-1", Models: models}, SaveOptions{})
		return err
	}
	for _, bad := range []string{
		"https://api.cloudflare.com/client/v4/accounts/{account_id}/ai",
		"https://api.cloudflare.com/client/v4/accounts//ai",
		"https://api.cloudflare.com/client/v4/accounts/" + cfAcct,
	} {
		if err := save(KindSystemOne, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: phải từ chối, nhận %v", bad, err)
		}
	}
	if err := save(KindEmbed, "https://api.cloudflare.com/client/v4/accounts/"+cfAcct+"/ai"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Embeddings Cloudflare phải dùng gốc /ai/v1, nhận %v", err)
	}
	if err := save(KindSystemOne, "https://api.cloudflare.com/client/v4/accounts/"+cfAcct+"/ai"); err != nil {
		t.Errorf("Decision với Account ID hợp lệ phải lưu được: %v", err)
	}
	if err := save(KindEmbed, "https://api.cloudflare.com/client/v4/accounts/"+cfAcct+"/ai/v1"); err != nil {
		t.Errorf("Embeddings với Account ID hợp lệ phải lưu được: %v", err)
	}
}

func TestLocDanhSachJinaVaOpenAI(t *testing.T) {
	jina := []FetchedModel{{ID: "jina-ai/jina-reranker-v3"}, {ID: "jina-ai/jina-colbert-v2"}, {ID: "jina-ai/jina-embeddings-v4"},
		{ID: "jina-ai/jina-clip-v2"}, {ID: "jina-ai/ReaderLM-v2"}, {ID: "jina-ai/jina-ocr-v1"}}
	ids := func(in []FetchedModel) []string {
		var out []string
		for _, m := range in {
			out = append(out, m.ID)
		}
		return out
	}
	if got := ids(filterForProfile(ProfileJina, KindRerank, append([]FetchedModel(nil), jina...))); !reflect.DeepEqual(got, []string{"jina-reranker-v3", "jina-colbert-v2"}) {
		t.Errorf("Jina rerank: %v", got)
	}
	if got := ids(filterForProfile(ProfileJina, KindEmbed, append([]FetchedModel(nil), jina...))); !reflect.DeepEqual(got, []string{"jina-embeddings-v4", "jina-clip-v2"}) {
		t.Errorf("Jina embeddings: %v", got)
	}
	oa := []FetchedModel{{ID: "gpt-6"}, {ID: "gpt-6-luna"}, {ID: "text-embedding-3-small"}, {ID: "dall-e-3"}}
	if got := ids(filterForProfile(ProfileOpenAI, KindEmbed, append([]FetchedModel(nil), oa...))); !reflect.DeepEqual(got, []string{"text-embedding-3-small"}) {
		t.Errorf("OpenAI embeddings: %v", got)
	}
	if got := ids(filterForProfile(ProfileOpenAI, KindSystemOne, append([]FetchedModel(nil), oa...))); !reflect.DeepEqual(got, []string{"gpt-6-luna"}) {
		t.Errorf("OpenAI decisions: %v", got)
	}
}

func TestNhaKhongCoDuongLietKeKhongGuiYeuCau(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cli := func(string) *http.Client { return &http.Client{Transport: toServer{u}} }
	db, _ := openTestDB(t)
	sd, _ := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, cli, FetchModelsRequest{
		Kind: KindSystemOne, BaseURL: "https://api.scaledown.ai", APIKey: "sd-key"})
	if hits != 0 || sd.Source != "builtin" || len(sd.Models) != 2 || sd.Models[0].ID != "classify" {
		t.Errorf("ScaleDown: hits=%d %+v", hits, sd)
	}
	if p, _ := ProfileByID(ProfileFoundry); !p.NoList || p.ListNote == "" {
		t.Errorf("Foundry phải ghi rõ không có danh sách: %+v", p)
	}
	for _, kind := range []string{KindEmbed, KindRerank} {
		for _, p := range ProfilesFor(kind) {
			if p.ID == ProfileXAI || p.ID == ProfileAnthropic {
				t.Errorf("%s: %s chưa kiểm được thì không hiện trong ô chọn", kind, p.ID)
			}
		}
	}
	for _, p := range ProfilesFor(KindRerank) {
		if p.ID == ProfileCloudflare {
			t.Error("Rerank của Cloudflare chưa có khuôn trong MKP thì không hiện")
		}
	}
}

// Khoá hay Account ID sai: Cloudflare trả 400 "Authentication failed" (đo
// 2026-12-07 bằng token giả). Trang phải nói thẳng nhà cung cấp từ chối khoá,
// không chỉ "HTTP 400", và nói danh sách có sẵn chưa được xác nhận.
func TestCloudflareTuChoiKhoaNoiRoLyDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9106,"message":"Authentication failed (status: 400)"}],"messages":[],"result":null}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	db, _ := openTestDB(t)
	res, _ := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, func(string) *http.Client {
		return &http.Client{Transport: toServer{u}}
	}, FetchModelsRequest{Kind: KindSystemOne, BaseURL: "https://api.cloudflare.com/client/v4/accounts/" + cfAcct + "/ai", APIKey: "sai"})
	for _, want := range []string{"từ chối khoá", "Authentication failed", "Account ID", "chưa được nhà cung cấp xác nhận"} {
		if !strings.Contains(res.Detail, want) {
			t.Errorf("thiếu %q trong %q", want, res.Detail)
		}
	}
}
