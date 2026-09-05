package portal

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The page and its API have to answer under ONE prefix, because one prefix is
// what a reverse proxy routes with a single rule. The first deploy behind a rule
// for ^/user showed what happens otherwise: /user served the page, and every
// call the page made — /auth/login, /me/keys, /v1/key/check — fell outside the
// prefix, reached the host's other backend, and came back 404. The page
// rendered and nothing inside it worked.

func mountDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mount.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mountServer(t *testing.T, path string) *Server {
	t.Helper()
	srv := New(mountDB(t), Config{Listen: "127.0.0.1:0", Path: path})
	srv.Start()
	t.Cleanup(srv.Stop)
	return srv
}

// hit drives the mux directly: what matters is which handler a path reaches, not
// that a socket accepted it.
func hit(t *testing.T, srv *Server, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestRoutesAnswerBareAndUnderMount(t *testing.T) {
	srv := mountServer(t, "/user")

	// 401 and 400 both mean the handler ran. 404 means the request never got
	// there, which is the failure this test exists for.
	cases := []struct {
		method, path string
		want         int
	}{
		{"GET", "/user", http.StatusOK},
		{"GET", "/", http.StatusOK},
		{"GET", "/me", http.StatusUnauthorized},
		{"GET", "/user/me", http.StatusUnauthorized},
		{"GET", "/me/keys", http.StatusUnauthorized},
		{"GET", "/user/me/keys", http.StatusUnauthorized},
		{"GET", "/me/keys/detail?id=x", http.StatusUnauthorized},
		{"GET", "/user/me/keys/detail?id=x", http.StatusUnauthorized},
		{"GET", "/v1/key/check?key=nope", http.StatusUnauthorized},
		{"GET", "/user/v1/key/check?key=nope", http.StatusUnauthorized},
		{"POST", "/auth/login", http.StatusBadRequest},
		{"POST", "/user/auth/login", http.StatusBadRequest},
		{"POST", "/me/keys/packages/priority", http.StatusUnauthorized},
		{"POST", "/user/me/keys/packages/priority", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		if got := hit(t, srv, tc.method, tc.path).Code; got != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, got, tc.want)
		}
	}
}

// A prefixed API path must answer with JSON, not with the page. "GET /" is a
// catch-all in net/http, so a prefixed route that was never registered renders
// the HTML at status 200 instead of failing — which reads as success to curl and
// dies in the browser at JSON.parse.
func TestPrefixedAPIReturnsJSONNotThePage(t *testing.T) {
	srv := mountServer(t, "/user")
	for _, path := range []string{"/user/me/keys", "/user/me/stats", "/user/v1/key/check?key=nope"} {
		rec := hit(t, srv, "GET", path)
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("GET %s content-type = %q, want application/json (the page swallowed the call)", path, ct)
		}
	}
}

// portal_path is a setting, so an operator who changes it gets a working page at
// the new prefix and nothing at the old one.
func TestMountPathIsConfigurable(t *testing.T) {
	srv := mountServer(t, "kh/")
	if got := srv.MountPath(); got != "/kh" {
		t.Fatalf("MountPath() = %q, want /kh", got)
	}
	for path, want := range map[string]int{
		"/kh":      http.StatusOK,
		"/kh/me":   http.StatusUnauthorized,
		"/user/me": http.StatusNotFound,
	} {
		if got := hit(t, srv, "GET", path).Code; got != want {
			t.Errorf("GET %s = %d, want %d", path, got, want)
		}
	}
}

// No prefix means root only — the shape a direct install at http://<ip>:8788
// gets, which must keep working with no proxy in front of it.
func TestNoMountPathServesRootOnly(t *testing.T) {
	srv := mountServer(t, "")
	for path, want := range map[string]int{
		"/":        http.StatusOK,
		"/me":      http.StatusUnauthorized,
		"/user/me": http.StatusNotFound,
	} {
		if got := hit(t, srv, "GET", path).Code; got != want {
			t.Errorf("GET %s = %d, want %d", path, got, want)
		}
	}
}
