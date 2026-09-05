package plugin

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
)

// tunnel_mode decides how the user page gets a public URL, and two of the three
// modes are self-sufficient: off uses the listener, quick discovers its own address.
// named cannot be — it is the operator's own tunnel and only they know where it
// answers — so it is the one mode config has to refuse when it is incomplete.

func parseYAML(t *testing.T, yaml string) (pluginConfig, error) {
	t.Helper()
	return parseConfigYAML(yaml)
}

func TestParseConfigTunnelModeNamedRequiresPublicURL(t *testing.T) {
	// Before this check, named with no URL fell through to PublicURL, which handed
	// back http://localhost:8788/user — a link that looks configured, is in every
	// referral the plugin sends out, and reaches nobody.
	_, err := parseYAML(t, "tunnel_mode: named\n")
	if err == nil {
		t.Fatal("tunnel_mode: named with no portal_public_url was accepted")
	}
	for _, want := range []string{"tunnel_mode", "named", "portal_public_url"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}

	// Whitespace is not configuration.
	if _, errBlank := parseYAML(t, "tunnel_mode: named\nportal_public_url: \"   \"\n"); errBlank == nil {
		t.Error("a blank portal_public_url was accepted for tunnel_mode: named")
	}
}

func TestParseConfigTunnelModeNamedAccepted(t *testing.T) {
	cfg, err := parseYAML(t, "tunnel_mode: named\nportal_public_url: https://api.example.com\n")
	if err != nil {
		t.Fatalf("named with a URL was rejected: %v", err)
	}
	if cfg.TunnelMode != portal.TunnelNamed {
		t.Errorf("TunnelMode = %q, want %q", cfg.TunnelMode, portal.TunnelNamed)
	}
	if cfg.PortalPublicURL != "https://api.example.com" {
		t.Errorf("PortalPublicURL = %q", cfg.PortalPublicURL)
	}

	// portal_base_url is the old name for the same field and older configs still
	// carry it, so it satisfies the requirement too.
	if _, errLegacy := parseYAML(t, "tunnel_mode: named\nportal_base_url: https://legacy.example.com\n"); errLegacy != nil {
		t.Errorf("named with only portal_base_url was rejected: %v", errLegacy)
	}
}

func TestParseConfigTunnelModeOffAndQuickNeedNoURL(t *testing.T) {
	// These two must stay usable with no URL at all: that is the whole point of a
	// fresh install working before anyone has a domain.
	for _, mode := range []string{portal.TunnelOff, portal.TunnelQuick, ""} {
		cfg, err := parseYAML(t, "tunnel_mode: "+mode+"\n")
		if err != nil {
			t.Fatalf("tunnel_mode %q rejected: %v", mode, err)
		}
		want := mode
		if want == "" {
			want = portal.TunnelOff
		}
		if cfg.TunnelMode != want {
			t.Errorf("tunnel_mode %q became %q, want %q", mode, cfg.TunnelMode, want)
		}
	}
}

func TestParseConfigTunnelModeUnknownRejected(t *testing.T) {
	if _, err := parseYAML(t, "tunnel_mode: cloudflare\n"); err == nil {
		t.Fatal("an unknown tunnel_mode was accepted")
	}
}

func TestParseConfigNamedValidationAppliesToBase64(t *testing.T) {
	// CPA delivers the YAML base64-encoded, so the check has to survive that path
	// too — it is the only path production actually uses.
	raw := base64.StdEncoding.EncodeToString([]byte("tunnel_mode: named\n"))
	if _, err := parseYAML(t, raw); err == nil {
		t.Fatal("base64 config with named and no URL was accepted")
	}
}
