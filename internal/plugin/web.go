package plugin

import (
	"embed"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/brand"
)

//go:embed web/index.html
var adminUI embed.FS

// serveAdminUI returns the embedded admin surface for path — the SPA HTML, or one
// of the logo files it references — along with the Content-Type to answer under.
// data is nil when path belongs to something else, which is how the caller tells
// a UI request apart from an API request.
//
// The content type is returned rather than assumed by the caller: the logo is an
// SVG or a PNG, and a browser will not render either one if it is labelled
// text/html.
func serveAdminUI(path string) (data []byte, contentType string, err error) {
	// Normalize to the path under /manager-key-pro
	for _, prefix := range []string{
		"/v0/resource/plugins/manager-key-pro",
		"/v0/management/plugins/manager-key-pro",
	} {
		if strings.HasPrefix(path, prefix) {
			path = strings.TrimPrefix(path, prefix)
			break
		}
	}
	switch path {
	case "", "/", "/index.html":
		data, errRead := adminUI.ReadFile("web/index.html")
		if errRead != nil {
			return nil, "", fmt.Errorf("read admin UI: %w", errRead)
		}
		return data, "text/html; charset=utf-8", nil
	}
	// The page asks for the logo with a relative href, so it arrives under the
	// same prefix the page was served from.
	if asset, assetType, ok := brand.Asset(path); ok {
		return asset, assetType, nil
	}
	return nil, "", nil
}
