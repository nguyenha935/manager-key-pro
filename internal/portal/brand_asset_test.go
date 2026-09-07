package portal

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/brand"
)

// The logo has to answer both bare and under the mount, for the same reason every
// API route does: behind a reverse-proxy rule for ^/user the page's request for the
// mark arrives as /user/brand/... A miss here is not a 404 in the console, it is a
// header with no logo.
func TestBrandAssetAnswersBareAndUnderMount(t *testing.T) {
	srv := mountServer(t, "/user")

	cases := []struct {
		path string
		want string
	}{
		{"/brand/pearl-black.svg", "image/svg+xml"},
		{"/user/brand/pearl-black.svg", "image/svg+xml"},
		{"/brand/pearl-white.svg", "image/svg+xml"},
		{"/user/brand/pearl-white.svg", "image/svg+xml"},
		{"/brand/pearl-black-512.png", "image/png"},
		{"/user/brand/pearl-white-512.png", "image/png"},
	}
	for _, c := range cases {
		rec := hit(t, srv, "GET", c.path)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: %d, want 200", c.path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != c.want {
			t.Errorf("GET %s content type %q, want %q", c.path, got, c.want)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s served an empty body", c.path)
		}
	}
}

// The page is served from a "GET /" catch-all, so an unknown file under /brand must
// be answered by the logo handler with a 404 rather than falling through and handing
// the browser a page of HTML where it asked for an image.
func TestUnknownBrandFileIsNotAnsweredWithThePage(t *testing.T) {
	srv := mountServer(t, "/user")
	for _, p := range []string{"/brand/nope.svg", "/user/brand/nope.svg", "/brand/index.html"} {
		rec := hit(t, srv, "GET", p)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404 (body starts %.40q)", p, rec.Code, rec.Body.String())
		}
	}
}

// The portal names its logo files as text, so nothing checks them at compile time.
func TestPortalPageReferencesLogosThatExist(t *testing.T) {
	for _, want := range []string{"pearl-black.svg", "pearl-white.svg"} {
		if !strings.Contains(portalUIHTML, want) {
			t.Errorf("portal page does not reference %s", want)
		}
		if _, _, ok := brand.Asset(want); !ok {
			t.Errorf("portal page references %s but internal/brand does not carry it", want)
		}
	}
	if strings.Contains(portalUIHTML, "data:image/svg+xml,%3Csvg") {
		t.Error("the placeholder favicon is still embedded")
	}
	// The logo URL has to go through apiURL, or it leaves the mount prefix.
	if !strings.Contains(portalUIHTML, "apiURL('/brand/pearl-black.svg')") {
		t.Error("the logo URL does not go through apiURL")
	}
}
