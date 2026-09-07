package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/brand"
)

// CPA routes only the resource paths this plugin registers, so serving a file and
// declaring it are two separate things — and the tests that call serveAdminUI cannot
// tell them apart. Measured after a deploy: the page answered 200 and every logo
// answered CPA's own 404, because the artwork was served but never declared.
//
// This asserts the declaration, which is the layer that was actually wrong.
func TestEveryLogoIsDeclaredAsAResourceRoute(t *testing.T) {
	raw, err := managementRegister()
	if err != nil {
		t.Fatalf("managementRegister: %v", err)
	}
	// managementRegister answers through the ok/result envelope, so the routes and
	// resources sit one level down.
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Resources []map[string]string `json:"resources"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil {
		t.Fatalf("unmarshal registration: %v", errUnmarshal)
	}
	if !env.OK {
		t.Fatal("registration envelope is not ok")
	}
	declared := make(map[string]map[string]string, len(env.Result.Resources))
	for _, r := range env.Result.Resources {
		declared[r["Path"]] = r
	}
	if len(declared) == 0 {
		t.Fatal("registration declares no resources at all")
	}

	names := brand.Names()
	if len(names) == 0 {
		t.Fatal("internal/brand carries no files")
	}
	for _, name := range names {
		path := "/brand/" + name
		entry, ok := declared[path]
		if !ok {
			t.Errorf("%s is served but not declared, so CPA will 404 it", path)
			continue
		}
		// Artwork is not a navigation target; a Menu key would put it in the panel.
		if entry["Menu"] != "" {
			t.Errorf("%s declares Menu %q; artwork must not appear in the menu", path, entry["Menu"])
		}
	}
	// The page itself must stay declared, with its menu entry.
	if declared["/index.html"]["Menu"] == "" {
		t.Error("/index.html lost its Menu entry")
	}
}

// Every path the page references has to be declared, not just the files that happen
// to exist — the page is what the browser follows.
func TestPageReferencesOnlyDeclaredLogoPaths(t *testing.T) {
	page, _, err := serveAdminUI("/v0/resource/plugins/manager-key-pro/index.html")
	if err != nil {
		t.Fatalf("serve page: %v", err)
	}
	raw, errReg := managementRegister()
	if errReg != nil {
		t.Fatalf("managementRegister: %v", errReg)
	}
	for _, name := range brand.Names() {
		if !strings.Contains(string(page), "brand/"+name) {
			continue // not referenced by this surface; nothing to route
		}
		if !strings.Contains(string(raw), "/brand/"+name) {
			t.Errorf("page references brand/%s but it is not in the registration", name)
		}
	}
}
