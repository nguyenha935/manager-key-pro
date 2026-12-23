// Package brand holds the Manager Key Pro logo and hands it to whichever web
// surface asks for it.
//
// There are two surfaces — the admin UI embedded in the CPA panel and the
// self-service portal on its own listener — and they live in different packages.
// Embedding the artwork separately in each would let the two drift to different
// logos after one of them is updated, so both resolve every asset request
// through this one package.
//
// The mark is a full-frame rounded square: black ink for light backgrounds,
// white ink for dark ones. Both variants are the same geometry with the fill
// inverted, so a caller picks by background, not by shape. Logo is the same
// geometry with the routes filled in, for places that show one image on a
// background the plugin cannot see.
package brand

import (
	"embed"
	"path"
)

//go:embed assets
var files embed.FS

// Content types are declared rather than sniffed. http.DetectContentType reports
// SVG as text/plain because it has no magic number, and a browser will not render
// an <img> served as text/plain.
var contentTypes = map[string]string{
	".svg": "image/svg+xml",
	".png": "image/png",
}

// Logo is the opaque variant: it carries both colours, so it stays readable on
// any background. Surfaces that can only carry ONE image - the CPA panel, a
// browser tab, the plugin store - use it. Following prefers-color-scheme inside
// the file is not enough: the panel has its own theme switch, and an image only
// sees the system one.
const Logo = "logo.svg"

// Asset returns the artwork whose file name is the last segment of p, together
// with the Content-Type to serve it under. ok is false for anything this package
// does not carry.
//
// Only the base name is used, so a caller may pass a full request path and no
// request can walk out of the embedded directory.
func Asset(p string) (data []byte, contentType string, ok bool) {
	name := path.Base(p)
	contentType, known := contentTypes[path.Ext(name)]
	if !known {
		return nil, "", false
	}
	data, err := files.ReadFile("assets/" + name)
	if err != nil {
		return nil, "", false
	}
	return data, contentType, true
}

// Names lists the assets this package carries. Tests use it to assert both
// surfaces can reach every file.
func Names() []string {
	entries, err := files.ReadDir("assets")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}
