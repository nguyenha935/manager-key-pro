package plugin

import (
	"regexp"
	"strings"
	"testing"
)

// The page names its logo files as text inside HTML, so a rename or a typo cannot
// be caught by the compiler. This walks every logo reference the page actually
// carries and asks the server for it — the same way a browser will.
func TestAdminUIServesEveryLogoItReferences(t *testing.T) {
	page, pageType, err := serveAdminUI("/v0/resource/plugins/manager-key-pro/index.html")
	if err != nil || len(page) == 0 {
		t.Fatalf("admin page did not serve: %d bytes, err %v", len(page), err)
	}
	if pageType != "text/html; charset=utf-8" {
		t.Fatalf("admin page content type: %q", pageType)
	}

	refs := regexp.MustCompile(`brand/[A-Za-z0-9._-]+`).FindAllString(string(page), -1)
	if len(refs) == 0 {
		t.Fatal("the page references no logo at all")
	}
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		asset, assetType, errAsset := serveAdminUI("/v0/resource/plugins/manager-key-pro/" + ref)
		if errAsset != nil || len(asset) == 0 {
			t.Errorf("page references %s but the server does not serve it (%d bytes, err %v)", ref, len(asset), errAsset)
			continue
		}
		switch {
		case strings.HasSuffix(ref, ".svg") && assetType != "image/svg+xml":
			t.Errorf("%s served as %q", ref, assetType)
		case strings.HasSuffix(ref, ".png") && assetType != "image/png":
			t.Errorf("%s served as %q", ref, assetType)
		}
	}
}

// Both variants have to be referenced. Referencing only the black mark would leave
// the dark theme with a black square on a near-black background — legible in review,
// invisible in use.
func TestAdminUICarriesBothThemeVariants(t *testing.T) {
	page, _, err := serveAdminUI("/v0/resource/plugins/manager-key-pro/index.html")
	if err != nil {
		t.Fatalf("serve page: %v", err)
	}
	html := string(page)
	for _, want := range []string{"pearl-black.svg", "pearl-white.svg"} {
		if !strings.Contains(html, want) {
			t.Errorf("page does not reference %s", want)
		}
	}
	// The white mark must be the branch that the dark theme switches on, not the
	// default; otherwise a light theme shows a white mark on a white panel.
	if !strings.Contains(html, "html[data-theme='dark'] .brand-mark.brand-logo .on-dark{display:block}") {
		t.Error("the white mark is not scoped to the dark theme")
	}
	if strings.Contains(html, "data:image/svg+xml,%3Csvg") {
		t.Error("the placeholder favicon is still embedded")
	}
}

// A path that is not the page and not a logo must stay unclaimed, so the caller can
// still tell a UI request apart from an API request.
func TestServeAdminUIDeclinesEverythingElse(t *testing.T) {
	for _, p := range []string{
		"/v0/resource/plugins/manager-key-pro/nope.html",
		"/v0/resource/plugins/manager-key-pro/brand/nope.svg",
		"/v0/management/plugins/manager-key-pro/keys",
		"/v0/management/plugins/manager-key-pro/brand/../web/index.html",
	} {
		data, ct, err := serveAdminUI(p)
		if err != nil {
			t.Errorf("serveAdminUI(%q) errored: %v", p, err)
		}
		if data != nil || ct != "" {
			t.Errorf("serveAdminUI(%q) claimed the path (%d bytes, %q)", p, len(data), ct)
		}
	}
}
