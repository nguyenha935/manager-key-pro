package systemone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDanhSachGoKhoaTayDocDungKhuonGemini: đường gõ khoá tay của Decision đọc
// {"models":[{"name"}]} của Gemini thành khuôn TypeSafe (mọi model là model
// quyết định) và chỉ đọc trang đầu. Máy chủ giả trả khuôn Gemini ở /models
// (đường có sẵn cho mọi địa chỉ); thứ tự đường của địa chỉ Google kiểm riêng.
func TestDanhSachGoKhoaTayDocDungKhuonGemini(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("pageToken") == "T2" {
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-decision-1","supportedGenerationMethods":["createDecision"]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-3-flash","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"T2"}`))
	}))
	defer srv.Close()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, nil, func() string { return "" })
	out, err := s.ListModels(context.Background(), ListInput{BaseURL: srv.URL, APIKey: "AIzaTYPED0001"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range out.Models {
		ids = append(ids, m.ID)
	}
	if !reflect.DeepEqual(ids, []string{"gemini-decision-1"}) || out.Kind != ListMarked {
		t.Fatalf("Gemini: kind=%s ids=%v error=%q", out.Kind, ids, out.Error)
	}
	if got := listCandidates("https://generativelanguage.googleapis.com"); !strings.HasPrefix(got[0], "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1000") {
		t.Errorf("địa chỉ Google phải hỏi /v1beta/models trước: %v", got)
	}
}
