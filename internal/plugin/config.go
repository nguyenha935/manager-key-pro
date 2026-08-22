package plugin

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"gopkg.in/yaml.v3"
)

// pluginConfig mirrors the YAML under plugins.configs.manager-key-pro.
// CPA merges enabled/priority automatically; the rest is plugin-owned.
type pluginConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Priority      int    `yaml:"priority"`
	DBPath        string `yaml:"db_path"`
	EncryptionKey string `yaml:"encryption_key"` // hex, or "env:NAME" to read from env
	LogMode       string `yaml:"log_mode"`       // full|standard|error_only
	PortalListen  string `yaml:"portal_listen"`  // e.g. ":8788"
	PortalBaseURL string `yaml:"portal_base_url"`
	// PortalPath is where the user page answers, "/user" by default. It is
	// configurable because the operator's reverse proxy decides which path it
	// forwards, and the plugin has to agree with it.
	PortalPath string `yaml:"portal_path"`
	// PortalPublicURL is the address users actually reach, when the operator knows
	// it. Referral links and the panel's copy button are built from it.
	PortalPublicURL string `yaml:"portal_public_url"`
	// TunnelMode is off | quick | named. See portal/tunnel.go for what each means.
	TunnelMode string `yaml:"tunnel_mode"`
	// TunnelBinary is the cloudflared executable for tunnel_mode: quick.
	TunnelBinary          string `yaml:"tunnel_binary"`
	TelegramBotToken      string `yaml:"telegram_bot_token"`
	TelegramWebhookSecret string `yaml:"telegram_webhook_secret"`
	RegistrationOpen      bool   `yaml:"registration_open"`
	RequireApproval       bool   `yaml:"require_approval"`
	MinPasswordLen        int    `yaml:"min_password_len"`
	LoginLockAfter        int    `yaml:"login_lock_after"`
	SessionTTLDays        int    `yaml:"session_ttl_days"`
	CPAConfigPath         string `yaml:"cpa_config_path"`
}

// parseConfigYAML decodes the raw YAML delivered by CPA in plugin.register.
func parseConfigYAML(raw string) (pluginConfig, error) {
	cfg := pluginConfig{
		DBPath:  "/root/cliproxyapi/mkp.db",
		LogMode: "standard",
		// Defaults that make a fresh install work with no config at all: the
		// listener answers on every interface, the page is at /user, and no tunnel
		// is started without the operator asking for one.
		PortalListen:  ":8788",
		PortalPath:    "/user",
		TunnelMode:    portal.TunnelOff,
		TunnelBinary:  "cloudflared",
		CPAConfigPath: "/root/cliproxyapi/config.yaml",
	}
	// CPA base64-encodes the YAML before delivering it (see PoC observed.jsonl).
	data := []byte(raw)
	if decoded, errDec := base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); errDec == nil && len(decoded) > 0 {
		data = decoded
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config yaml: %w (raw=%q)", err, raw[:min(80, len(raw))])
	}
	// Resolve env: prefix for the encryption key.
	if strings.HasPrefix(cfg.EncryptionKey, "env:") {
		name := strings.TrimPrefix(cfg.EncryptionKey, "env:")
		val := os.Getenv(name)
		if val == "" {
			return cfg, fmt.Errorf("encryption_key env %q is empty", name)
		}
		cfg.EncryptionKey = val
	}
	cfg.PortalPath = normalizePortalPath(cfg.PortalPath)
	switch cfg.TunnelMode {
	case portal.TunnelOff, portal.TunnelQuick, portal.TunnelNamed:
	case "":
		cfg.TunnelMode = portal.TunnelOff
	default:
		// An unrecognised mode must not silently start a tunnel, nor silently not
		// start one the operator asked for: refuse it and say so.
		return cfg, fmt.Errorf("tunnel_mode %q is not one of off, quick, named", cfg.TunnelMode)
	}
	if cfg.TunnelBinary == "" {
		cfg.TunnelBinary = "cloudflared"
	}
	if cfg.TunnelMode == portal.TunnelNamed {
		// A named tunnel is the operator's own tunnel or domain: the plugin cannot
		// discover its address, it can only be told. Left empty, PublicURL falls
		// back to the listener, and the panel then shows a link that looks
		// configured and is unreachable from outside. Refuse it instead.
		declared := strings.TrimSpace(cfg.PortalPublicURL)
		if declared == "" {
			declared = strings.TrimSpace(cfg.PortalBaseURL)
		}
		if declared == "" {
			return cfg, fmt.Errorf("tunnel_mode %q requires portal_public_url to be set", portal.TunnelNamed)
		}
	}
	if cfg.EncryptionKey == "" {
		// Temporary fallback so the plugin can boot while the admin has not set
		// encryption_key yet. Production deployments MUST set encryption_key
		// (hex 64 chars or env:NAME). Without a stable key, Reveal will fail after
		// a restart if this fallback changes.
		cfg.EncryptionKey = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
		// Do not fail boot; just use the fallback.
	}
	return cfg, nil
}

// normalizePortalPath settles the page's path: a leading slash, no trailing one,
// and "/user" when unset. A path of "/" is left alone — that is an operator who
// wants the page at the site root.
func normalizePortalPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/user"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	if path == "" {
		return "/"
	}
	return path
}
