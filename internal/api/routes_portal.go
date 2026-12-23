package api

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
)

// portalAdminRoutes là các tuyến quản trị nói về trang người dùng: tình trạng
// cổng và đường hầm.
func portalAdminRoutes(app *App) []Route {
	return []Route{
		{"GET", "/portal/status", bind(app, portalStatus), ""},
		{"POST", "/portal/tunnel", bind(app, portalTunnel), "portal.tunnel"},
	}
}

// portalStatus nói cổng người dùng đang nghe ở đâu và đường hầm ra sao.
//
// Trạng thái hỏi thẳng cổng đang chạy chứ không đọc lại từ bảng cài đặt: bảng
// cài đặt nói người vận hành MUỐN gì, còn câu hỏi ở đây là chuyện gì đang thật
// sự xảy ra. Bản trước trộn hai câu đó vào một chỗ, nên bảng điều khiển báo
// đường hầm đang chạy trong lúc cloudflared đã chết từ lâu.
func portalStatus(a *App, c *Ctx) (any, error) {
	server := portal.Current()
	status := server.Status()
	// Cổng API và địa chỉ gọi nó từ chính máy này, đọc từ config.yaml đã tìm thấy: hướng
	// dẫn tunnel dựng mẫu cấu hình bằng số thật. 0 và rỗng khi chưa tìm thấy tệp.
	return map[string]any{"portal": status, "listening": server != nil, "fault": a.PortalFault,
		"api_port": hostpath.Current().Port, "api_addr": hostcfg.ServerAddr(hostpath.Path())}, nil
}

// portalTunnel bật tắt đường hầm và ghi lựa chọn đó vào bảng cài đặt.
func portalTunnel(a *App, c *Ctx) (any, error) {
	mode, errMode := c.Require("mode")
	if errMode != nil {
		return nil, errMode
	}
	server := portal.Current()
	if server == nil {
		return nil, fmt.Errorf("%w: cổng người dùng đang tắt", errUnavailable)
	}
	cũ := server.Status().TunnelMode
	if errSet := server.SetTunnelMode(mode); errSet != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errSet)
	}
	c.auditDetail = "bật lại " + chữSổ(mode)
	if cũ != mode {
		c.auditDetail = "cách công bố " + chữSổ(cũ) + " → " + chữSổ(mode)
	}
	return map[string]any{"portal": server.Status()}, nil
}
