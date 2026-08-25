package plugin

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/issue"
	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// managementRegister returns the routes CPA should expose under
// /v0/management/plugins/manager-key-pro/.
//
// NOTE: CPA's normalizeManagementRoute REJECTS any path containing ":" or "*",
// so :id path params are impossible. IDs are passed via query or body instead.
// All routes are prefixed /plugins/manager-key-pro so the host normalizes them
// to /v0/management/plugins/manager-key-pro/<path>.
func managementRegister() ([]byte, error) {
	p := func(path string) string { return "/plugins/manager-key-pro" + path }
	route := func(method, path string) map[string]string {
		return map[string]string{"Method": method, "Path": p(path)}
	}
	reg := map[string]any{
		"routes": []map[string]string{
			// Keys
			route("GET", "/keys"), route("POST", "/keys"), route("DELETE", "/keys"),
			route("GET", "/keys/detail"),
			route("POST", "/keys/renew"), route("POST", "/keys/quota"),
			route("POST", "/keys/update"),
			route("GET", "/keys/bindings"), route("POST", "/keys/bindings"),
			// Quota packages. Paths carry ids in the query or body: CPA's route
			// normalizer rejects ':' so :id params are impossible.
			route("GET", "/keys/packages"), route("POST", "/keys/packages"),
			route("POST", "/keys/packages/update"), route("DELETE", "/keys/packages"),
			route("GET", "/keys/packages/options"),
			route("POST", "/keys/packages/group-priority"),
			route("GET", "/keys/state"), route("POST", "/keys/reveal"),
			// Users
			route("GET", "/users"), route("POST", "/users"), route("GET", "/users/detail"),
			route("POST", "/users/recharge"), route("GET", "/users/ledger"),
			route("POST", "/users/status"), route("POST", "/users/update"),
			route("POST", "/users/reset-password"),
			route("GET", "/users/sessions"), route("DELETE", "/users/sessions"),
			// Packages & orders
			route("GET", "/packages"), route("POST", "/packages"),
			route("POST", "/packages/update"), route("POST", "/packages/delete"),
			route("GET", "/orders"),
			// Data
			route("GET", "/usage"), route("GET", "/stats"),
			// Pricing & FX
			route("GET", "/pricing"), route("POST", "/pricing"),
			// Bỏ giá admin của một model → giá quay về nguồn sync/mặc định.
			route("DELETE", "/pricing"),
			route("GET", "/fx"), route("POST", "/fx"),
			route("POST", "/pricing/sync"), route("GET", "/pricing/base"),
			route("GET", "/pricing/unpriced"),
			// Bảng giá HIỆU LỰC: model host đang phục vụ + giá thật đang dùng.
			route("GET", "/pricing/effective"),
			// Hệ số giá theo nhà cung cấp / theo key (kiểu 9router).
			route("GET", "/pricing/multipliers"), route("POST", "/pricing/multipliers"),
			route("DELETE", "/pricing/multipliers"),
			// Referral
			route("GET", "/referral/config"), route("POST", "/referral/config"),
			route("GET", "/referral/report"),
			// Upstream account catalog (config import + scheduler.pick harvest)
			route("GET", "/catalog/accounts"), route("GET", "/catalog/models"),
			route("GET", "/catalog/providers"),
			// Credential/provider list read from the HOST itself (host.auth.list),
			// not from files or from traffic we happened to observe.
			route("GET", "/cpa/auths"), route("POST", "/cpa/sync"),
			route("GET", "/cpa/models"),
			// Tên gọi credential: nhãn admin + đuôi api-key — nguồn cho MỌI ô
			// credential trong panel. Thiếu dòng này host chặn 404 NO ROUTE trước
			// khi dispatch case bên dưới bao giờ chạy (Q38 từng dính).
			route("GET", "/upstream/labels"), route("POST", "/upstream/labels"),
			// Quota analytics: every dimension, over a chosen range.
			route("GET", "/usage/analytics"),
			// Logs & audit
			route("GET", "/logs"), route("GET", "/logs/detail"),
			route("GET", "/logs/attempts"), route("GET", "/logs/orphans"), route("POST", "/logs/config"),
			route("GET", "/logs/config"), route("PUT", "/logs"), route("DELETE", "/logs"),
			route("GET", "/audit"),
			// Backup / restore / settings
			route("GET", "/backup"), route("POST", "/restore"),
			route("GET", "/settings"), route("POST", "/settings"),
			// User page + tunnel
			route("GET", "/portal/status"), route("POST", "/portal/tunnel"),
		},
		// Resource routes are browser-navigable and NOT management-authenticated.
		// The user-facing page is no longer one of them: CPA only routes GET here
		// (internal/pluginhost/management.go), so logging in and buying a package —
		// both POST — could never have worked on this port. It lives on the plugin's
		// own listener instead, and these two paths stay registered purely to forward
		// the links that were already handed out.
		"resources": []map[string]string{
			{"Path": "/index.html", "Menu": "Manager Key Pro", "Description": "Admin dashboard"},
			{"Path": "/check.html"},
			{"Path": "/check/state"},
		},
	}
	raw, errMarshal := json.Marshal(reg)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal management routes: %w", errMarshal)
	}
	return okEnvelopeJSON(string(raw))
}

type managementRequest struct {
	Method  string              `json:"Method"`
	Path    string              `json:"Path"`
	Headers map[string][]string `json:"Headers"`
	Query   map[string][]string `json:"Query"`
	Body    []byte              `json:"Body"`
}

type managementResponse struct {
	StatusCode int                 `json:"StatusCode"`
	Headers    map[string][]string `json:"Headers"`
	Body       []byte              `json:"Body"`
}

func handleManagement(payload []byte) ([]byte, error) {
	if app == nil {
		return mgmtJSON(http.StatusServiceUnavailable, map[string]string{"error": "plugin not booted"})
	}
	var req managementRequest
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	// The old public check page moved to the plugin's own listener. Forwarding rather
	// than 404ing matters because the previous version printed this URL in the panel
	// with a copy button, so it is already pasted into other people's notes.
	if isCheckPagePath(req.Path) {
		return mgmtMovedToUserPage()
	}
	// Serve the embedded admin UI (resource route /index.html).
	if ui, errUI := serveAdminUI(req.Path); errUI == nil && ui != nil {
		resp := managementResponse{
			StatusCode: 200,
			Headers:    map[string][]string{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-store"}},
			Body:       ui,
		}
		out, errOut := json.Marshal(resp)
		if errOut != nil {
			return nil, fmt.Errorf("marshal ui: %w", errOut)
		}
		return okEnvelopeJSON(string(out))
	}
	// Strip the plugin prefix CPA may include.
	path := req.Path
	for _, prefix := range []string{
		"/v0/resource/plugins/manager-key-pro",
		"/v0/management/plugins/manager-key-pro",
		"/plugins/manager-key-pro",
		"/manager-key-pro",
	} {
		if strings.HasPrefix(path, prefix) {
			path = strings.TrimPrefix(path, prefix)
			break
		}
	}
	if path == "" {
		path = "/"
	}
	method := strings.ToUpper(req.Method)
	log.Printf("[mkp] management %s %s", method, path)

	switch {
	// ---- Keys ----
	case method == "GET" && path == "/keys":
		return mgmtListKeys()
	case method == "POST" && path == "/keys":
		return mgmtCreateKey(req.Body)
	case method == "GET" && path == "/keys/detail":
		return mgmtGetKey(queryVal(req, "id"))
	case method == "DELETE" && path == "/keys":
		return mgmtDeleteKey(queryVal(req, "id"))
	case method == "POST" && path == "/keys/renew":
		return mgmtRenewKey(bodyStr(req, "id"), req.Body)
	case method == "POST" && path == "/keys/quota":
		return mgmtSwitchQuota(bodyStr(req, "id"), req.Body)
	case method == "POST" && path == "/keys/update":
		return mgmtUpdateKey(req.Body)
	case method == "POST" && path == "/keys/reveal":
		return mgmtRevealKey(bodyStr(req, "id"))
	case path == "/check/state":
		// The page that called this is gone. Its replacement is GET /v1/key/check on
		// the portal, which answers the same question with the same proof (the key
		// itself) but from a listener that also accepts POST.
		return mgmtMovedToUserPage()
	case method == "GET" && path == "/keys/state":
		// Normalized per-key view: the UI renders these fields, it does not
		// recompute quota from raw columns.
		return mgmtKeyDetail(queryVal(req, "id"))
	case method == "GET" && path == "/keys/packages":
		return mgmtListKeyPackages(req)
	case method == "POST" && path == "/keys/packages":
		return mgmtCreateKeyPackage(req)
	case method == "POST" && path == "/keys/packages/update":
		return mgmtUpdateKeyPackage(req)
	case method == "DELETE" && path == "/keys/packages":
		return mgmtDeleteKeyPackage(req)
	case method == "GET" && path == "/keys/packages/options":
		return mgmtPackageOptions()
	case method == "POST" && path == "/keys/packages/group-priority":
		return mgmtSetGroupPriority(req)
	case method == "GET" && path == "/keys/bindings":
		return mgmtListBindings(queryVal(req, "key_id"))
	case method == "POST" && path == "/keys/bindings":
		return mgmtSetBindings(req.Body, queryVal(req, "force") == "1")

	// ---- Pricing sync & base catalog ----
	case method == "POST" && path == "/pricing/sync":
		return mgmtPricingSync()
	case method == "GET" && path == "/pricing/multipliers":
		return mgmtListMultipliers()
	case method == "POST" && path == "/pricing/multipliers":
		return mgmtPutMultiplier(req.Body)
	case method == "DELETE" && path == "/pricing/multipliers":
		return mgmtDeleteMultiplier(queryVal(req, "scope"), queryVal(req, "scope_id"))
	case method == "GET" && path == "/pricing/base":
		return mgmtPricingBase(queryVal(req, "model"), req)
	case method == "GET" && path == "/pricing/unpriced":
		return mgmtPricingUnpriced()
	case method == "GET" && path == "/pricing/effective":
		return mgmtPricingEffective(req)

	// ---- Upstream account catalog ----
	case method == "GET" && path == "/catalog/accounts":
		return mgmtCatalogAccounts(queryVal(req, "provider"))
	case method == "GET" && path == "/catalog/models":
		return mgmtCatalogModels()
	case method == "GET" && path == "/catalog/providers":
		return mgmtCatalogProviders()
	case method == "GET" && path == "/cpa/auths":
		return mgmtCPAAuths()
	case method == "POST" && path == "/cpa/sync":
		return mgmtCPASync()
	case method == "GET" && path == "/cpa/models":
		return mgmtCPAModels()
	case method == "GET" && path == "/usage/analytics":
		return mgmtUsageAnalytics(req)

	// ---- Users ----
	case method == "GET" && path == "/users":
		return mgmtListUsers(req)
	case method == "POST" && path == "/users":
		return mgmtCreateUser(req.Body)
	case method == "GET" && path == "/users/detail":
		return mgmtGetUser(queryVal(req, "id"))
	case method == "POST" && path == "/users/recharge":
		return mgmtRecharge(bodyStr(req, "user_id"), req.Body)
	case method == "GET" && path == "/users/ledger":
		return mgmtUserLedger(queryVal(req, "id"))
	case method == "POST" && path == "/users/status":
		return mgmtSetUserStatus(bodyStr(req, "id"), bodyStr(req, "status"))
	case method == "POST" && path == "/users/update":
		return mgmtUpdateUser(req.Body)
	case method == "GET" && path == "/users/sessions":
		return mgmtListUserSessions(queryVal(req, "user_id"))
	case method == "DELETE" && path == "/users/sessions":
		return mgmtDeleteUserSessions(queryVal(req, "user_id"))
	case method == "POST" && path == "/users/reset-password":
		return mgmtResetPassword(req.Body)

	// ---- Packages & orders ----
	case method == "GET" && path == "/packages":
		return mgmtListPackages()
	case method == "POST" && path == "/packages":
		return mgmtCreatePackage(req.Body)
	case method == "POST" && path == "/packages/update":
		return mgmtUpdatePackage(req.Body)
	case method == "POST" && path == "/packages/delete":
		return mgmtDeletePackage(bodyStr(req, "id"))
	case method == "GET" && path == "/orders":
		return mgmtListOrders()

	// ---- Data ----
	case method == "GET" && path == "/usage":
		return mgmtListUsage(req)
	case method == "GET" && path == "/stats":
		return mgmtStats()

	// ---- Pricing & FX ----
	case method == "GET" && path == "/pricing":
		return mgmtListPricing()
	case method == "POST" && path == "/pricing":
		return mgmtPutPricing(req.Body)
	case method == "DELETE" && path == "/pricing":
		return mgmtDeletePricing(req)
	case method == "GET" && path == "/fx":
		return mgmtGetFX()
	case method == "POST" && path == "/fx":
		return mgmtPutFX(req.Body)

	// ---- Referral ----
	case method == "GET" && path == "/referral/config":
		return mgmtGetReferralConfig()
	case method == "POST" && path == "/referral/config":
		return mgmtPutReferralConfig(req.Body)
	case method == "GET" && path == "/referral/report":
		return mgmtReferralReport()

	// ---- Logs & audit ----
	case method == "GET" && path == "/upstream/labels":
		return mgmtUpstreamLabels()
	case method == "POST" && path == "/upstream/labels":
		return mgmtSetUpstreamLabels(req.Body)
	case method == "GET" && path == "/logs":
		return mgmtListLogs(req)
	case method == "GET" && path == "/logs/attempts":
		return mgmtLogDetailWithAttempts(req)
	case method == "GET" && path == "/logs/orphans":
		return mgmtListOrphanUsage(req)
	case method == "GET" && path == "/logs/detail":
		return mgmtLogDetail(req)
	case method == "GET" && path == "/logs/config":
		return mgmtGetLogsConfig()
	case method == "POST" && path == "/logs/config":
		return mgmtPutLogsConfig(req.Body)
	case method == "PUT" && path == "/logs":
		return mgmtLogRedact(req)
	case method == "DELETE" && path == "/logs":
		return mgmtLogDelete(req)
	case method == "GET" && path == "/audit":
		return mgmtListAudit(req)

	// ---- Backup / restore / settings ----
	case method == "GET" && path == "/backup":
		return mgmtBackup()
	case method == "POST" && path == "/restore":
		return mgmtRestore(req.Body)
	case method == "GET" && path == "/settings":
		return mgmtGetSettings()
	case method == "POST" && path == "/settings":
		return mgmtPutSettings(req.Body)
	case method == "GET" && path == "/portal/status":
		return mgmtPortalStatus()
	case method == "POST" && path == "/portal/tunnel":
		return mgmtPortalTunnel(req.Body)

	default:
		return mgmtJSON(http.StatusNotFound, map[string]string{"error": "route not found", "path": path})
	}
}

// queryVal returns the first value for key in the request query string, or "".
// Used to pass record IDs without :id path params (rejected by CPA's normalizer).
func queryVal(req managementRequest, key string) string {
	if vals := req.Query[key]; len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// bodyStr decodes the request body as a JSON object and returns the field named
// by key as a string. Returns "" when missing.
func bodyStr(req managementRequest, key string) string {
	var obj map[string]any
	if err := json.Unmarshal(req.Body, &obj); err != nil {
		return ""
	}
	if v, ok := obj[key]; ok {
		switch val := v.(type) {
		case string:
			return val
		case float64:
			return fmt.Sprintf("%.0f", val)
		case bool:
			if val {
				return "true"
			}
			return "false"
		}
	}
	return ""
}

// isCheckPagePath reports whether a request is for the retired check page, under any
// of the prefixes CPA may hand us.
func isCheckPagePath(path string) bool {
	return strings.HasSuffix(path, "/check.html")
}

// mgmtMovedToUserPage sends a browser to the user page and tells a script where to
// look. 301 is right: the move is permanent, and the old path will not come back.
//
// When the operator has not configured a public address there is nothing truthful to
// redirect to, so it answers 410 with the reason instead of pointing at a loopback
// address the visitor cannot reach.
func mgmtMovedToUserPage() ([]byte, error) {
	target := ""
	if app != nil {
		target = app.publicURL()
	}
	if target == "" {
		return mgmtJSON(http.StatusGone, map[string]string{
			"error": "trang kiểm tra key đã chuyển sang trang người dùng của plugin; " +
				"admin cần đặt portal_public_url hoặc bật tunnel để có địa chỉ công khai",
		})
	}
	resp := managementResponse{
		StatusCode: http.StatusMovedPermanently,
		Headers: map[string][]string{
			"Location":      {target},
			"Cache-Control": {"no-store"},
			"Content-Type":  {"application/json"},
		},
		Body: []byte(`{"moved_to":` + strconv.Quote(target) + `}`),
	}
	out, errOut := json.Marshal(resp)
	if errOut != nil {
		return nil, fmt.Errorf("marshal redirect: %w", errOut)
	}
	return okEnvelopeJSON(string(out))
}

func mgmtJSON(status int, body any) ([]byte, error) {
	raw, errMarshal := json.Marshal(body)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal body: %w", errMarshal)
	}
	resp := managementResponse{
		StatusCode: status,
		Headers:    map[string][]string{"Content-Type": {"application/json"}},
		Body:       raw,
	}
	out, errOut := json.Marshal(resp)
	if errOut != nil {
		return nil, fmt.Errorf("marshal response: %w", errOut)
	}
	return okEnvelopeJSON(string(out))
}

// mgmtBinary returns a non-JSON response (used for the DB backup download).
func mgmtBinary(status int, contentType string, body []byte) ([]byte, error) {
	resp := managementResponse{
		StatusCode: status,
		Headers: map[string][]string{
			"Content-Type":        {contentType},
			"Content-Disposition": {"attachment; filename=manager-key-pro-backup.db"},
		},
		Body: body,
	}
	out, errOut := json.Marshal(resp)
	if errOut != nil {
		return nil, fmt.Errorf("marshal response: %w", errOut)
	}
	return okEnvelopeJSON(string(out))
}

// ---- Keys handlers ----

func mgmtListKeys() ([]byte, error) {
	rows, errQuery := app.db.SQL().Query(`
		SELECT id, user_id, prefix, COALESCE(last4,''), name, status, quota_kind, quota_scope,
			quota_amount, quota_used, expires_at, overflow_to_wallet, rpm,
			plan_type, COALESCE(window_hours,0),
			COALESCE(period_start,0), COALESCE(period_end,0),
			created_at, COALESCE(last_used_at,0)
		FROM keys ORDER BY created_at DESC LIMIT 500`)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		ID               string `json:"id"`
		UserID           string `json:"user_id"`
		Prefix           string `json:"prefix"`
		Last4            string `json:"-"`
		Masked           string `json:"masked"`
		Name             string `json:"name"`
		Status           string `json:"status"`
		QuotaKind        string `json:"quota_kind"`
		QuotaScope       string `json:"quota_scope"`
		QuotaAmount      int64  `json:"quota_amount"`
		QuotaUsed        int64  `json:"quota_used"`
		ExpiresAt        int64  `json:"expires_at"`
		OverflowToWallet int    `json:"overflow_to_wallet"`
		RPM              int    `json:"rpm"`
		PlanType         string `json:"plan_type"`
		WindowHours      int64  `json:"window_hours"`
		PeriodStart      int64  `json:"period_start"`
		PeriodEnd        int64  `json:"period_end"`
		CreatedAt        int64  `json:"created_at"`
		LastUsedAt       int64  `json:"last_used_at"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.ID, &r.UserID, &r.Prefix, &r.Last4, &r.Name, &r.Status,
			&r.QuotaKind, &r.QuotaScope, &r.QuotaAmount, &r.QuotaUsed, &r.ExpiresAt,
			&r.OverflowToWallet, &r.RPM, &r.PlanType, &r.WindowHours,
			&r.PeriodStart, &r.PeriodEnd, &r.CreatedAt, &r.LastUsedAt); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		r.Masked = crypto.Mask(r.Prefix, r.Last4)
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"keys": out})
}

func mgmtGetKey(id string) ([]byte, error) {
	k, errKey := app.db.Keys().ByID(id)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	bindings, _ := scheduler.ListBindings(app.db, k.ID)
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": k.ID, "user_id": k.UserID, "prefix": k.Prefix, "name": k.Name,
		"status": k.Status, "quota_kind": k.QuotaKind, "quota_scope": k.QuotaScope,
		"quota_amount": k.QuotaAmount, "quota_used": k.QuotaUsed,
		"plan_type": k.PlanType, "window_hours": k.WindowHours,
		"period_start": k.PeriodStart, "period_end": k.PeriodEnd,
		"expires_at": k.ExpiresAt, "overflow_to_wallet": k.OverflowToWallet,
		"rpm": k.RPM, "allowed_models": k.AllowedModels,
		"allowed_providers": k.AllowedProviders, "ip_allowlist": k.IPAllowlist,
		"log_mode": k.LogMode, "bindings": bindings,
		"created_at": k.CreatedAt, "last_used_at": k.LastUsedAt,
	})
}

type createKeyBody struct {
	UserID      string   `json:"user_id"`
	PackageID   string   `json:"package_id"`
	Name        string   `json:"name"`
	QuotaKind   string   `json:"quota_kind"`
	QuotaScope  string   `json:"quota_scope"`
	QuotaAmount int64    `json:"quota_amount"`
	PlanType    string   `json:"plan_type"`
	WindowHours int64    `json:"window_hours"`
	ExpiresAt   int64    `json:"expires_at"`
	RPM         int      `json:"rpm"`
	Models      []string `json:"allowed_models"`
	Providers   []string `json:"allowed_providers"`
	IPAllowlist []string `json:"ip_allowlist"`
	Overflow    bool     `json:"overflow_to_wallet"`
	// Quota theo model mới: MỘT loại tổng + N dòng hạn mức. Có Lines thì các
	// cột kind/scope/amount phía trên bị bỏ qua — chúng chỉ còn là đường lùi
	// cho portal mua gói cũ.
	Mode  string          `json:"quota_mode"` // lifetime | rolling
	Lines []createKeyLine `json:"lines"`
}

// createKeyLine là một dòng hạn mức của form tạo key. Đặt cạnh body để cùng
// đọc được với lineBody của /keys/packages.
type createKeyLine struct {
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
	PeriodHours int64  `json:"period_hours"`
	Unlimited   bool   `json:"unlimited"`
}

// keyLinesToWindows chuẩn hoá các dòng của form tạo key thành GroupWindow.
// Trả nil,nil khi form không khai dòng nào (đường cũ vẫn chạy như trước).
func keyLinesToWindows(raw []createKeyLine, mode string) ([]store.GroupWindow, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if mode != store.QuotaModeLifetime && mode != store.QuotaModeRolling {
		return nil, fmt.Errorf("chọn một loại tổng: trọn đời hoặc hồi theo thời gian")
	}
	windows := make([]store.GroupWindow, 0, len(raw))
	for i, line := range raw {
		switch line.Dimension {
		case store.DimensionCredit, store.DimensionToken, store.DimensionRequest:
		default:
			return nil, fmt.Errorf("dòng %d: đơn vị %q không hợp lệ", i+1, line.Dimension)
		}
		if mode == store.QuotaModeRolling && line.PeriodHours <= 0 {
			return nil, fmt.Errorf("dòng %d: gói hồi theo thời gian thì mỗi dòng phải có chu kỳ (số giờ)", i+1)
		}
		total := line.TotalAmount
		if line.Unlimited {
			total = nil
		} else if total == nil {
			return nil, fmt.Errorf("dòng %d: nhập hạn mức (bỏ trống ô hạn mức = không giới hạn)", i+1)
		}
		period := line.PeriodHours
		if mode == store.QuotaModeLifetime {
			period = 0 // trọn đời không có chu kỳ; giữ lại sẽ nhìn như rolling
		}
		windows = append(windows, store.GroupWindow{
			QuotaMode:   mode,
			Dimension:   line.Dimension,
			TotalAmount: total,
			WindowHours: period,
		})
	}
	return windows, nil
}

func mgmtCreateKey(body []byte) ([]byte, error) {
	var in createKeyBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	// Key KHÔNG bắt buộc phải có owner: bỏ trống user thì key thuộc về user hệ
	// thống và vẫn hoạt động bình thường (gate/quota/log như key thường). Muốn
	// chuyển cho ai đó thì sửa "User sở hữu" ở trang chi tiết — transfer sẵn.
	if in.UserID == "" {
		sys, errSys := EnsureSystemUser(app.db)
		if errSys != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "tạo user hệ thống: " + errSys.Error()})
		}
		in.UserID = sys.ID
	}
	if _, errUser := app.db.Users().ByID(in.UserID); errUser != nil {
		return mgmtJSON(http.StatusNotFound, map[string]string{"error": "user not found"})
	}

	// When a package is supplied, apply its quota spec to the new key.
	if in.PackageID != "" {
		pkg, errPkg := app.db.Packages().ByID(in.PackageID)
		if errPkg != nil {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package not found"})
		}
		in.QuotaKind = pkg.QuotaKind
		in.QuotaScope = pkg.QuotaScope
		in.QuotaAmount = pkg.QuotaAmount
		in.PlanType = pkg.PlanType
		in.WindowHours = pkg.WindowHours
		if pkg.DurationDays > 0 {
			in.ExpiresAt = store.Now() + pkg.DurationDays*24*60*60*1000
		} else {
			in.ExpiresAt = -1
		}
		in.RPM = pkg.RPM
		if len(pkg.ModelsJSON) > 2 {
			_ = json.Unmarshal([]byte(pkg.ModelsJSON), &in.Models)
		}
		if in.Name == "" {
			in.Name = pkg.Name
		}
	}

	if in.QuotaKind == "" {
		in.QuotaKind = "token"
	}
	if in.QuotaScope == "" {
		in.QuotaScope = "lifetime"
	}
	if in.QuotaAmount <= 0 {
		in.QuotaAmount = 1000
	}
	if in.ExpiresAt == 0 {
		in.ExpiresAt = -1
	}
	if in.RPM <= 0 {
		in.RPM = 60
	}
	if in.Name == "" {
		in.Name = "API Key"
	}

	if in.PlanType == "windowed" && in.WindowHours > 0 && in.QuotaScope == "lifetime" {
		in.QuotaScope = "day" // custom window needs a cyclic scope
	}
	k, plain, errIssue := issue.Key(app.db, app.secretKey, in.UserID, issue.Spec{
		Name: in.Name, QuotaKind: in.QuotaKind, QuotaScope: in.QuotaScope,
		QuotaAmount: in.QuotaAmount, PlanType: in.PlanType, WindowHours: in.WindowHours,
		ExpiresAt: in.ExpiresAt, RPM: in.RPM,
		Models: in.Models, PackageID: in.PackageID,
	}, "admin")
	if errIssue != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errIssue.Error()})
	}
	// Quota nhiều dòng của form tạo key: thay nhóm một dòng mà attachQuota vừa
	// dựng bằng đúng các dòng admin khai. Chạy TRƯỚC SetOverflow để một key hỏng
	// quota không bao giờ ở trạng thái "đã bật tràn ví".
	if len(in.Lines) > 0 {
		windows, errLines := keyLinesToWindows(in.Lines, in.Mode)
		if errLines != nil {
			// Key đã tạo nhưng quota sai ý admin — xoá key này đi, báo lỗi rõ:
			// tạo lại rẻ hơn là để một key với hạn mức không phải cái ai cũng muốn.
			if errDel := app.db.Keys().Delete(k.ID); errDel != nil {
				log.Printf("[mkp] rollback key after bad lines: %v", errDel)
			}
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errLines.Error()})
		}
		if len(windows) > 0 {
			// Gỡ nhóm một dòng mặc định rồi dựng nhóm theo khai báo.
			if errDrop := dropDefaultIssueGroup(app.db, k.ID); errDrop != nil {
				log.Printf("[mkp] drop default group: %v", errDrop)
			}
			if _, errGroup := app.db.PackageGroups().CreateGroup(store.CreateGroupInput{
				KeyID: k.ID, UserID: k.UserID, PackageID: in.PackageID,
				Label: in.Name, QuotaMode: in.Mode, Windows: windows, CreatedBy: "admin",
			}); errGroup != nil {
				if errDel := app.db.Keys().Delete(k.ID); errDel != nil {
					log.Printf("[mkp] rollback key after group error: %v", errDel)
				}
				return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errGroup.Error()})
			}
		}
	}
	if in.Overflow {
		if errOverflow := app.db.Keys().SetOverflow(k.ID, true); errOverflow != nil {
			log.Printf("[mkp] set overflow: %v", errOverflow)
		}
	}
	if len(in.Providers) > 0 || len(in.IPAllowlist) > 0 {
		if errUpdate := app.db.Keys().SetAccess(k.ID, in.Providers, in.IPAllowlist); errUpdate != nil {
			log.Printf("[mkp] set access: %v", errUpdate)
		}
	}
	return mgmtJSON(http.StatusCreated, map[string]any{
		"id": k.ID, "user_id": k.UserID, "name": k.Name,
		"prefix": k.Prefix, "plain_key": plain,
		"quota_kind": k.QuotaKind, "quota_amount": k.QuotaAmount,
		"plan_type": k.PlanType, "window_hours": k.WindowHours,
		"expires_at": k.ExpiresAt,
	})
}

// dropDefaultIssueGroup retires the single-line group that attachQuota created
// for the fresh key. Status 'removed' keeps the rows: reservations and
// usage_records point at these ids, so a hard delete would orphan them. A key
// issued seconds ago has neither, but the cheap status flip is correct for both
// worlds.
func dropDefaultIssueGroup(db *store.DB, keyID string) error {
	groups, errList := db.PackageGroups().ListGroups(keyID)
	if errList != nil {
		return errList
	}
	for _, g := range groups {
		for _, pkg := range g.Members {
			if errSet := db.KeyPackages().SetStatus(pkg.ID, store.PackageRemoved); errSet != nil {
				return errSet
			}
		}
	}
	return nil
}

func mgmtDeleteKey(id string) ([]byte, error) {
	if errDel := app.db.Keys().Delete(id); errDel != nil {
		if store.IsNotFound(errDel) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errDel.Error()})
	}
	audit("admin", "key.delete", id, "", "{}")
	return mgmtJSON(http.StatusOK, map[string]string{"status": "deleted", "id": id})
}

type renewBody struct {
	AddQuota   int64 `json:"add_quota"`
	ExtendDays int   `json:"extend_days"`
	SetExpires int64 `json:"set_expires_at"` // absolute epoch ms; 0 = ignore
}

func mgmtRenewKey(id string, body []byte) ([]byte, error) {
	var in renewBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	k, errKey := app.db.Keys().ByID(id)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	newAmount := k.QuotaAmount + in.AddQuota
	newExpires := k.ExpiresAt
	if in.SetExpires != 0 {
		newExpires = in.SetExpires
	} else if in.ExtendDays > 0 {
		base := k.ExpiresAt
		if base < 0 || base < store.Now() {
			base = store.Now()
		}
		newExpires = base + int64(in.ExtendDays)*24*60*60*1000
	}
	if _, errExec := app.db.SQL().Exec(
		`UPDATE keys SET quota_amount = ?, expires_at = ?, status = 'active', updated_at = ? WHERE id = ?`,
		newAmount, newExpires, store.Now(), id); errExec != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errExec.Error()})
	}
	quotaHistory(id, "renew",
		fmt.Sprintf(`{"quota_amount":%d,"expires_at":%d}`, k.QuotaAmount, k.ExpiresAt),
		fmt.Sprintf(`{"quota_amount":%d,"expires_at":%d}`, newAmount, newExpires), "admin")
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": id, "quota_amount": newAmount, "expires_at": newExpires,
	})
}

// mgmtSwitchQuota is retired. It used to rewrite the quota columns on the keys
// table, which are frozen: nothing reads them, so the call would report success
// while the enforced quota stayed exactly as it was. A caller with an old script
// deserves to be told that rather than to be silently ignored.
//
// The replacement is per-package: POST /keys/packages to assign, and
// POST /keys/packages/update for replenish / reset / priority / extend.
func mgmtSwitchQuota(id string, body []byte) ([]byte, error) {
	return mgmtJSON(http.StatusGone, map[string]string{
		"error":  "quota is managed per package now; use /keys/packages and /keys/packages/update",
		"key_id": id,
	})
}

func quotaHistory(keyID, action, beforeJSON, afterJSON, actor string) {
	if _, errHist := app.db.SQL().Exec(
		`INSERT INTO key_quota_history (key_id, action, before_json, after_json, actor, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`, keyID, action, beforeJSON, afterJSON, actor, store.Now()); errHist != nil {
		log.Printf("[mkp] quota history: %v", errHist)
	}
}

func audit(actor, action, keyID, userID, detail string) {
	if _, errAudit := app.db.SQL().Exec(
		`INSERT INTO audit_log (user_id, key_id, actor, action, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		nullStr(userID), nullStr(keyID), actor, action, detail, store.Now()); errAudit != nil {
		log.Printf("[mkp] audit %s: %v", action, errAudit)
	}
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- Users handlers ----

func mgmtListUsers(req managementRequest) ([]byte, error) {
	q := strings.TrimSpace(queryVal(req, "q"))
	status := queryVal(req, "status")
	role := queryVal(req, "role")
	page, errPage := strconv.Atoi(queryVal(req, "page"))
	if errPage != nil || page <= 0 {
		page = 1
	}
	pageSize, errSize := strconv.Atoi(queryVal(req, "page_size"))
	if errSize != nil || pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	where, args := []string{"1=1"}, []any{}
	if q != "" {
		where = append(where, "(username LIKE ? OR COALESCE(telegram_id,'') LIKE ? OR id LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	if role != "" {
		where = append(where, "role = ?")
		args = append(args, role)
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if errCount := app.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE `+cond, args...).Scan(&total); errCount != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errCount.Error()})
	}
	rows, errQuery := app.db.SQL().Query(`
		SELECT id, username, COALESCE(telegram_id,''), role, status, balance,
			wallet_mode, credit_limit, referral_code, created_at, COALESCE(last_login_at,0),
			COALESCE(referred_by,'')
		FROM users WHERE `+cond+` ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		append(args, pageSize, (page-1)*pageSize)...)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		ID           string `json:"id"`
		Username     string `json:"username"`
		TelegramID   string `json:"telegram_id"`
		Role         string `json:"role"`
		Status       string `json:"status"`
		Balance      int64  `json:"balance"`
		WalletMode   string `json:"wallet_mode"`
		CreditLimit  int64  `json:"credit_limit"`
		ReferralCode string `json:"referral_code"`
		CreatedAt    int64  `json:"created_at"`
		LastLoginAt  int64  `json:"last_login_at"`
		ReferredBy   string `json:"referred_by"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.ID, &r.Username, &r.TelegramID, &r.Role, &r.Status,
			&r.Balance, &r.WalletMode, &r.CreditLimit, &r.ReferralCode,
			&r.CreatedAt, &r.LastLoginAt, &r.ReferredBy); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"users": out, "total": total, "page": page, "page_size": pageSize,
	})
}

func mgmtGetUser(id string) ([]byte, error) {
	u, errUser := app.db.Users().ByID(id)
	if errUser != nil {
		if store.IsNotFound(errUser) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "user not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUser.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": u.ID, "username": u.Username, "telegram_id": u.TelegramID,
		"role": u.Role, "status": u.Status, "balance": u.Balance,
		"wallet_mode": u.WalletMode, "credit_limit": u.CreditLimit,
		"referral_code": u.ReferralCode, "referred_by": u.ReferredBy,
		"created_at": u.CreatedAt, "last_login_at": u.LastLoginAt,
	})
}

type createUserBody struct {
	Username string `json:"username"`
	Password string `json:"password"` // plaintext; hashed with argon2id
	Role     string `json:"role"`
}

func mgmtCreateUser(body []byte) ([]byte, error) {
	var in createUserBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Username == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "username required"})
	}
	if in.Role == "" {
		in.Role = "user"
	}
	hash := ""
	if in.Password != "" {
		// argon2id, the same format the portal verifies. A bare sha256 hex here
		// produced accounts nobody could log in with: portal.verifyPassword parses
		// the six-part argon2id encoding and a hex digest has no '$' at all.
		hash = argon2Hash(in.Password)
	}
	u, errCreate := app.db.Users().Create(in.Username, hash, "", in.Role)
	if errCreate != nil {
		if errCreate == store.ErrDuplicate {
			return mgmtJSON(http.StatusConflict, map[string]string{"error": "username taken"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errCreate.Error()})
	}
	audit("admin", "user.create", "", u.ID, fmt.Sprintf(`{"username":%q}`, u.Username))
	return mgmtJSON(http.StatusCreated, map[string]any{
		"id": u.ID, "username": u.Username, "role": u.Role,
		"referral_code": u.ReferralCode, "balance": u.Balance,
	})
}

type rechargeBody struct {
	Amount  int64  `json:"amount"`  // micro-credit, signed
	Reason  string `json:"reason"`  // default recharge
	Channel string `json:"channel"` // dashboard|telegram|system
	RefID   string `json:"ref_id"`
}

func mgmtRecharge(userID string, body []byte) ([]byte, error) {
	var in rechargeBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Amount == 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "amount required"})
	}
	if in.Reason == "" {
		in.Reason = store.ReasonRecharge
	}
	if in.Channel == "" {
		in.Channel = "dashboard"
	}
	after, errAdj := app.db.Users().AdjustBalance(userID, in.Amount, in.Reason, in.RefID, in.Channel, "")
	if errAdj != nil {
		if errAdj == store.ErrNotFound {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "user not found"})
		}
		if errAdj == store.ErrInsufficientBalance {
			return mgmtJSON(http.StatusPaymentRequired, map[string]string{"error": "insufficient balance"})
		}
		if errAdj == store.ErrDuplicate {
			return mgmtJSON(http.StatusConflict, map[string]string{"error": "duplicate ref_id"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errAdj.Error()})
	}
	audit("admin", "wallet.recharge", "", userID, fmt.Sprintf(`{"amount":%d,"channel":%q}`, in.Amount, in.Channel))
	// Pay referral rewards when this is a real recharge.
	if in.Reason == store.ReasonRecharge && in.Amount > 0 {
		referralOnRecharge(userID, in.Amount, in.RefID)
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"user_id": userID, "delta": in.Amount, "balance_after": after,
	})
}

func mgmtUserLedger(id string) ([]byte, error) {
	rows, errQuery := app.db.SQL().Query(`
		SELECT id, delta, reason, COALESCE(channel,''), balance_after, created_at, COALESCE(key_id,'')
		FROM credit_ledger WHERE user_id = ? ORDER BY created_at DESC LIMIT 200`, id)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type entry struct {
		ID           int64  `json:"id"`
		Delta        int64  `json:"delta"`
		Reason       string `json:"reason"`
		Channel      string `json:"channel"`
		BalanceAfter int64  `json:"balance_after"`
		CreatedAt    int64  `json:"created_at"`
		KeyID        string `json:"key_id"`
	}
	var ledger []entry
	for rows.Next() {
		var e entry
		if errScan := rows.Scan(&e.ID, &e.Delta, &e.Reason, &e.Channel, &e.BalanceAfter, &e.CreatedAt, &e.KeyID); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		ledger = append(ledger, e)
	}
	if ledger == nil {
		ledger = []entry{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"user_id": id, "ledger": ledger})
}

func mgmtSetUserStatus(id, status string) ([]byte, error) {
	switch status {
	case "active", "pending", "disabled", "banned":
	default:
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid status"})
	}
	if errStatus := app.db.Users().SetStatus(id, status); errStatus != nil {
		if store.IsNotFound(errStatus) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "user not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errStatus.Error()})
	}
	audit("admin", "user.status", "", id, fmt.Sprintf(`{"status":%q}`, status))
	return mgmtJSON(http.StatusOK, map[string]string{"id": id, "status": status})
}

// ---- Packages & orders handlers ----

func mgmtListPackages() ([]byte, error) {
	pkgs, errList := app.db.Packages().List(true)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	type windowView struct {
		WindowHours int64  `json:"window_hours"`
		Dimension   string `json:"dimension"`
		TotalAmount *int64 `json:"total_amount"`
	}
	type view struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		QuotaKind   string `json:"quota_kind"`
		QuotaScope  string `json:"quota_scope"`
		QuotaAmount int64  `json:"quota_amount"`
		PlanType    string `json:"plan_type"`
		// QuotaMode is the plan's single total kind (lifetime | rolling). The
		// form picks one of the two, and windows[] are the sub-quota lines inside
		// that choice.
		QuotaMode    string       `json:"quota_mode"`
		WindowHours  int64        `json:"window_hours"`
		DurationDays int64        `json:"duration_days"`
		PriceCredit  int64        `json:"price_credit"`
		Models       []string     `json:"allowed_models"`
		RPM          int          `json:"rpm"`
		Visible      bool         `json:"visible"`
		CreatedAt    int64        `json:"created_at"`
		Windows      []windowView `json:"windows"`
	}
	var out []view
	for _, p := range pkgs {
		var models []string
		_ = json.Unmarshal([]byte(p.ModelsJSON), &models)
		var windows []windowView
		if declared, errWindows := app.db.PackageWindows().ListByPackage(p.ID); errWindows == nil {
			for _, w := range declared {
				windows = append(windows, windowView{
					WindowHours: w.WindowHours, Dimension: w.Dimension, TotalAmount: w.TotalAmount})
			}
		}
		if windows == nil {
			windows = []windowView{}
		}
		out = append(out, view{p.ID, p.Name, p.Description, p.QuotaKind, p.QuotaScope,
			p.QuotaAmount, p.PlanType, p.QuotaMode, p.WindowHours, p.DurationDays,
			p.PriceCredit, models, p.RPM, p.Visible, p.CreatedAt, windows})
	}
	if out == nil {
		out = []view{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"packages": out})
}

type packageBody struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	QuotaKind   string `json:"quota_kind"`
	QuotaScope  string `json:"quota_scope"`
	QuotaAmount int64  `json:"quota_amount"`
	PlanType    string `json:"plan_type"`
	// QuotaMode is the one total kind the form picked: "lifetime" or "rolling".
	// Left empty it is derived from plan_type/quota_scope, so the older form
	// still creates a coherent plan.
	QuotaMode    string   `json:"quota_mode"`
	WindowHours  int64    `json:"window_hours"`
	DurationDays int64    `json:"duration_days"`
	PriceCredit  int64    `json:"price_credit"`
	Models       []string `json:"allowed_models"`
	RPM          int      `json:"rpm"`
	Visible      *bool    `json:"visible"`
	// Windows are the plan's sub-quota lines, declared together: each one an
	// allowance in one unit over one period. A non-empty list replaces the single
	// quota_kind/window_hours shape. Whichever line runs out first stops the
	// request; a line with no total_amount is unlimited.
	Windows []windowBody `json:"windows"`
}

type windowBody struct {
	WindowHours int64  `json:"window_hours"`
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
}

func (b packageBody) toInput() store.CreatePackageInput {
	visible := true
	if b.Visible != nil {
		visible = *b.Visible
	}
	return store.CreatePackageInput{
		Name: b.Name, Description: b.Description, QuotaKind: b.QuotaKind,
		QuotaScope: b.QuotaScope, QuotaAmount: b.QuotaAmount,
		PlanType: b.PlanType, QuotaMode: b.QuotaMode, WindowHours: b.WindowHours,
		DurationDays: b.DurationDays, PriceCredit: b.PriceCredit,
		Models: b.Models, RPM: b.RPM, Visible: visible,
	}
}

func mgmtCreatePackage(body []byte) ([]byte, error) {
	var in packageBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	pkg, errCreate := app.db.Packages().Create(in.toInput())
	if errCreate != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errCreate.Error()})
	}
	if errWindows := savePlanWindows(pkg.ID, in.Windows); errWindows != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errWindows.Error()})
	}
	audit("admin", "package.create", "", "", fmt.Sprintf(`{"name":%q,"price_credit":%d}`, pkg.Name, pkg.PriceCredit))
	return mgmtJSON(http.StatusCreated, map[string]any{"id": pkg.ID, "name": pkg.Name})
}

// savePlanWindows persists a plan's sub-quota lines; nil leaves them alone and an
// empty list clears them (back to the single-shape plan).
func savePlanWindows(packageID string, windows []windowBody) error {
	if windows == nil {
		return nil
	}
	rows := make([]store.PackageWindow, 0, len(windows))
	for _, w := range windows {
		rows = append(rows, store.PackageWindow{
			PackageID: packageID, WindowHours: w.WindowHours,
			Dimension: w.Dimension, TotalAmount: w.TotalAmount,
		})
	}
	if len(rows) == 0 {
		return app.db.PackageWindows().ReplaceWindows(packageID, nil)
	}
	return app.db.PackageWindows().ReplaceWindows(packageID, rows)
}

func mgmtUpdatePackage(body []byte) ([]byte, error) {
	var in packageBody
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.ID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	pkg, errUpdate := app.db.Packages().Update(in.ID, in.toInput())
	if errUpdate != nil {
		if store.IsNotFound(errUpdate) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUpdate.Error()})
	}
	if errWindows := savePlanWindows(pkg.ID, in.Windows); errWindows != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errWindows.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"id": pkg.ID, "name": pkg.Name})
}

func mgmtDeletePackage(id string) ([]byte, error) {
	if errDel := app.db.Packages().Delete(id); errDel != nil {
		if store.IsNotFound(errDel) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errDel.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]string{"status": "deleted", "id": id})
}

func mgmtListOrders() ([]byte, error) {
	rows, errQuery := app.db.SQL().Query(`
		SELECT o.id, o.user_id, COALESCE(u.username,''), o.package_id, COALESCE(p.name,''),
			COALESCE(o.key_id,''), o.kind, o.price_credit, o.status, o.created_at
		FROM orders o
		LEFT JOIN users u ON u.id = o.user_id
		LEFT JOIN packages p ON p.id = o.package_id
		ORDER BY o.created_at DESC LIMIT 200`)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		ID          string `json:"id"`
		UserID      string `json:"user_id"`
		Username    string `json:"username"`
		PackageID   string `json:"package_id"`
		PackageName string `json:"package_name"`
		KeyID       string `json:"key_id"`
		Kind        string `json:"kind"`
		PriceCredit int64  `json:"price_credit"`
		Status      string `json:"status"`
		CreatedAt   int64  `json:"created_at"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.ID, &r.UserID, &r.Username, &r.PackageID, &r.PackageName,
			&r.KeyID, &r.Kind, &r.PriceCredit, &r.Status, &r.CreatedAt); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"orders": out})
}

// mgmtRevealKey decrypts one key so the admin can copy it again. The plaintext
// is never stored: it is decrypted on demand from key_cipher/key_nonce with the
// configured encryption_key. Every reveal is written to the audit log.
func mgmtRevealKey(id string) ([]byte, error) {
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id is required"})
	}
	key, errKey := app.db.Keys().ByID(id)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	plain, errDec := crypto.DecryptKey(key.KeyCipher, key.KeyNonce, app.secretKey)
	if errDec != nil {
		return mgmtJSON(http.StatusConflict, map[string]string{
			"error": "không giải mã được key — encryption_key hiện tại khác lúc tạo key",
		})
	}
	audit("admin", "key.reveal", key.ID, key.UserID, "{}")
	return mgmtJSON(http.StatusOK, map[string]any{"id": key.ID, "key": plain})
}

// ---- Data handlers ----

func mgmtListUsage(req managementRequest) ([]byte, error) {
	where := ""
	args := []any{}
	if keyID := queryVal(req, "key_id"); keyID != "" {
		where += " AND key_id = ?"
		args = append(args, keyID)
	}
	if userID := queryVal(req, "user_id"); userID != "" {
		where += " AND user_id = ?"
		args = append(args, userID)
	}
	rows, errQuery := app.db.SQL().Query(`
		SELECT id, key_id, user_id, COALESCE(provider,''), COALESCE(model,''),
			COALESCE(requested_name,''), COALESCE(upstream_account,''),
			input_tokens, output_tokens, cost, COALESCE(source,''), billed, status, created_at
		FROM usage_records WHERE 1=1`+where+` ORDER BY created_at DESC LIMIT 200`, args...)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		ID              int64  `json:"id"`
		KeyID           string `json:"key_id"`
		UserID          string `json:"user_id"`
		Provider        string `json:"provider"`
		Model           string `json:"model"`
		RequestedName   string `json:"requested_name"`
		UpstreamAccount string `json:"upstream_account"`
		InputTokens     int64  `json:"input_tokens"`
		OutputTokens    int64  `json:"output_tokens"`
		Cost            int64  `json:"cost"`
		Source          string `json:"source"`
		Billed          int    `json:"billed"`
		Status          string `json:"status"`
		CreatedAt       int64  `json:"created_at"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.ID, &r.KeyID, &r.UserID, &r.Provider, &r.Model,
			&r.RequestedName, &r.UpstreamAccount, &r.InputTokens, &r.OutputTokens,
			&r.Cost, &r.Source, &r.Billed, &r.Status, &r.CreatedAt); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"usage": out})
}

// mgmtStats: các con số của trang tổng quan.
//
// Bản trước lọc `WHERE billed = 1` cho MỌI con số, nên khi cờ billed bị ghi sai
// (xem chú thích ở billing/charge.go: hold nhiều cửa sổ settle xong vẫn để
// billed=0) trang tổng quan đứng im ở dữ liệu ngày cũ trong khi request thật
// vẫn chạy. Hai chuyện đó phải tách:
//
//   - "đã phục vụ" = mọi request CÓ TOKEN đi qua hệ thống. Đây là khối lượng
//     công việc, không phụ thuộc chuyện tính tiền thành hay không.
//   - "đã tính tiền" = hàng billed=1. Chênh lệch giữa hai số là điều admin cần
//     THẤY (request phục vụ mà không thu được), không phải điều bị ẩn đi.
func mgmtStats() ([]byte, error) {
	var totalCost, servedRequests, billedRequests, failedRequests int64
	var activeKeys, totalUsers, revenue, orderCount, pendingUsers int64
	var totalTokens, lastRequestAt int64

	// Request có token: một lượt gọi thật sự được upstream phục vụ.
	_ = app.db.SQL().QueryRow(`
		SELECT COUNT(1), COALESCE(SUM(input_tokens + output_tokens),0),
			COALESCE(SUM(cost),0), COALESCE(MAX(created_at),0)
		FROM usage_records WHERE input_tokens + output_tokens > 0`).
		Scan(&servedRequests, &totalTokens, &totalCost, &lastRequestAt)
	// Token cache: phần khối lượng upstream KHÔNG tính vào input chưa-cache.
	// Ô KPI thay "Request lỗ" (số lỗ vẫn ở thanh tỉ lệ của hero + bộ lọc
	// unbilled trang Log) bằng chỉ số này — nó cho biết bao nhiêu prompt đã đi
	// qua đường cache rẻ hơn, việc mà admin chủ động tối ưu được.
	var cachedTokens int64
	_ = app.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(cached_tokens + cache_creation_tokens + cache_read_tokens),0)
		FROM usage_records WHERE input_tokens + output_tokens > 0`).Scan(&cachedTokens)
	_ = app.db.SQL().QueryRow(`
		SELECT COUNT(1) FROM usage_records WHERE billed = 1`).Scan(&billedRequests)
	_ = app.db.SQL().QueryRow(`
		SELECT COUNT(1) FROM usage_records WHERE status = 'failed'`).Scan(&failedRequests)

	// Credit ƯỚC TÍNH chia theo nơi nó được trừ. Đây là con số đầu trang: tổng
	// giá trị công việc đã phục vụ, tính theo bảng giá đang áp.
	//
	// Vì sao không còn dùng "credit đang nợ user" (nạp − trừ): hệ thống giờ chạy
	// chủ yếu bằng hạn mức gói, ví chỉ là bậc cuối, nên hiệu số đó không nói lên
	// điều gì. Ba con số dưới đây cộng lại đúng bằng tổng ước tính.
	var costQuota, costWallet, costUnbilled int64
	_ = app.db.SQL().QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN billed = 1 AND source = 'key_quota' THEN cost ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN billed = 1 AND source = 'wallet'    THEN cost ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN billed = 0                          THEN cost ELSE 0 END), 0)
		FROM usage_records WHERE input_tokens + output_tokens > 0`).
		Scan(&costQuota, &costWallet, &costUnbilled)

	// Lý do một lượt đã phục vụ mà không thu được. Dòng "Cần xử lý" phải nói
	// được TỪNG nguyên nhân, không gộp thành một con số vô nghĩa.
	// Mỗi nguyên nhân kèm LẦN GẦN NHẤT nó xảy ra. Không có mốc thời gian thì admin
	// không phân biệt được "lỗi đang tiếp diễn" với "dữ liệu cũ đã sửa nguyên
	// nhân" — và sẽ nhìn thấy cùng một con số mãi mà tưởng chưa ai làm gì.
	type unbilledReason struct {
		Count    int64 `json:"count"`
		LatestAt int64 `json:"latest_at"`
	}
	unbilledByReason := map[string]*unbilledReason{}
	if rows, errRows := app.db.SQL().Query(`
		SELECT COALESCE(rl.error_code, ''), COALESCE(r.status, 'no_reservation'),
			COUNT(1), COALESCE(MAX(u.created_at), 0)
		  FROM usage_records u
		  LEFT JOIN reservations r  ON r.reservation_id = u.request_id
		  LEFT JOIN request_logs rl ON rl.request_id   = u.request_id
		 WHERE u.billed = 0 AND u.input_tokens + u.output_tokens > 0
		 GROUP BY 1, 2`); errRows == nil {
		for rows.Next() {
			var code, resStatus string
			var n, latest int64
			if errScan := rows.Scan(&code, &resStatus, &n, &latest); errScan != nil {
				continue
			}
			key := unbilledReasonKey(code, resStatus)
			entry := unbilledByReason[key]
			if entry == nil {
				entry = &unbilledReason{}
				unbilledByReason[key] = entry
			}
			entry.Count += n
			if latest > entry.LatestAt {
				entry.LatestAt = latest
			}
		}
		_ = rows.Close()
	}

	_ = app.db.SQL().QueryRow(`SELECT COUNT(1) FROM keys WHERE status = 'active'`).Scan(&activeKeys)
	_ = app.db.SQL().QueryRow(`SELECT COUNT(1) FROM users`).Scan(&totalUsers)
	_ = app.db.SQL().QueryRow(`SELECT COUNT(1) FROM users WHERE status = 'pending'`).Scan(&pendingUsers)
	_ = app.db.SQL().QueryRow(`SELECT COALESCE(SUM(delta),0) FROM credit_ledger WHERE reason = 'recharge' AND delta > 0`).Scan(&revenue)
	_ = app.db.SQL().QueryRow(`SELECT COUNT(1) FROM orders WHERE status = 'paid'`).Scan(&orderCount)

	return mgmtJSON(http.StatusOK, map[string]any{
		"total_cost_micro": totalCost,
		// total_requests giữ tên cũ nhưng giờ là request ĐÃ PHỤC VỤ.
		"total_requests":  servedRequests,
		"billed_requests": billedRequests,
		"failed_requests": failedRequests,
		"last_request_at": lastRequestAt,
		"active_keys":     activeKeys,
		"total_users":     totalUsers,
		"pending_users":   pendingUsers,
		"revenue_micro":   revenue,
		"paid_orders":     orderCount,
		"total_tokens":    totalTokens,
		// Credit ước tính: tổng + chia theo nơi bị trừ.
		"cost_quota_micro":    costQuota,
		"cost_wallet_micro":   costWallet,
		"cost_unbilled_micro": costUnbilled,
		"cached_tokens":       cachedTokens,
		"unbilled_reasons":    unbilledByReason,
	})
}

// unbilledReasonKey gom một lượt "đã phục vụ mà không thu được" về đúng nguyên
// nhân, để admin biết phải làm gì:
//
//   - client_canceled: client ngắt giữa đường trong khi upstream đã sinh token.
//     Từ Q23 hạn mức được trừ lại nên nhóm này chỉ còn dữ liệu cũ.
//   - quota_exhausted: hạn mức cạn và ví không đủ — admin nạp gói hoặc bật
//     tràn-ví.
//   - hold_released: hold bị hoàn (janitor dọn hold treo) rồi usage về muộn.
//   - no_reservation: không có hold nào — request đi qua mà cổng không chặn.
//   - settle_missed: hold settled nhưng không dòng gói nào ghi nhận.
func unbilledReasonKey(errorCode, reservationStatus string) string {
	switch errorCode {
	case logging.CodeClientCanceled:
		return "client_canceled"
	case logging.CodeQuotaExhausted, logging.CodeWalletEmpty:
		return "quota_exhausted"
	}
	switch reservationStatus {
	case "no_reservation":
		return "no_reservation"
	case "released":
		return "hold_released"
	case "settled":
		return "settle_missed"
	}
	return "other"
}

// ---- Pricing & FX handlers ----

func mgmtListPricing() ([]byte, error) {
	prices, errList := billing.ListPrices(app.db)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"pricing": prices})
}

// mgmtDeletePricing bỏ giá admin cho một model (?model=...).
func mgmtDeletePricing(req managementRequest) ([]byte, error) {
	model := strings.TrimSpace(queryVal(req, "model"))
	if model == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "model required"})
	}
	if errDelete := billing.DeletePrice(app.db, model); errDelete != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errDelete.Error()})
	}
	audit("admin", "pricing.delete", "", "", fmt.Sprintf(`{"model":%q}`, model))
	return mgmtJSON(http.StatusOK, map[string]any{"model": model, "status": "deleted"})
}

func mgmtPutPricing(body []byte) ([]byte, error) {
	var in billing.Price
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Model == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "model required"})
	}
	if errUpdate := billing.UpdatePrice(app.db, in); errUpdate != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errUpdate.Error()})
	}
	audit("admin", "pricing.update", "", "", fmt.Sprintf(`{"model":%q}`, in.Model))
	return mgmtJSON(http.StatusOK, map[string]any{"model": in.Model, "status": "updated"})
}

// ---- Hệ số giá (multiplier) theo nhà cung cấp / theo key ----

func mgmtListMultipliers() ([]byte, error) {
	rows, errList := app.db.PriceMultipliers().List()
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"multipliers": rows})
}

func mgmtPutMultiplier(body []byte) ([]byte, error) {
	var in struct {
		Scope      string   `json:"scope"`
		ScopeID    string   `json:"scope_id"`
		Multiplier *float64 `json:"multiplier"`
		Note       string   `json:"note"`
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Multiplier == nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "multiplier required"})
	}
	if errSet := app.db.PriceMultipliers().Set(in.Scope, strings.TrimSpace(in.ScopeID), *in.Multiplier, in.Note); errSet != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errSet.Error()})
	}
	audit("admin", "pricing.multiplier.set", "", "",
		fmt.Sprintf(`{"scope":%q,"scope_id":%q,"multiplier":%g}`, in.Scope, in.ScopeID, *in.Multiplier))
	return mgmtListMultipliers()
}

func mgmtDeleteMultiplier(scope, scopeID string) ([]byte, error) {
	if errDel := app.db.PriceMultipliers().Delete(scope, scopeID); errDel != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errDel.Error()})
	}
	audit("admin", "pricing.multiplier.delete", "", "",
		fmt.Sprintf(`{"scope":%q,"scope_id":%q}`, scope, scopeID))
	return mgmtListMultipliers()
}

// mgmtPricingSync runs the full sweep (model sources + FX when auto) on
// demand. Sync only ever runs here and in the janitor — never boot, never a
// request path.
func mgmtPricingSync() ([]byte, error) {
	result := pricing.SyncAll(app.db)
	if errMark := app.db.Settings().SetInt(store.SettingPricingLastSync, store.Now()); errMark != nil {
		log.Printf("[mkp] pricing sync stamp: %v", errMark)
	}
	okCount := 0
	for _, src := range result.Sources {
		if src.OK {
			okCount++
		}
	}
	audit("admin", "pricing.sync", "", "", fmt.Sprintf(`{"ok":%d}`, okCount))
	return mgmtJSON(http.StatusOK, result)
}

// mgmtPricingBase lists synced base rows — all sources, or one model's rows
// across sources with the chosen winner flagged.
func mgmtPricingBase(model string, req managementRequest) ([]byte, error) {
	states, errStates := app.db.PricingBase().SourceStates()
	if errStates != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errStates.Error()})
	}
	resp := map[string]any{
		"states":    states,
		"last_sync": app.db.Settings().GetInt(store.SettingPricingLastSync, 0),
	}
	// One model's rows across sources is the existing drill-down; a page of the
	// whole catalog is the browse view the pricing tab opens with. Both leave the
	// operator-owned `pricing` table alone.
	if model == "" {
		page, _ := strconv.Atoi(queryVal(req, "page"))
		q := queryVal(req, "q")
		// served=1 narrows the browse to models THIS deployment can actually
		// serve: the union of every account's declared model list. The synced
		// catalog carries thousands of published names this host has never
		// routed, and they buried the ones the operator needed to price.
		servedOnly := queryVal(req, "served") == "1"
		var serveSet map[string]bool
		if servedOnly {
			serveSet = map[string]bool{}
			models, errModels := app.db.UpstreamAccounts().Models()
			if errModels == nil {
				for _, m := range models {
					serveSet[m] = true
				}
			}
		}
		browsed, errBrowse := app.db.PricingBase().ListPaged(page, 50, q)
		if errBrowse == nil && servedOnly && len(serveSet) > 0 {
			kept := browsed.Rows[:0]
			for _, r := range browsed.Rows {
				if serveSet[r.Model] {
					kept = append(kept, r)
				}
			}
			browsed.Rows = kept
		}
		if errBrowse != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errBrowse.Error()})
		}
		// Số model CPA thực sự phục vụ (độc với phân trang) — nhãn đếm trên UI
		// phải nói về cùng tập hợp với các dòng bên dưới.
		servedTotal := 0
		if models, errModels := app.db.UpstreamAccounts().Models(); errModels == nil {
			servedTotal = len(models)
		}
		resp["served_total"] = servedTotal
		type browseRow struct {
			Model         string   `json:"model"`
			InputPerMtok  *float64 `json:"input_per_mtok"`
			OutputPerMtok *float64 `json:"output_per_mtok"`
			Source        string   `json:"source"`
			SyncedAt      int64    `json:"synced_at"`
		}
		rows := make([]browseRow, 0, len(browsed.Rows))
		for _, r := range browsed.Rows {
			rows = append(rows, browseRow{r.Model, r.InputPerMtok, r.OutputPerMtok, r.Source, r.SyncedAt})
		}
		resp["models"] = rows
		resp["models_total"] = browsed.Total
	}
	if model != "" {
		rows, errRows := app.db.PricingBase().ByModel(model)
		if errRows != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errRows.Error()})
		}
		type rowView struct {
			Source               string   `json:"source"`
			Model                string   `json:"model"`
			InputPerMtok         *float64 `json:"input_per_mtok"`
			OutputPerMtok        *float64 `json:"output_per_mtok"`
			CachedPerMtok        *float64 `json:"cached_per_mtok"`
			CacheCreationPerMtok *float64 `json:"cache_creation_per_mtok"`
			IsPublisher          bool     `json:"is_publisher"`
			SyncedAt             int64    `json:"synced_at"`
		}
		out := make([]rowView, 0, len(rows))
		for _, row := range rows {
			out = append(out, rowView{
				Source: row.Source, Model: row.Model,
				InputPerMtok: row.InputPerMtok, OutputPerMtok: row.OutputPerMtok,
				CachedPerMtok: row.CachedPerMtok, CacheCreationPerMtok: row.CacheCreationPerMtok,
				IsPublisher: row.IsPublisher, SyncedAt: row.SyncedAt,
			})
		}
		resp["rows"] = out
		if resolved, errResolve := pricing.Resolve(app.db, model); errResolve == nil {
			resp["resolved"] = resolved
		} else {
			resp["resolved"] = map[string]any{"model": model, "origin": "unpriced"}
		}
	}
	return mgmtJSON(http.StatusOK, resp)
}

// mgmtPricingUnpriced lists models seen in traffic that no tier prices, plus
// the running unpriced-record counter.
func mgmtPricingUnpriced() ([]byte, error) {
	rows, errRows := pricing.UnpricedModels(app.db)
	if errRows != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errRows.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"models": rows,
		"count":  app.db.Settings().GetInt(store.SettingUnpricedCount, 0),
	})
}

func mgmtGetFX() ([]byte, error) {
	return mgmtJSON(http.StatusOK, map[string]any{
		"fx_mode":     app.db.Settings().Get(store.SettingFXMode),
		"vnd_per_usd": app.db.Settings().Get(store.SettingVNDPerUSD),
	})
}

func mgmtPutFX(body []byte) ([]byte, error) {
	var in struct {
		Mode      string `json:"fx_mode"`
		VNDPerUSD string `json:"vnd_per_usd"`
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Mode != "" {
		if in.Mode != "manual" && in.Mode != "auto" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "fx_mode must be manual or auto"})
		}
		if errSet := app.db.Settings().Set(store.SettingFXMode, in.Mode); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	if in.VNDPerUSD != "" {
		if errSet := app.db.Settings().Set(store.SettingVNDPerUSD, in.VNDPerUSD); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	return mgmtGetFX()
}

// ---- Referral handlers ----

func mgmtGetReferralConfig() ([]byte, error) {
	var tiers []int64
	app.db.Settings().GetJSON(store.SettingReferralTiers, &tiers)
	return mgmtJSON(http.StatusOK, map[string]any{
		"mode":         app.db.Settings().Get(store.SettingReferralMode),
		"tiers":        tiers,
		"fixed_credit": app.db.Settings().GetInt(store.SettingReferralFixed, 0),
		"qualify":      app.db.Settings().GetInt(store.SettingReferralQualify, 0),
	})
}

func mgmtPutReferralConfig(body []byte) ([]byte, error) {
	var in struct {
		Mode    string  `json:"mode"`
		Tiers   []int64 `json:"tiers"`
		Fixed   int64   `json:"fixed_credit"`
		Qualify int64   `json:"qualify_recharge"`
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.Mode != "" {
		if in.Mode != "percent" && in.Mode != "fixed" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "mode must be percent or fixed"})
		}
		if errSet := app.db.Settings().Set(store.SettingReferralMode, in.Mode); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	if len(in.Tiers) > 0 {
		if errSet := app.db.Settings().SetJSON(store.SettingReferralTiers, in.Tiers); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	if in.Fixed > 0 {
		if errSet := app.db.Settings().SetInt(store.SettingReferralFixed, in.Fixed); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	if in.Qualify > 0 {
		if errSet := app.db.Settings().SetInt(store.SettingReferralQualify, in.Qualify); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	return mgmtGetReferralConfig()
}

func mgmtReferralReport() ([]byte, error) {
	rows, errQuery := app.db.SQL().Query(`
		SELECT e.user_id, COALESCE(u.username,''), COUNT(1), COALESCE(SUM(e.reward),0), MAX(e.tier)
		FROM referral_earnings e LEFT JOIN users u ON u.id = e.user_id
		GROUP BY e.user_id ORDER BY SUM(e.reward) DESC LIMIT 200`)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		UserID   string `json:"user_id"`
		Username string `json:"username"`
		Count    int64  `json:"earning_count"`
		Total    int64  `json:"total_reward_micro"`
		MaxTier  int    `json:"max_tier"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.UserID, &r.Username, &r.Count, &r.Total, &r.MaxTier); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"report": out})
}



// upstreamLabelSettingPrefix namespaces the operator's display names for CPA
// credentials in the settings table. The id is the full "provider:kind:hash"
// CPA mints — opaque to humans, which is exactly why the label exists.
const upstreamLabelSettingPrefix = "upstream_label."

// upstreamTailSettingPrefix namespaces the last-2 characters of each upstream
// api-key, written by the catalog import. Two characters identify which key an
// operator is looking at ("sk******FA") without being enough to reconstruct it —
// the same boundary as keys.last4 for plugin-issued keys.
const upstreamTailSettingPrefix = "upstream_tail."

// mgmtUpstreamLabels returns everything the panel needs to NAME a credential:
// the operator's label, the api-key tail, and the catalog's provider/base-url.
// One payload, because every page that shows a credential must show the same
// thing: the log table used to be the only place that knew the tail, so the
// pricing page, the binding table and the attempt modal each invented their own
// rendering of the raw CPA hash.
func mgmtUpstreamLabels() ([]byte, error) {
	rows, errQuery := app.db.SQL().Query(
		`SELECT key, value FROM settings WHERE key LIKE ? OR key LIKE ?`,
		upstreamLabelSettingPrefix+"%", upstreamTailSettingPrefix+"%")
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer func() { _ = rows.Close() }()
	labels := map[string]string{}
	tails := map[string]string{}
	for rows.Next() {
		var k, v string
		if errScan := rows.Scan(&k, &v); errScan != nil || v == "" {
			continue
		}
		switch {
		case strings.HasPrefix(k, upstreamLabelSettingPrefix):
			labels[strings.TrimPrefix(k, upstreamLabelSettingPrefix)] = v
		case strings.HasPrefix(k, upstreamTailSettingPrefix):
			tails[strings.TrimPrefix(k, upstreamTailSettingPrefix)] = v
		}
	}
	type credential struct {
		ID       string `json:"id"`
		Label    string `json:"label"`
		Tail     string `json:"tail"`
		Provider string `json:"provider"`
		BaseURL  string `json:"base_url"`
	}
	creds := make([]credential, 0, len(tails)+len(labels))
	seen := map[string]bool{}
	if accounts, errList := app.db.UpstreamAccounts().List(); errList == nil {
		for _, acc := range accounts {
			seen[acc.ID] = true
			creds = append(creds, credential{
				ID: acc.ID, Label: labels[acc.ID], Tail: tails[acc.ID],
				Provider: acc.Provider, BaseURL: acc.BaseURL,
			})
		}
	}
	// Credential đã rời catalog nhưng còn nhãn/đuôi: vẫn trả ra, vì log cũ vẫn
	// trỏ tới nó và admin cần đọc được hàng log đó.
	for id := range labels {
		if !seen[id] {
			seen[id] = true
			creds = append(creds, credential{ID: id, Label: labels[id], Tail: tails[id]})
		}
	}
	for id := range tails {
		if !seen[id] {
			creds = append(creds, credential{ID: id, Label: labels[id], Tail: tails[id]})
		}
	}
	sort.Slice(creds, func(i, j int) bool { return creds[i].ID < creds[j].ID })
	return mgmtJSON(http.StatusOK, map[string]any{
		"labels": labels, "tails": tails, "credentials": creds,
	})
}

// mgmtSetUpstreamLabels stores operator-chosen names for CPA credentials.
// Empty value removes the label. Values are plain display text: they never go
// near the api-key itself, which the plugin does not store.
func mgmtSetUpstreamLabels(body []byte) ([]byte, error) {
	var in struct {
		Labels map[string]string `json:"labels"`
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil || len(in.Labels) == 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	for id, label := range in.Labels {
		label = strings.TrimSpace(label)
		key := upstreamLabelSettingPrefix + strings.TrimSpace(id)
		var errSet error
		if label == "" {
			_, errSet = app.db.SQL().Exec(`DELETE FROM settings WHERE key = ?`, key)
		} else {
			errSet = app.db.Settings().Set(key, label)
		}
		if errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"ok": true})
}

// ---- Logs & audit handlers ----

func mgmtListLogs(req managementRequest) ([]byte, error) {
	page, errPage := strconv.Atoi(queryVal(req, "page"))
	if errPage != nil || page <= 0 {
		page = 1
	}
	pageSize, errSize := strconv.Atoi(queryVal(req, "page_size"))
	if errSize != nil || pageSize <= 0 {
		pageSize = 50
	}
	fromMillis := int64(0)
	if from := queryVal(req, "from"); from != "" {
		if parsed, errParse := strconv.ParseInt(from, 10, 64); errParse == nil {
			fromMillis = parsed
		}
	}
	toMillis := int64(0)
	if to := queryVal(req, "to"); to != "" {
		if parsed, errParse := strconv.ParseInt(to, 10, 64); errParse == nil {
			toMillis = parsed
		}
	}
	logs, total, errList := app.db.RequestLogs().ListPaged(store.ListPagedInput{
		Page: page, PageSize: pageSize,
		KeyID:     queryVal(req, "key_id"),
		UserID:    queryVal(req, "user_id"),
		Mode:      queryVal(req, "mode"),
		Provider:  queryVal(req, "provider"),
		Model:     queryVal(req, "model"),
		Outcome:   queryVal(req, "outcome"),
		Status:    queryVal(req, "status"),
		RequestID: queryVal(req, "request_id"),
		TraceID:   queryVal(req, "trace_id"),
		Account:   queryVal(req, "upstream_account"),
		ErrorCode: queryVal(req, "error_code"),
		// unbilled=1 → chỉ lượt đã phục vụ mà không thu được tiền. Đây là đích
		// của dòng "Cần xử lý" trên trang tổng quan.
		UnbilledOnly: queryVal(req, "unbilled") == "1",
		FromMillis:   fromMillis, ToMillis: toMillis,
	})
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	type row struct {
		ID                  int64  `json:"id"`
		RequestID           string `json:"request_id"`
		TraceID             string `json:"trace_id"`
		KeyID               string `json:"key_id"`
		KeyName             string `json:"key_name"`
		KeyMasked           string `json:"key_masked"`
		UserID              string `json:"user_id"`
		Mode                string `json:"mode"`
		Model               string `json:"model"`
		Alias               string `json:"alias"`
		InputTokens         int64  `json:"input_tokens"`
		OutputTokens        int64  `json:"output_tokens"`
		CacheReadTokens     int64  `json:"cache_read_tokens"`
		CacheCreationTokens int64  `json:"cache_creation_tokens"`
		Cost                int64  `json:"cost"`
		Source              string `json:"source"`
		Outcome             string `json:"outcome"`
		HTTPStatus          int    `json:"upstream_status"`
		ErrorType           string `json:"error_type"`
		ErrorCode           string `json:"error_code"`
		// ErrorMessage đã là câu tóm tắt (logging.ErrorSummary bóc vỏ JSON của
		// upstream trước khi lưu), không còn là khối JSON thô như bản trước.
		ErrorMessage string `json:"error_message"`
		// Billed nói lượt này có được tính vào hạn mức/ví hay không. Bảng log cũ
		// không có cột nào nói điều đó, nên "phục vụ mà không thu được" vô hình.
		Billed          bool   `json:"billed"`
		Provider        string `json:"provider"`
		UpstreamAccount string `json:"upstream_account"`
		BaseURL         string `json:"base_url"`
		CredentialLabel string `json:"credential_label"`
		CredentialTail  string `json:"credential_tail"`
		LatencyMs       int64  `json:"latency_ms"`
		TTFTMs          int64  `json:"ttft_ms"`
		KeyPackageID    string `json:"key_package_id"`
		CreatedAt       int64  `json:"created_at"`
	}
	// Cờ billed đọc từ usage_records — bảng giữ nó — bằng một truy vấn cho cả
	// trang. request_logs không có cột này và không nên có: cùng một request có
	// thể có nhiều usage record.
	billedByRequest := map[string]bool{}
	if len(logs) > 0 {
		ids := make([]any, 0, len(logs))
		marks := make([]string, 0, len(logs))
		for _, lg := range logs {
			if lg.RequestID != "" {
				ids = append(ids, lg.RequestID)
				marks = append(marks, "?")
			}
		}
		if len(ids) > 0 {
			query := `SELECT request_id FROM usage_records
				WHERE billed = 1 AND request_id IN (` + strings.Join(marks, ",") + `)`
			if rows, errRows := app.db.SQL().Query(query, ids...); errRows == nil {
				for rows.Next() {
					var id string
					if errScan := rows.Scan(&id); errScan == nil {
						billedByRequest[id] = true
					}
				}
				_ = rows.Close()
			}
		}
	}

	out := make([]row, 0, len(logs))
	for _, lg := range logs {
		out = append(out, row{
			ID: lg.ID, RequestID: lg.RequestID, TraceID: lg.TraceID,
			KeyID: lg.KeyID, KeyName: lg.KeyName, KeyMasked: lg.KeyMasked,
			UserID: lg.UserID, Mode: lg.Mode,
			Model: lg.ModelServed, Alias: lg.Alias,
			InputTokens: lg.InputTokens, OutputTokens: lg.OutputTokens,
			CacheReadTokens: lg.CacheReadTokens, CacheCreationTokens: lg.CacheCreationTokens,
			Cost: lg.Cost, Outcome: lg.Outcome,
			HTTPStatus: lg.HTTPStatus, ErrorType: lg.ErrorType, ErrorCode: lg.ErrorCode,
			ErrorMessage: lg.ErrorMessage, Billed: billedByRequest[lg.RequestID],
			Provider: lg.Provider, UpstreamAccount: lg.UpstreamAccount,
			BaseURL: lg.BaseURL, CredentialLabel: lg.CredentialLabel,
			CredentialTail: lg.CredentialTail,
			LatencyMs: lg.LatencyMs, TTFTMs: lg.TTFTMs,
			KeyPackageID: lg.KeyPackageID, CreatedAt: lg.CreatedAt,
		})
	}
	// R10 fix: the UI reads the effective config from this same response —
	// previously global_mode was missing so the select always showed
	// "standard" right after saving "full".
	return mgmtJSON(http.StatusOK, map[string]any{
		"logs":                 out,
		"total":                total,
		"page":                 page,
		"page_size":            pageSize,
		"global_mode":          app.db.Settings().Get(store.SettingGlobalLogMode),
		"full_retention_hours": app.db.Settings().GetInt(store.SettingFullRetentionHours, 24),
	})
}

// mgmtLogDetail returns one log row including full-mode context/response.
func mgmtLogDetail(req managementRequest) ([]byte, error) {
	id := queryVal(req, "id")
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	var keyID, mode, model, alias, status, ctx, resp, errCode, provider string
	var inTok, outTok, crTok, cwTok, cost int64
	var createdAt int64
	errRow := app.db.SQL().QueryRow(`
		SELECT COALESCE(key_id,''), mode, COALESCE(model,''), COALESCE(alias,''),
			COALESCE(status,''), COALESCE(request_context,''), COALESCE(response_body,''),
			COALESCE(error_code,''), COALESCE(provider,''),
			input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost, created_at
		FROM request_logs WHERE id = ?`, id).
		Scan(&keyID, &mode, &model, &alias, &status, &ctx, &resp, &errCode, &provider,
			&inTok, &outTok, &crTok, &cwTok, &cost, &createdAt)
	if errRow != nil {
		return mgmtJSON(http.StatusNotFound, map[string]string{"error": "log not found"})
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": id, "key_id": keyID, "mode": mode, "model": model, "alias": alias,
		"status": status, "input_tokens": inTok, "output_tokens": outTok,
		"cache_read_tokens": crTok, "cache_creation_tokens": cwTok,
		"cost": cost, "error_code": errCode, "provider": provider,
		"request_context": ctx, "response_body": resp, "created_at": createdAt,
	})
}

func mgmtPutLogsConfig(body []byte) ([]byte, error) {
	var in struct {
		Mode             string `json:"mode"` // global mode
		FullRetentionHrs int64  `json:"full_retention_hours"`
		KeyID            string `json:"key_id"`   // optional per-key override
		KeyMode          string `json:"key_mode"` // full|standard|error_only|""(inherit)
	}
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.KeyID != "" {
		if errSet := app.db.Keys().SetLogMode(in.KeyID, in.KeyMode); errSet != nil {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errSet.Error()})
		}
		audit("admin", "log.mode", in.KeyID, "", fmt.Sprintf(`{"key_mode":%q}`, in.KeyMode))
	}
	if in.Mode != "" {
		if in.Mode != "full" && in.Mode != "standard" && in.Mode != "error_only" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid mode"})
		}
		if errSet := app.db.Settings().Set(store.SettingGlobalLogMode, in.Mode); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
		if in.Mode == "full" {
			audit("admin", "log.mode.global", "", "", `{"mode":"full"}`)
		}
	}
	if in.FullRetentionHrs > 0 {
		if errSet := app.db.Settings().SetInt(store.SettingFullRetentionHours, in.FullRetentionHrs); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"global_mode":          app.db.Settings().Get(store.SettingGlobalLogMode),
		"full_retention_hours": app.db.Settings().GetInt(store.SettingFullRetentionHours, 24),
	})
}

func mgmtListAudit(req managementRequest) ([]byte, error) {
	where := ""
	args := []any{}
	if keyID := queryVal(req, "key_id"); keyID != "" {
		where += " AND key_id = ?"
		args = append(args, keyID)
	}
	if userID := queryVal(req, "user_id"); userID != "" {
		where += " AND user_id = ?"
		args = append(args, userID)
	}
	if actor := queryVal(req, "actor"); actor != "" {
		where += " AND actor = ?"
		args = append(args, actor)
	}
	if action := queryVal(req, "action"); action != "" {
		where += " AND action LIKE ?"
		args = append(args, action+"%")
	}
	rows, errQuery := app.db.SQL().Query(`
		SELECT id, COALESCE(user_id,''), COALESCE(key_id,''), actor, action, detail, created_at
		FROM audit_log WHERE 1=1`+where+` ORDER BY created_at DESC LIMIT 200`, args...)
	if errQuery != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
	}
	defer rows.Close()
	type row struct {
		ID        int64  `json:"id"`
		UserID    string `json:"user_id"`
		KeyID     string `json:"key_id"`
		Actor     string `json:"actor"`
		Action    string `json:"action"`
		Detail    string `json:"detail"`
		CreatedAt int64  `json:"created_at"`
	}
	var out []row
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.ID, &r.UserID, &r.KeyID, &r.Actor, &r.Action, &r.Detail, &r.CreatedAt); errScan != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
		}
		out = append(out, r)
	}
	if out == nil {
		out = []row{}
	}
	return mgmtJSON(http.StatusOK, map[string]any{"audit": out})
}

// ---- Backup / restore / settings handlers ----

func mgmtBackup() ([]byte, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("mkp-backup-%d.db", store.Now()))
	if _, errExec := app.db.SQL().Exec(`VACUUM INTO ?`, tmp); errExec != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "vacuum into: " + errExec.Error()})
	}
	defer os.Remove(tmp)
	data, errRead := os.ReadFile(tmp)
	if errRead != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "read backup: " + errRead.Error()})
	}
	return mgmtBinary(http.StatusOK, "application/x-sqlite3", data)
}

func mgmtRestore(body []byte) ([]byte, error) {
	if len(body) < 16 || string(body[0:15]) != "SQLite format 3" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "body is not a SQLite database"})
	}
	if errRestore := app.RestoreDB(body); errRestore != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errRestore.Error()})
	}
	audit("admin", "db.restore", "", "", fmt.Sprintf(`{"size":%d}`, len(body)))
	return mgmtJSON(http.StatusOK, map[string]string{"status": "restored"})
}

func mgmtGetSettings() ([]byte, error) {
	all, errAll := app.db.Settings().All()
	if errAll != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errAll.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"settings": all})
}

func mgmtPutSettings(body []byte) ([]byte, error) {
	var in map[string]string
	if errUnmarshal := json.Unmarshal(body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	allowed := map[string]bool{
		store.SettingFXMode: true, store.SettingVNDPerUSD: true,
		store.SettingReferralMode: true, store.SettingReferralTiers: true,
		store.SettingReferralFixed: true, store.SettingReferralQualify: true,
		store.SettingGlobalLogMode: true, store.SettingFullRetentionHours: true,
		store.SettingBackupDir: true, store.SettingBackupWarnDays: true,
		store.SettingPortalPath: true, store.SettingPortalPublicURL: true,
		store.SettingTunnelMode: true,
	}
	for k, v := range in {
		if !allowed[k] {
			continue
		}
		if errValidate := validateSettingValue(k, v); errValidate != "" {
			return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errValidate, "key": k})
		}
		if errSet := app.db.Settings().Set(k, v); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}

	// Portal reachability keys are applied to the RUNNING portal, not just
	// stored: the point of putting them in the panel is that an operator does
	// not restart CPA to fix a URL. Validation mirrors parseConfigYAML so both
	// paths accept exactly the same values.
	if errApply := applyPortalSettingsLive(); errApply != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errApply.Error()})
	}

	audit("admin", "settings.update", "", "", "")
	return mgmtGetSettings()
}

// mgmtPortalStatus describes the user page for the admin panel: where it answers,
// whether it is actually reachable from outside, and how that address was arrived at.
//
// The panel needs the reasoning, not just the URL. "off" with a private bind address
// looks identical to a working install until someone outside tries the link, so the
// source and the listener are reported alongside it and the panel can say which one
// the operator is relying on.
func mgmtPortalStatus() ([]byte, error) {
	cfg := app.portalCfg
	declared := cfg.PortalPublicURL
	if declared == "" {
		declared = cfg.PortalBaseURL
	}
	tunnel := app.tunnel.Status()
	tunnelURL, _ := tunnel["url"].(string)

	// Cùng một hàm quyết định cả địa chỉ và nguồn của nó, nên panel không thể
	// hiện "domain admin đặt" bên cạnh một link listener. Mode rỗng giữ nguyên:
	// resolveMode trong portal xử lý trường hợp "chưa ai chọn".
	source := portal.SourceForMode(cfg.TunnelMode, declared, tunnelURL)

	return mgmtJSON(http.StatusOK, map[string]any{
		"enabled":     cfg.PortalListen != "",
		"listen":      cfg.PortalListen,
		"path":        cfg.PortalPath,
		"public_url":  app.publicURL(),
		"source":      source,
		"tunnel_mode": cfg.TunnelMode,
		"tunnel":      tunnel,
		// Current settings rows, so the editable form renders what is stored
		// rather than what boot resolved - the two diverge once the panel can
		// change a value without a restart.
		"settings": map[string]string{
			"portal_path":       app.db.Settings().Get(store.SettingPortalPath),
			"portal_public_url": app.db.Settings().Get(store.SettingPortalPublicURL),
			"tunnel_mode":       app.db.Settings().Get(store.SettingTunnelMode),
		},
		// Domain admin đã khai ở đâu đó (settings row hoặc config.yaml) — chỉ để
		// mồi sẵn ô nhập khi chọn "named". KHÔNG dùng làm địa chỉ đang hoạt động:
		// địa chỉ đó do chế độ quyết định (public_url ở trên).
		"declared_url": declared,
		"native_url":   portal.PublicURL("", "", cfg.PortalListen, cfg.PortalPath),
	})
}

// applyPortalSettingsLive reads the three portal settings rows and, when they
// differ from the running config, validates and applies them: Path and BaseURL on
// the live portal server. tunnel_mode is recorded but NOT toggled live — starting
// or killing a cloudflared child from a settings write is a boot decision, and the
// panel says so next to the field.
func applyPortalSettingsLive() error {
	path := app.db.Settings().Get(store.SettingPortalPath)
	publicURL := app.db.Settings().Get(store.SettingPortalPublicURL)
	mode := app.db.Settings().Get(store.SettingTunnelMode)
	switch mode {
	case "":
		mode = portal.TunnelOff
	case portal.TunnelOff, portal.TunnelQuick, portal.TunnelNamed:
	default:
		return fmt.Errorf("tunnel_mode %q is not one of off, quick, named", mode)
	}
	// Write back onto the app's own config: publicURL() reads portalCfg, so a
	// local copy would make this function a no-op that still reports success.
	app.portalCfg.PortalPath = normalizePortalPath(path)
	app.portalCfg.PortalPublicURL = strings.TrimSpace(publicURL)
	app.portalCfg.TunnelMode = mode
	if app.portal != nil {
		app.portal.SetBaseURL(app.publicURL())
	}
	return nil
}

// referralOnRecharge is a thin wrapper so management.go does not import the
// referral package directly (keeps import graph simple). Implemented in app.go.
func referralOnRecharge(userID string, amount int64, refID string) {
	if app != nil && app.onRecharge != nil {
		app.onRecharge(userID, amount, refID)
	}
}

// mgmtGetLogsConfig returns exactly the fields the log page's config badge
// reads. mgmtListLogs also carries them now, but a dedicated endpoint keeps
// the config read cheap and UI-independent.
func mgmtGetLogsConfig() ([]byte, error) {
	return mgmtJSON(http.StatusOK, map[string]any{
		"global_mode":          app.db.Settings().Get(store.SettingGlobalLogMode),
		"full_retention_hours": app.db.Settings().GetInt(store.SettingFullRetentionHours, 24),
	})
}

// mgmtLogRedact blanks the sensitive payloads of one log row (R12). The row
// itself survives: attempts and accounting point at it.
func mgmtLogRedact(req managementRequest) ([]byte, error) {
	id := queryVal(req, "id")
	if id == "" {
		id = bodyStr(req, "id")
	}
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id required"})
	}
	res, errExec := app.db.SQL().Exec(`
		UPDATE request_logs SET
			request_context = NULL, response_body = NULL, upstream_body = NULL,
			error_message = NULL, client_ip = NULL
		WHERE id = ?`, id)
	if errExec != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errExec.Error()})
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return mgmtJSON(http.StatusNotFound, map[string]string{"error": "log not found"})
	}
	audit("admin", "log.redact", "", "", fmt.Sprintf(`{"id":%q}`, id))
	return mgmtJSON(http.StatusOK, map[string]any{"id": id, "status": "redacted"})
}

// mgmtLogDelete removes rows: one by id, or everything created before a
// timestamp. request_attempts rows survive — their FK is ON DELETE SET NULL,
// keeping token/cost history while dropping the content rows.
func mgmtLogDelete(req managementRequest) ([]byte, error) {
	if id := queryVal(req, "id"); id != "" {
		res, errExec := app.db.SQL().Exec(`DELETE FROM request_logs WHERE id = ?`, id)
		if errExec != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errExec.Error()})
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "log not found"})
		}
		audit("admin", "log.delete", "", "", fmt.Sprintf(`{"id":%q}`, id))
		return mgmtJSON(http.StatusOK, map[string]any{"id": id, "deleted": affected})
	}
	before := queryVal(req, "before")
	if before == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id or before required"})
	}
	ts, errParse := strconv.ParseInt(before, 10, 64)
	if errParse != nil || ts <= 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "before must be epoch millis"})
	}
	res, errExec := app.db.SQL().Exec(`DELETE FROM request_logs WHERE created_at < ?`, ts)
	if errExec != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errExec.Error()})
	}
	affected, _ := res.RowsAffected()
	audit("admin", "log.delete_before", "", "", fmt.Sprintf(`{"before":%d,"deleted":%d}`, ts, affected))
	return mgmtJSON(http.StatusOK, map[string]any{"before": ts, "deleted": affected})
}

// validateSettingValue guards PUT /settings values. The key whitelist alone
// let any string through — a typo in vnd_per_usd would silently corrupt FX.
func validateSettingValue(key, value string) string {
	switch key {
	case store.SettingFXMode:
		if value != "manual" && value != "auto" {
			return "fx_mode must be manual or auto"
		}
	case store.SettingVNDPerUSD:
		f, errParse := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if errParse != nil || f <= 0 || f > 1_000_000 {
			return "vnd_per_usd must be a positive number"
		}
	case store.SettingReferralMode:
		if value != "percent" && value != "fixed" {
			return "referral mode must be percent or fixed"
		}
	case store.SettingReferralTiers:
		var tiers []int64
		if json.Unmarshal([]byte(value), &tiers) != nil {
			return "referral_tiers must be a JSON int array"
		}
		for _, tier := range tiers {
			if tier < 0 || tier > 100 {
				return "referral tiers must be 0-100"
			}
		}
	case store.SettingReferralFixed, store.SettingReferralQualify,
		store.SettingFullRetentionHours, store.SettingBackupWarnDays:
		n, errParse := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if errParse != nil || n < 0 {
			return "must be a non-negative integer"
		}
	case store.SettingGlobalLogMode:
		if value != "full" && value != "standard" && value != "error_only" {
			return "log mode must be full, standard or error_only"
		}
	case store.SettingTunnelMode:
		switch value {
		case "", portal.TunnelOff, portal.TunnelQuick, portal.TunnelNamed:
		default:
			return fmt.Errorf("tunnel_mode %q is not one of off, quick, named", value).Error()
		}
	case store.SettingPortalPath:
		if strings.TrimSpace(value) == "" {
			return "portal_path must not be empty (use / for the site root)"
		}
	case store.SettingPortalPublicURL:
		if v := strings.TrimSpace(value); v != "" && !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return "portal_public_url must start with http:// or https:// (empty = derive it)"
		}
	}
	return ""
}
