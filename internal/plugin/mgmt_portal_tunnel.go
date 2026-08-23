package plugin

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
)

// Bật/tắt quick tunnel NGAY từ panel.
//
// Trước đây tunnel_mode chỉ được đọc lúc boot: admin chọn "quick", lưu, rồi
// không có link nào xuất hiện cho tới khi restart CPA — đúng như Cậu nói, không
// thể "bật tunnel rồi mới chọn link để lưu". Ở đây tiến trình cloudflared được
// khởi động theo yêu cầu, và URL nó in ra trả về ngay trong response.

// mgmtPortalTunnel phục vụ POST /portal/tunnel với body {"action":"start"|"stop"}.
func mgmtPortalTunnel(body []byte) ([]byte, error) {
	var in struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(body, &in)
	action := strings.TrimSpace(in.Action)
	if app.portalCfg.PortalListen == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "trang người dùng đang tắt (portal_listen trống) — không có gì để mở tunnel tới",
		})
	}
	switch action {
	case "start":
		if app.tunnel != nil && app.tunnel.URL() != "" {
			return mgmtJSON(http.StatusOK, map[string]any{
				"status": "running", "url": app.tunnel.URL(), "tunnel": app.tunnel.Status(),
			})
		}
		if app.tunnel == nil {
			app.tunnel = portal.NewTunnel(app.portalCfg.TunnelBinary,
				"127.0.0.1"+listenPort(app.portalCfg.PortalListen))
		}
		if errStart := app.tunnel.Start(); errStart != nil {
			return mgmtJSON(http.StatusBadGateway, map[string]any{
				"error": "không bật được tunnel: " + errStart.Error(), "tunnel": app.tunnel.Status(),
			})
		}
		url := app.tunnel.URL()
		if url == "" {
			// Start returns after a bounded wait; cloudflared may still be
			// handshaking. The caller polls /portal/status rather than blocking.
			return mgmtJSON(http.StatusAccepted, map[string]any{
				"status": "starting",
				"note":   "cloudflared đã chạy nhưng chưa in URL — đợi vài giây rồi tải lại trang này",
				"tunnel": app.tunnel.Status(),
			})
		}
		if app.portal != nil {
			app.portal.SetBaseURL(app.publicURL())
		}
		audit("admin", "portal.tunnel_start", "", "", "{}")
		return mgmtJSON(http.StatusOK, map[string]any{
			"status": "running", "url": url, "tunnel": app.tunnel.Status(),
		})
	case "stop":
		if app.tunnel != nil {
			app.tunnel.Stop()
		}
		if app.portal != nil {
			app.portal.SetBaseURL(app.publicURL())
		}
		audit("admin", "portal.tunnel_stop", "", "", "{}")
		return mgmtJSON(http.StatusOK, map[string]any{"status": "stopped"})
	default:
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "action phải là start hoặc stop"})
	}
}
