package plugin

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// bootTestApp boots the plugin against a throwaway DB and points the package global at
// it, because the management handlers read `app` directly.
func bootTestApp(t *testing.T) *App {
	t.Helper()
	booted, errBoot := Boot(Config{
		DBPath:    filepath.Join(t.TempDir(), "mkp.db"),
		SecretKey: "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff",
	})
	if errBoot != nil {
		t.Fatalf("Boot() error = %v", errBoot)
	}
	previous := app
	app = booted
	t.Cleanup(func() {
		app = previous
		if errClose := booted.Close(); errClose != nil {
			t.Logf("close app: %v", errClose)
		}
	})
	return booted
}

// The public check page used to live on CPA's own port as a resource route. It could
// never have grown a login or a purchase: CPA routes only GET to plugin resources
// (cliproxyapi internal/pluginhost/management.go), so every POST the user page needs
// was impossible there. The page moved to the plugin's listener, and these tests hold
// what happens to the URLs already handed out — the previous panel printed the old one
// with a copy button, so it is in other people's notes.

func decodeRedirect(t *testing.T, raw []byte) (int, http.Header, map[string]any) {
	t.Helper()
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if errEnv := json.Unmarshal(raw, &env); errEnv != nil {
		t.Fatalf("unmarshal envelope: %v", errEnv)
	}
	var resp managementResponse
	if errResp := json.Unmarshal(env.Result, &resp); errResp != nil {
		t.Fatalf("unmarshal management response: %v", errResp)
	}
	header := http.Header{}
	for name, values := range resp.Headers {
		for _, value := range values {
			header.Add(name, value)
		}
	}
	body := map[string]any{}
	if len(resp.Body) > 0 {
		_ = json.Unmarshal(resp.Body, &body)
	}
	return resp.StatusCode, header, body
}

func handleMgmt(t *testing.T, method, path string) []byte {
	t.Helper()
	payload, errPayload := json.Marshal(managementRequest{Method: method, Path: path})
	if errPayload != nil {
		t.Fatalf("marshal request: %v", errPayload)
	}
	raw, errHandle := handleManagement(payload)
	if errHandle != nil {
		t.Fatalf("handleManagement(%s %s) error = %v", method, path, errHandle)
	}
	return raw
}

// TestRetiredCheckPathsRedirectToUserPage covers both old paths, under the prefix CPA
// actually sends and the bare one.
func TestRetiredCheckPathsRedirectToUserPage(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPublicURL: "https://api.example.com", PortalPath: "/user"}

	paths := []string{
		"/v0/resource/plugins/manager-key-pro/check.html",
		"/check.html",
		"/v0/resource/plugins/manager-key-pro/check/state",
		"/check/state",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			status, header, body := decodeRedirect(t, handleMgmt(t, "GET", path))
			if status != http.StatusMovedPermanently {
				t.Fatalf("status = %d, want 301 (body %v)", status, body)
			}
			if got := header.Get("Location"); got != "https://api.example.com/user" {
				t.Errorf("Location = %q, want the user page", got)
			}
			if got := body["moved_to"]; got != "https://api.example.com/user" {
				t.Errorf("moved_to = %v, want the user page", got)
			}
		})
	}
}

// TestCheckStateRedirectsEveryMethod: the old page fetched /check/state with GET, but a
// script may retry with anything. None of them may fall through to a 404 that reads as
// "your key is wrong".
func TestCheckStateRedirectsEveryMethod(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPublicURL: "https://api.example.com", PortalPath: "/user"}
	for _, method := range []string{"GET", "POST", "HEAD"} {
		status, _, _ := decodeRedirect(t, handleMgmt(t, method, "/check/state"))
		if status != http.StatusMovedPermanently {
			t.Errorf("%s /check/state = %d, want 301", method, status)
		}
	}
}

// TestRedirectWithoutPublicAddressExplainsItself: pointing a visitor at a loopback
// address they cannot reach is worse than telling them the truth, so an unconfigured
// install answers 410 with what the admin has to set.
func TestRedirectWithoutPublicAddressExplainsItself(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{}

	status, header, body := decodeRedirect(t, handleMgmt(t, "GET", "/check.html"))
	if status != http.StatusGone {
		t.Fatalf("status = %d, want 410 (body %v)", status, body)
	}
	if location := header.Get("Location"); location != "" {
		t.Errorf("Location = %q, want none when there is nowhere truthful to send them", location)
	}
	message, _ := body["error"].(string)
	for _, want := range []string{"portal_public_url", "tunnel"} {
		if !strings.Contains(message, want) {
			t.Errorf("message %q does not name %q", message, want)
		}
	}
}

// TestCheckPageIsNoLongerEmbedded: the redirect is the only thing left of it. A stale
// copy in the binary would keep serving a page that talks to a removed endpoint.
func TestCheckPageIsNoLongerEmbedded(t *testing.T) {
	if data, _, _ := serveAdminUI("/v0/resource/plugins/manager-key-pro/check.html"); data != nil {
		t.Errorf("check.html is still embedded (%d bytes)", len(data))
	}
	data, dataType, errServe := serveAdminUI("/v0/resource/plugins/manager-key-pro/index.html")
	if errServe != nil || len(data) == 0 {
		t.Fatalf("admin page no longer serves: %d bytes, err %v", len(data), errServe)
	}
	if dataType != "text/html; charset=utf-8" {
		t.Errorf("admin page content type: %q", dataType)
	}
	if data, _, _ := serveAdminUI("/v0/resource/plugins/manager-key-pro/nope.html"); data != nil {
		t.Error("serveAdminUI served an unknown path")
	}
}
