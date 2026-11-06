package api

import "fmt"

// liveRoutes là tuyến của phần Gemini Live trên trang API bổ sung. Chỉ đọc:
// đường Live không có gì để người vận hành bật tắt, nó dùng đúng khối Gemini
// khai trong config.yaml.
func liveRoutes(app *App) []Route {
	return []Route{
		{"GET", "/live", bind(app, liveOverview), ""},
	}
}

func liveOverview(a *App, c *Ctx) (any, error) {
	if a.Live == nil {
		return nil, fmt.Errorf("%w: đường Gemini Live chưa chạy", errUnavailable)
	}
	return a.Live.Overview()
}
