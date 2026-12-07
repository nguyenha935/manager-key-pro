package extraprov

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// geminiTwoPages dựng danh sách Gemini hai trang như Google thật (đo
// 2026-12-07: 50 + 17 model, model Live, gemini-embedding-2 và
// gemini-decision-1 nằm ở trang 2). Trang 2 chỉ trả khi được hỏi đúng token.
func geminiTwoPages(t *testing.T, seen *[]string, mu *sync.Mutex) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*seen = append(*seen, r.URL.RequestURI()+" goog="+r.Header.Get("x-goog-api-key")+" bearer="+r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path != "/v1beta/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("pageToken") == "T2" {
			_, _ = w.Write([]byte(`{"models":[
				{"name":"models/gemini-embedding-2","supportedGenerationMethods":["embedContent","countTokens"]},
				{"name":"models/gemini-4-live","supportedGenerationMethods":["bidiGenerateContent"]},
				{"name":"models/gemini-decision-1","supportedGenerationMethods":["createDecision"]},
				{"name":"models/genie-4","displayName":"Genie 4"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"name":"models/gemini-3-flash","supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-embedding-001","supportedGenerationMethods":["embedContent"]}],
			"nextPageToken":"T2"}`))
	}))
}

func TestDanhSachGeminiDocHetTrangVaLocTheoLoai(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := geminiTwoPages(t, &seen, &mu)
	defer srv.Close()
	db, sec := openTestDB(t)
	host := catalog.HostCredentials{Credentials: []catalog.ConfigCredential{
		{ID: "gemini:apikey:g1", Provider: "gemini", Kind: "gemini:apikey", BaseURL: srv.URL, APIKey: "AIzaPAGES0001"},
	}}
	ids := func(kind string) []string {
		res, err := FetchModels(context.Background(), db, sec, host, nil, FetchModelsRequest{Kind: kind, BorrowRefs: []string{"gemini"}})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range res.Models {
			out = append(out, m.ID)
		}
		return out
	}
	cases := map[string][]string{
		KindSystemOne: {"gemini-decision-1"},
		KindLive:      {"gemini-4-live"},
		KindEmbed:     {"gemini-embedding-001", "gemini-embedding-2"},
	}
	for kind, want := range cases {
		if got := ids(kind); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, muốn %v", kind, got, want)
		}
	}
	if len(seen) == 0 || !strings.Contains(seen[0], "pageSize=1000") {
		t.Errorf("phải hỏi cỡ trang lớn nhất: %v", seen)
	}
	for _, line := range seen {
		if !strings.Contains(line, "goog=AIzaPAGES0001") || strings.Contains(line, "bearer=Bearer") {
			t.Errorf("danh sách Gemini phải hỏi bằng x-goog-api-key: %s", line)
		}
	}
}

func TestDanhSachCohereLocTheoEndpointVaDocHetTrang(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page_token") == "c2" {
			_, _ = w.Write([]byte(`{"models":[{"name":"rerank-v4.0-pro","endpoints":["rerank"]},{"name":"embed-v4.0","endpoints":["embed"]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"rerank-v3.5","endpoints":["rerank"]}],"next_page_token":"c2"}`))
	}))
	defer srv.Close()
	if u := listURLs(KindRerank, ProfileCohere, "https://api.cohere.com"); !reflect.DeepEqual(u, []string{"https://api.cohere.com/v1/models?endpoint=rerank&page_size=1000"}) {
		t.Fatalf("địa chỉ danh sách Cohere: %v", u)
	}
	models, err := fetchModelsFromEndpoint(context.Background(), srv.Client(), KindRerank, ProfileCohere, srv.URL, "co-key", AuthBearer, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	if !reflect.DeepEqual(ids, []string{"rerank-v3.5", "rerank-v4.0-pro"}) {
		t.Fatalf("Cohere rerank: %v (đã hỏi %v)", ids, got)
	}
	if len(got) != 2 || !strings.Contains(got[1], "page_token=c2") {
		t.Fatalf("phải đọc trang 2 bằng page_token: %v", got)
	}
}

func TestPhanTrangVaGopTrang(t *testing.T) {
	if u := NextPageURL("https://x/v1beta/models?pageSize=1000", []byte(`{"models":[],"nextPageToken":"a b"}`)); u != "https://x/v1beta/models?pageSize=1000&pageToken=a+b" {
		t.Errorf("trang sau Google: %s", u)
	}
	if u := NextPageURL("https://x/v1/models?page_size=1000", []byte(`{"models":[],"next_page_token":"c"}`)); u != "https://x/v1/models?page_size=1000&page_token=c" {
		t.Errorf("trang sau Cohere: %s", u)
	}
	if u := NextPageURL("https://x/models", []byte(`{"data":[]}`)); u != "" {
		t.Errorf("hết trang phải rỗng: %s", u)
	}
	merged := string(MergeModelPages([][]byte{[]byte(`{"models":[{"name":"a"}],"nextPageToken":"t"}`), []byte(`{"models":[{"name":"b"}]}`)}))
	if merged != `{"models":[{"name":"a"},{"name":"b"}]}` {
		t.Errorf("gộp trang: %s", merged)
	}
}

func TestGoiYBangGiaChoDecisionTheoNha(t *testing.T) {
	db, _ := openTestDB(t)
	for _, r := range [][2]string{{"gemini-decision-1", "decisions"}, {"typesafe/jev-latest", "evaluation"}, {"gpt-6-luna-decisions", "evaluation"}, {"gpt-6", "chat"}} {
		if _, err := db.SQL().Exec(`INSERT INTO model_modes (source, model, mode) VALUES ('litellm', ?, ?)`, r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(base string) []string {
		var out []string
		for _, h := range CatalogHint(db, KindSystemOne, "", base) {
			out = append(out, h.ID)
		}
		return out
	}
	if got := ids(GeminiBaseURL); !reflect.DeepEqual(got, []string{"gemini-decision-1"}) {
		t.Errorf("Gemini: %v", got)
	}
	if got := ids("https://api.typesafe.ai"); !reflect.DeepEqual(got, []string{"jev-latest"}) {
		t.Errorf("TypeSafe: %v", got)
	}
	if got := ids("https://chua-biet.example/v1"); len(got) != 3 {
		t.Errorf("nhà chưa biết phải gợi ý mọi model quyết định (3), nhận %v", got)
	}
}
