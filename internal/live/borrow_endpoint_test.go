package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestLayDanhSachLiveMuonKhoaHoiDungNha: khoá Gemini nằm sau một địa chỉ khác
// Google (cổng trung gian) thì danh sách model Live phải hỏi đúng địa chỉ ấy,
// không tự đổi về Google khi Base URL của form để trống.
func TestLayDanhSachLiveMuonKhoaHoiDungNha(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-4-live","supportedGenerationMethods":["bidiGenerateContent"]}]}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("gemini-api-key:\n  - api-key: \"AIzaLIVE0001\"\n    base-url: \""+srv.URL+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, nil, func() string { return cfg })
	res, err := s.FetchModels(context.Background(), extraprov.FetchModelsRequest{BorrowRefs: []string{"gemini"}})
	if err != nil || hits == 0 || len(res.Models) != 1 || res.Models[0].ID != "gemini-4-live" {
		t.Fatalf("phải hỏi địa chỉ của khoá mượn: hits=%d %+v %v", hits, res, err)
	}
}
