package api

// systemExtraRoutes là các tuyến của màn hình hệ thống: nhật ký kiểm toán, đơn
// hàng, thống kê theo thời gian, giới thiệu, sao lưu, cấu hình ghi log.
func systemExtraRoutes(app *App) []Route {
	return []Route{
		{"POST", "/keys/renew", bind(app, keysRenew), "key.renew"},
		{"GET", "/keys/packages/options", bind(app, keyPackageOptions), ""},

		{"GET", "/orders", bind(app, ordersList), ""},
		{"GET", "/audit", bind(app, auditList), ""},
		{"GET", "/usage/analytics", bind(app, usageAnalytics), ""},
		{"GET", "/usage/live", bind(app, usageLive), ""},

		{"GET", "/logs/config", bind(app, logsConfigGet), ""},
		{"POST", "/logs/config", bind(app, logsConfigSet), "logs.config"},
		{"PUT", "/logs", bind(app, logsScrub), "logs.scrub"},

		{"GET", "/referral/config", bind(app, referralConfigGet), ""},
		{"POST", "/referral/config", bind(app, referralConfigSet), "referral.config"},
		{"GET", "/referral/report", bind(app, referralReport), ""},

		{"GET", "/backup", bind(app, backupExport), "backup.export"},
		{"POST", "/restore", bind(app, restoreUpload), "restore.upload"},
	}
}
