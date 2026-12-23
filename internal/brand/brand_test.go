package brand

import (
	"bytes"
	"strings"
	"testing"
)

// The logo is picked by background, so both variants must exist and must not be
// the same file — shipping the black mark twice would leave it invisible on the
// dark theme, which is exactly the bug this pairing exists to prevent.
func TestBothVariantsPresentAndDistinct(t *testing.T) {
	blackSVG, ct, ok := Asset("pearl-black.svg")
	if !ok {
		t.Fatal("pearl-black.svg missing")
	}
	if ct != "image/svg+xml" {
		t.Fatalf("black svg content type: %q", ct)
	}
	whiteSVG, _, ok := Asset("pearl-white.svg")
	if !ok {
		t.Fatal("pearl-white.svg missing")
	}
	if bytes.Equal(blackSVG, whiteSVG) {
		t.Fatal("both SVG variants are the same bytes; the dark theme would show the light mark")
	}
	if !strings.Contains(string(blackSVG), "#000000") {
		t.Error("black variant does not carry a black fill")
	}
	if !strings.Contains(string(whiteSVG), "#FFFFFF") {
		t.Error("white variant does not carry a white fill")
	}
	for _, name := range []string{"pearl-black-512.png", "pearl-white-512.png"} {
		data, ct, ok := Asset(name)
		if !ok {
			t.Errorf("%s missing", name)
			continue
		}
		if ct != "image/png" {
			t.Errorf("%s content type: %q", name, ct)
		}
		if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			t.Errorf("%s is not a PNG", name)
		}
	}
}

// A request path is passed straight through from HTTP, so it must not be able to
// reach anything outside the embedded assets directory.
func TestAssetRejectsEverythingElse(t *testing.T) {
	for _, p := range []string{
		"",
		"/",
		"assets",
		"../brand.go",
		"../../store/schema.sql",
		"pearl-black.svg/../../brand.go",
		"nope.svg",
		"pearl-black.txt",
	} {
		if _, _, ok := Asset(p); ok {
			t.Errorf("Asset(%q) resolved; it must not", p)
		}
	}
}

// A full request path is what the callers actually hold, so the base name has to
// be enough to find the file.
func TestAssetAcceptsFullRequestPaths(t *testing.T) {
	for _, p := range []string{
		"/brand/pearl-black.svg",
		"/user/brand/pearl-white.svg",
		"/v0/resource/plugins/manager-key-pro/pearl-black-512.png",
	} {
		if _, _, ok := Asset(p); !ok {
			t.Errorf("Asset(%q) did not resolve", p)
		}
	}
}

// Logo stands alone on a background nobody here controls: the CPA panel in either
// theme, the plugin store, a browser tab. It must carry both colours, and must
// not depend on the system colour scheme.
func TestLogoReadableOnAnyBackground(t *testing.T) {
	data, ct, ok := Asset(Logo)
	if !ok || ct != "image/svg+xml" {
		t.Fatalf("Asset(%q) = %q, %v", Logo, ct, ok)
	}
	svg := string(data)
	if !strings.Contains(svg, `fill="#FFFFFF"`) || !strings.Contains(svg, `fill="#000000"`) {
		t.Error("the logo does not carry both black and white, so it disappears on one theme")
	}
	if strings.Contains(svg, "prefers-color-scheme") {
		t.Error("the logo follows the system colour scheme, which is not the panel's theme")
	}
	if png, _, ok := Asset("logo-512.png"); !ok || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("logo-512.png, the image the plugin store shows, is missing or not a PNG")
	}
}

func TestNamesListsEveryVariant(t *testing.T) {
	got := strings.Join(Names(), " ")
	for _, want := range []string{
		"pearl-black.svg", "pearl-white.svg",
		"pearl-black-512.png", "pearl-white-512.png",
		"logo.svg", "logo-512.png",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Names() missing %s (got %s)", want, got)
		}
	}
}
