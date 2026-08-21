package plugin

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/issue"
)

// bootTestApp boots the plugin against a throwaway DB and points the package
// global at it, because the management handlers read `app` directly.
func bootTestApp(t *testing.T) *App {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "mkp.db")
	booted, errBoot := Boot(Config{
		DBPath:    dbPath,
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

func decodeMgmt(t *testing.T, raw []byte) (int, map[string]any) {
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
	body := map[string]any{}
	if len(resp.Body) > 0 {
		if errBody := json.Unmarshal(resp.Body, &body); errBody != nil {
			t.Fatalf("unmarshal body %q: %v", resp.Body, errBody)
		}
	}
	return resp.StatusCode, body
}

// TestPublicCheckAuthenticatesWithTheKeyItself pins the contract that makes the
// page safe to expose without a management key: the plaintext key is the
// credential, an unknown key is rejected, and the payload carries no admin data.
func TestPublicCheckAuthenticatesWithTheKeyItself(t *testing.T) {
	bootTestApp(t)
	user, errUser := app.db.Users().Create("u1", "x", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, plain, errKey := issue.Key(app.db, app.secretKey, user.ID, issue.Spec{
		Name: "k1", QuotaKind: "credit", QuotaAmount: 1_000_000, ExpiresAt: -1, RPM: 60,
	}, "test")
	if errKey != nil {
		t.Fatalf("issue key: %v", errKey)
	}

	t.Run("valid key returns its own state", func(t *testing.T) {
		raw, errCall := mgmtPublicCheck(managementRequest{
			Method: "GET", Path: "/check/state",
			Headers: map[string][]string{"Authorization": {"Bearer " + plain}},
		})
		if errCall != nil {
			t.Fatalf("mgmtPublicCheck() error = %v", errCall)
		}
		status, body := decodeMgmt(t, raw)
		if status != 200 {
			t.Fatalf("status = %d, want 200 (body %v)", status, body)
		}
		if got := body["masked"]; got != crypto.Mask(key.Prefix, crypto.Last4(plain)) {
			t.Errorf("masked = %v, want the masked form", got)
		}
		if body["state"] == "" || body["state_tone"] == "" {
			t.Errorf("state/state_tone missing: %v", body)
		}
		// The whole point of a separate handler: none of the admin payload leaks.
		for _, forbidden := range []string{"logs", "audit", "user", "bindings", "quota_history", "id", "user_id"} {
			if _, present := body[forbidden]; present {
				t.Errorf("public payload leaks %q", forbidden)
			}
		}
	})

	t.Run("unknown key is rejected without disclosing existence", func(t *testing.T) {
		raw, errCall := mgmtPublicCheck(managementRequest{
			Method: "GET", Path: "/check/state",
			Headers: map[string][]string{"Authorization": {"Bearer sk-does-not-exist"}},
		})
		if errCall != nil {
			t.Fatalf("mgmtPublicCheck() error = %v", errCall)
		}
		status, _ := decodeMgmt(t, raw)
		if status != 401 {
			t.Fatalf("status = %d, want 401", status)
		}
	})

	t.Run("missing key is a bad request", func(t *testing.T) {
		raw, errCall := mgmtPublicCheck(managementRequest{Method: "GET", Path: "/check/state"})
		if errCall != nil {
			t.Fatalf("mgmtPublicCheck() error = %v", errCall)
		}
		status, _ := decodeMgmt(t, raw)
		if status != 400 {
			t.Fatalf("status = %d, want 400", status)
		}
	})
}

// TestServeAdminUIServesBothPages pins that the public page ships from the same
// embedded resource prefix as the admin SPA — no second listener involved.
func TestServeAdminUIServesBothPages(t *testing.T) {
	for _, path := range []string{"/index.html", "/check.html"} {
		data, errServe := serveAdminUI("/v0/resource/plugins/manager-key-pro" + path)
		if errServe != nil {
			t.Fatalf("serveAdminUI(%q) error = %v", path, errServe)
		}
		if len(data) == 0 {
			t.Fatalf("serveAdminUI(%q) returned no bytes", path)
		}
	}
	if data, _ := serveAdminUI("/v0/resource/plugins/manager-key-pro/nope.html"); data != nil {
		t.Error("serveAdminUI served an unknown path")
	}
}
