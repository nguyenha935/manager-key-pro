package systemone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDecisionMuonKhoaGeminiGoiDungNhaDungKieu dựng lại đúng lỗi đo ngày
// 2026-12-07: nguồn Decision mượn khoá Gemini, để trống Base URL. Bản cũ lưu
// địa chỉ TypeSafe và gửi khoá Google lên đó bằng Authorization: Bearer. Khoá
// mượn phải đi tới địa chỉ của chính nó, chỉ bằng x-goog-api-key.
func TestDecisionMuonKhoaGeminiGoiDungNhaDungKieu(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	gemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" bearer="+r.Header.Get("Authorization")+" goog="+r.Header.Get("x-goog-api-key"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/models":
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-decision-1","supportedGenerationMethods":["createDecision"]}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/decisions":
			_, _ = w.Write([]byte(`{"answers":{"a":{"type":"noul","noul":0.9}},"usage":{"total_input_tokens":5,"total_output_tokens":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gemini.Close()

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("gemini-api-key:\n  - api-key: \"AIzaTESTKEY0001\"\n    base-url: \""+gemini.URL+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, nil, func() string { return cfg })
	if s.Secret, err = crypto.ParseSecret(strings.Repeat("cd", 32)); err != nil {
		t.Fatal(err)
	}

	saved, err := s.SaveSource(SourceInput{Name: "Gemini Decision", BorrowRefs: []string{"gemini"},
		Models: []catalog.ConfigModel{{Name: "gemini-decision-1"}}})
	if err != nil {
		t.Fatalf("lưu nguồn mượn khoá Gemini, để trống Base URL: %v", err)
	}
	if saved.BaseURL == DefaultBaseURL {
		t.Fatalf("nguồn mượn khoá Gemini bị lặng lẽ ghi địa chỉ TypeSafe")
	}
	src, err := extraprov.GetSource(db, extraprov.KindSystemOne, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := s.hostCredentials()
	ups, why := s.upstreamsOfSource(src, host, nil)
	if why != "" || len(ups) != 1 {
		t.Fatalf("upstreamsOfSource: %q %d", why, len(ups))
	}
	if ups[0].Base != gemini.URL || ups[0].Auth != AuthGoogle {
		t.Fatalf("khoá mượn phải gọi %s bằng x-goog-api-key, nhận %s / %q", gemini.URL, ups[0].Base, ups[0].Auth)
	}

	req, err := parseRequest([]byte(`{"model":"gemini-decision-1","state":"x","questions":{"a":{"type":"noul","instructions":"?","criteria":{"true":"có","false":"không"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if res := s.call(context.Background(), ups[0], "gemini-decision-1", req); !res.answered {
		t.Fatalf("gọi thật qua khoá mượn không có câu trả lời: %+v", res)
	}
	// Trang hiện đúng đường các lượt gọi đang dùng, dù nguồn để trống Base URL.
	shown, err := s.Sources()
	if err != nil || len(shown) != 1 {
		t.Fatalf("đọc nguồn: %+v %v", shown, err)
	}
	again, err := s.SaveSource(SourceInput{ID: saved.ID, Name: saved.Name, BorrowRefs: []string{"gemini"}, Models: saved.Models})
	if err != nil {
		t.Fatal(err)
	}
	for where, rt := range map[string]Route{"danh sách nguồn": shown[0].Route, "nguồn vừa lưu": again.Route} {
		if rt.CallURL != gemini.URL+"/v1beta/decisions" || rt.CallState != RouteOK {
			t.Errorf("%s: đường hiện ra %+v, muốn đường vừa gọi được", where, rt)
		}
	}
	list, err := s.FetchModels(context.Background(), extraprov.FetchModelsRequest{BorrowRefs: []string{"gemini"}})
	if err != nil || len(list.Models) != 1 || list.Models[0].ID != "gemini-decision-1" {
		t.Fatalf("lấy danh sách theo khoá mượn: %+v %v", list, err)
	}
	if len(seen) == 0 {
		t.Fatal("không yêu cầu nào tới được nhà của khoá mượn")
	}
	for _, line := range seen {
		if strings.Contains(line, "bearer=Bearer") || !strings.Contains(line, "goog=AIzaTESTKEY0001") {
			t.Errorf("khoá Gemini mượn phải gửi bằng x-goog-api-key, không bao giờ Bearer: %s", line)
		}
	}
}

// TestDecisionKhongMuonKhoaVanMacDinhTypeSafe giữ hành vi cũ: nguồn dùng khoá
// riêng, để trống địa chỉ thì vẫn là TypeSafe.
func TestDecisionKhongMuonKhoaVanMacDinhTypeSafe(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, nil, func() string { return "" })
	if s.Secret, err = crypto.ParseSecret(strings.Repeat("cd", 32)); err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveSource(SourceInput{Name: "Jev", APIKey: "sk-typesafe-0001",
		Models: []catalog.ConfigModel{{Name: "jev"}}})
	if err != nil || saved.BaseURL != DefaultBaseURL {
		t.Fatalf("nguồn khoá riêng để trống địa chỉ phải là TypeSafe: %q %v", saved.BaseURL, err)
	}
}
