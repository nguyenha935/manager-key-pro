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

func TestNamesListsEveryVariant(t *testing.T) {
	got := strings.Join(Names(), " ")
	for _, want := range []string{
		"pearl-black.svg", "pearl-white.svg",
		"pearl-black-512.png", "pearl-white-512.png",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Names() missing %s (got %s)", want, got)
		}
	}
}
