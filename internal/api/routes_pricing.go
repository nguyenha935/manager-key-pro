package api

// pricingExtraRoutes là các tuyến của bảng giá và danh mục credential thuộc
// bậc hoàn thiện giá.
//
// Tệp riêng để phần này sửa được độc lập với phần còn lại của bảng tuyến.
func pricingExtraRoutes(app *App) []Route {
	return []Route{
		{"GET", "/pricing/effective", bind(app, pricingEffective), ""},
		{"GET", "/pricing/base", bind(app, pricingBase), ""},
		{"POST", "/pricing/sync", bind(app, pricingSync), "pricing.sync"},
		{"DELETE", "/pricing/multipliers", bind(app, multiplierDelete), "pricing.multiplier.delete"},

		{"GET", "/fx", bind(app, fxGet), ""},
		{"POST", "/fx", bind(app, fxSet), "fx.set"},

		{"GET", "/upstream/keys", bind(app, upstreamKeys), ""},
	}
}
