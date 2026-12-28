// Package api là bảng tuyến DUY NHẤT của cổng quản trị.
//
// Bản trước giữ HAI danh sách tuyến viết tay: một danh sách để khai với máy chủ
// và một chuỗi case để điều phối. Chúng lệch nhau, và đo trên bản đang chạy thì
// bốn tuyến trả 404 vì chỉ có ở một bên: GET /users/delete-preflight,
// DELETE /users, POST /users/unlock, GET /users/keys.
//
// Ở đây chỉ có MỘT bảng, Routes. Bản khai (Registration) và bảng tra
// (Dispatch) đều sinh ra từ chính nó, nên chúng không lệch được nữa; phép kiểm
// trong api_test đối chiếu hai chiều để canh điều đó.
//
// Máy chủ TỪ CHỐI mọi đường dẫn chứa ':' hoặc '*' khi khai tuyến, nên không có
// tham số trên đường dẫn. Mã của đối tượng đi qua tham số truy vấn hoặc thân
// yêu cầu.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// Route là một tuyến quản trị.
type Route struct {
	Method string
	// Path không được chứa ':' hay '*': máy chủ chỉ định tuyến tĩnh.
	Path    string
	Handler func(*Ctx) (any, error)
	// Audit rỗng nghĩa là không ghi nhật ký kiểm toán.
	Audit string
}

// App là mọi thứ bảng tuyến cần để trả lời.
type App struct {
	DB *store.DB
	// Secret là khoá mã hoá chuỗi key. Chỉ hai tuyến dùng tới: tạo key và lộ
	// lại key.
	Secret []byte
	// SecretFault khác rỗng khi khoá mã hoá không dùng được. Chỉ để hiện ra ô
	// tình trạng; gói này không tự đo được, giá trị đi vào từ ngoài.
	SecretFault string
	// PortalFault là lý do cổng người dùng không mở được, rỗng khi nó mở được
	// hoặc bị tắt bằng cấu hình.
	PortalFault string

	// DBPath, DBSource và DBWarning nói tệp dữ liệu đang mở nằm ở đâu và vì
	// sao (xem core.resolveDBPath). Rỗng khi người gọi không biết, như mkpdev.
	DBPath, DBSource, DBWarning string
	// StartedAt là mốc khởi động, cho ô tình trạng.
	StartedAt int64
	// InFlight đếm request đang chạy. Máy trạng thái nằm ở lớp plugin nên con
	// số này đi vào từ ngoài chứ gói này không tự đếm.
	InFlight func() int
	// Sync quét lại danh mục credential. Chỉ lớp plugin nói chuyện được với máy
	// chủ, nên phép quét cũng đi vào từ ngoài.
	Sync func(ctx context.Context, force bool) (catalog.Report, error)
	// ProbeQuota dò hạn mức nhà cung cấp cho MỘT credential. Cùng lý do với
	// Sync: lời gọi ra ngoài phải đi qua máy chủ, và chỉ lớp plugin nói chuyện
	// được với máy chủ. Rỗng nghĩa là bản đang chạy không dò được.
	ProbeQuota func(ctx context.Context, authID string) error
	// Embed là đường embeddings, cho trang API bổ sung. Nil khi bản đang chạy
	// không dựng nó (mkpdev, phép kiểm), và các tuyến ấy trả 503.
	Embed *embed.Service
	// Live là đường Gemini Live, cho trang API bổ sung. Nil thì tuyến trả 503.
	Live *live.Service
	// SystemOne là đường System One, cho trang API bổ sung. Nil thì tuyến trả
	// 503.
	SystemOne *systemone.Service
	// Rerank là đường Rerank (/v1/rerank, /v2/rerank). Nil thì tuyến trả 503.
	Rerank *rerank.Service
	// Combo là kho combo của MKP. Nil thì các tuyến combo trả 503.
	Combo *combo.Store
	// Router đọc combo của plugin model-router, để báo tên trùng. Nil là máy không có nó.
	Router *combo.Router

	once  sync.Once
	table map[string]Route
}

// Ctx là một yêu cầu đã bóc vỏ.
type Ctx struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte

	fields map[string]any
	parsed bool
	// auditDetail là phần chi tiết riêng của dòng sổ kiểm toán mà tuyến tự
	// đặt, đi sau phương thức và đường dẫn. Rỗng thì sổ chỉ ghi hai thứ đó.
	auditDetail string
	// auditUserID và auditKeyID là đối tượng của dòng sổ, cho tuyến mà yêu cầu không mang
	// mã ấy: vừa tạo ra nó, hay chỉ nhận mã của một dòng hạn mức. Rỗng thì sổ đọc từ yêu cầu.
	auditUserID, auditKeyID string
}

// Response là câu trả lời không phải JSON: trang quản trị và tệp ảnh.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
	// Headers là các tiêu đề thêm, ví dụ tên tệp gợi ý khi tải về. Chúng ghi đè
	// tiêu đề mặc định cùng tên.
	Headers map[string]string
	// NoStore cấm mọi lớp đệm giữ lại câu trả lời này.
	NoStore bool
}

// screenWait là thời gian một tuyến chờ chỗ của màn hình. Biến chứ không phải
// hằng chỉ để phép kiểm khỏi chờ mười giây.
var screenWait = store.ScreenWait

// khôngChờMànHình là các tuyến chạy ngay, không giữ chỗ của màn hình.
//
// /health không đọc cơ sở dữ liệu. Ba tuyến còn lại là cách người vận hành DỪNG
// một người dùng, mà chính người ấy có thể đang chiếm hết chỗ: bắt chúng xếp hàng
// là khoá luôn tay người đi chặn. Mỗi tuyến chỉ ghi một hai hàng theo khoá.
var khôngChờMànHình = map[string]bool{
	"GET /health":            true,
	"POST /users/status":     true,
	"DELETE /users/sessions": true,
	"POST /keys/status":      true,
}

// errBadRequest là lỗi do người gọi, không phải do hệ. Nó ra 400.
var errBadRequest = errors.New("yêu cầu không hợp lệ")

// errUnavailable là việc hệ CHƯA làm được chứ không phải người gọi làm sai.
// Nó ra 503, vì thử lại sau là lời khuyên đúng.
var errUnavailable = errors.New("chưa dùng được")

// routePrefix là tiền tố máy chủ chuẩn hoá mọi tuyến của plugin về.
const routePrefix = "/plugins/manager-key-pro"

// hostPrefixes là các tiền tố máy chủ có thể gắn vào đường dẫn trước khi gọi
// xuống. Giữ nguyên danh sách và thứ tự của bản trước: đây là hình dạng thật
// của những đường dẫn đang tới, không phải một phép chuẩn hoá tự nghĩ ra.
var hostPrefixes = []string{
	"/v0/resource/plugins/manager-key-pro",
	"/v0/management/plugins/manager-key-pro",
	"/plugins/manager-key-pro",
	"/manager-key-pro",
}

// stripPrefix bóc tiền tố máy chủ gắn vào, y như bản trước làm.
func stripPrefix(path string) string {
	for _, prefix := range hostPrefixes {
		if strings.HasPrefix(path, prefix) {
			path = strings.TrimPrefix(path, prefix)
			break
		}
	}
	if path == "" {
		path = "/"
	}
	return path
}

// bind gắn App vào một hàm xử lý. Nhờ nó bảng tuyến chỉ còn dữ liệu, còn phần
// việc nằm ở các hàm có tên gọi được.
func bind(app *App, fn func(*App, *Ctx) (any, error)) func(*Ctx) (any, error) {
	return func(c *Ctx) (any, error) { return fn(app, c) }
}

// Routes là BẢNG TUYẾN DUY NHẤT. Registration và Dispatch đều đọc từ đây.
//
// Phần thân chia thành mấy mảnh nằm ở tệp riêng. Chia không phải để cho gọn mà
// để nhiều người sửa được cùng lúc mà không giẫm lên nhau: mỗi mảnh là một tệp,
// và chỗ duy nhất chúng gặp nhau là mấy dòng nối ở cuối hàm này.
func Routes(app *App) []Route {
	out := []Route{
		{"GET", "/health", bind(app, health), ""},

		{"GET", "/keys", bind(app, keysList), ""},
		{"POST", "/keys", bind(app, keysCreate), "key.create"},
		{"DELETE", "/keys", bind(app, keysDelete), "key.delete"},
		{"POST", "/keys/update", bind(app, keysUpdate), "key.update"},
		{"POST", "/keys/status", bind(app, keysStatus), "key.status"},
		{"POST", "/keys/reveal", bind(app, keysReveal), "key.reveal"},
		{"POST", "/keys/regenerate", bind(app, keysRegenerate), "key.regenerate"},

		{"GET", "/keys/state", bind(app, keysState), ""},
		{"GET", "/keys/packages", bind(app, keyPlansList), ""},
		{"POST", "/keys/packages", bind(app, keyPlansAttach), "key.package.attach"},
		{"DELETE", "/keys/packages", bind(app, keyPlansRemove), "key.package.remove"},
		{"POST", "/keys/packages/update", bind(app, keyPlansUpdate), "key.package.update"},
		{"POST", "/keys/packages/lines", bind(app, keyPlansAddLines), "key.package.lines"},
		{"POST", "/keys/packages/deadline", bind(app, keyPlansDeadline), "key.package.deadline"},
		{"POST", "/keys/packages/group-priority", bind(app, keyPlansPriority), "key.package.priority"},

		{"GET", "/source-caps", bind(app, sourceCapsList), ""},
		{"POST", "/source-caps", bind(app, sourceCapsSet), "source_cap.set"},
		{"POST", "/source-caps/delete", bind(app, sourceCapsDelete), "source_cap.delete"},

		{"GET", "/keys/bindings", bind(app, bindingsList), ""},
		{"POST", "/keys/bindings", bind(app, bindingsSet), "key.bindings"},

		{"GET", "/users", bind(app, usersList), ""},
		{"POST", "/users", bind(app, usersCreate), "user.create"},
		{"DELETE", "/users", bind(app, usersDelete), "user.delete"},
		{"POST", "/users/update", bind(app, usersUpdate), "user.update"},
		{"POST", "/users/status", bind(app, usersStatus), "user.status"},
		{"POST", "/users/unlock", bind(app, usersUnlock), "user.unlock"},
		{"POST", "/users/reset-password", bind(app, usersResetPassword), "user.reset_password"},
		{"POST", "/users/recharge", bind(app, usersRecharge), "user.recharge"},
		{"GET", "/users/ledger", bind(app, usersLedger), ""},
		{"GET", "/users/keys", bind(app, usersKeys), ""},
		{"GET", "/users/delete-preflight", bind(app, usersDeletePreflight), ""},
		{"GET", "/users/sessions", bind(app, usersSessions), ""},
		{"POST", "/users/telegram/refresh", bind(app, usersTelegramRefresh), ""},
		{"POST", "/users/telegram/unlink", bind(app, usersTelegramUnlink), "user.telegram.unlink"},
		{"DELETE", "/users/sessions", bind(app, usersSessionsDelete), "user.sessions.delete"},

		{"GET", "/packages", bind(app, packagesList), ""},
		{"POST", "/packages", bind(app, packagesCreate), "package.create"},
		{"POST", "/packages/update", bind(app, packagesUpdate), "package.update"},
		{"POST", "/packages/retire", bind(app, packagesRetire), "package.retire"},
		{"POST", "/packages/delete", bind(app, packagesDelete), "package.delete"},

		{"GET", "/pricing", bind(app, pricingList), ""},
		{"POST", "/pricing", bind(app, pricingSet), "pricing.set"},
		{"DELETE", "/pricing", bind(app, pricingDelete), "pricing.delete"},
		{"GET", "/pricing/unpriced", bind(app, pricingUnpriced), ""},
		{"GET", "/pricing/alias", bind(app, aliasList), ""},
		{"POST", "/pricing/alias", bind(app, aliasSet), "pricing.alias.set"},
		{"DELETE", "/pricing/alias", bind(app, aliasDelete), "pricing.alias.delete"},
		{"GET", "/pricing/multipliers", bind(app, multiplierList), ""},
		{"POST", "/pricing/multipliers", bind(app, multiplierSet), "pricing.multiplier.set"},

		{"GET", "/cpa/auths", bind(app, cpaAuths), ""},
		{"GET", "/cpa/models", bind(app, cpaModels), ""},
		{"POST", "/cpa/sync", bind(app, cpaSync), "cpa.sync"},

		{"GET", "/logs", bind(app, logsList), ""},
		{"GET", "/logs/attempts", bind(app, logsAttempts), ""},

		{"GET", "/settings", bind(app, settingsGet), ""},
		{"POST", "/settings", bind(app, settingsSet), "settings.set"},

		{"GET", "/stats", bind(app, stats), ""},

		{"GET", "/ui/background", bind(app, uiBackgroundGet), ""},
		{"POST", "/ui/background", bind(app, uiBackgroundSet), "ui.background"},
		{"DELETE", "/ui/background", bind(app, uiBackgroundDelete), "ui.background"},
		{"GET", "/ui/background/file", bind(app, uiBackgroundFile), ""},

		{"GET", "/brand", bind(app, brandAsset), ""},
		{"GET", "/", bind(app, adminPage), ""},
	}
	for _, ngữ := range ngonngu.ThứTiếng {
		out = append(out, Route{"GET", tệpTrang(ngữ), bind(app, adminPage), ""})
	}
	out = append(out, quotaRoutes(app)...)
	out = append(out, pricingExtraRoutes(app)...)
	out = append(out, systemExtraRoutes(app)...)
	out = append(out, portalAdminRoutes(app)...)
	out = append(out, setupRoutes(app)...)
	out = append(out, embedRoutes(app)...)
	out = append(out, liveRoutes(app)...)
	out = append(out, systemoneRoutes(app)...)
	out = append(out, rerankRoutes(app)...)
	out = append(out, comboRoutes(app)...)
	return out
}

// regRoute là một tuyến trong bản khai. Tên trường viết hoa vì máy chủ đọc
// đúng hai tên đó.
type regRoute struct {
	Method string `json:"Method"`
	Path   string `json:"Path"`
}

// regResource là một đường dẫn duyệt được bằng trình duyệt: trang quản trị và
// tệp ảnh thương hiệu nó tham chiếu tới.
type regResource struct {
	Path        string `json:"Path"`
	Menu        string `json:"Menu,omitempty"`
	Description string `json:"Description,omitempty"`
}

type registration struct {
	Routes    []regRoute    `json:"routes"`
	Resources []regResource `json:"resources"`
}

// ValidPath canh điều kiện của máy chủ: đường dẫn tĩnh, không tham số.
func ValidPath(path string) bool {
	return path != "" && strings.HasPrefix(path, "/") &&
		!strings.ContainsAny(path, ":*")
}

// Registration sinh dữ liệu cho management.register TỪ CHÍNH bảng tuyến.
//
// Trả về JSON TRẦN, không bọc envelope: lớp nối dây bọc nó bằng vỏ của chính
// nó, và bọc hai lần thì máy chủ đọc ra một bản khai rỗng.
//
// Nó không cần App vì bản khai chỉ nói tới phương thức và đường dẫn; truyền nil
// là an toàn vì bind không đụng tới App lúc dựng bảng.
func Registration() ([]byte, error) {
	table := Routes(nil)
	reg := registration{Routes: make([]regRoute, 0, len(table))}
	for _, r := range table {
		if !ValidPath(r.Path) {
			return nil, fmt.Errorf("tuyến %s %q không hợp lệ: máy chủ chỉ nhận đường dẫn tĩnh",
				r.Method, r.Path)
		}
		reg.Routes = append(reg.Routes, regRoute{Method: r.Method, Path: routePrefix + r.Path})
	}
	// Tài nguyên là tập con của bảng tuyến, không phải một danh sách thứ hai:
	// mọi đường dẫn ở đây đều tra được qua Dispatch.
	reg.Resources = []regResource{
		{Path: routePrefix + tệpTrang(ngonngu.Anh), Menu: "Manager Key Pro",
			Description: ngonngu.Dịch(ngonngu.Anh, "Khách, gói, key và tính tiền")},
		{Path: routePrefix + "/brand"},
	}
	for _, ngữ := range ngonngu.ThứTiếng {
		if ngữ != ngonngu.Anh {
			reg.Resources = append(reg.Resources, regResource{Path: routePrefix + tệpTrang(ngữ)})
		}
	}
	raw, errMarshal := json.Marshal(reg)
	if errMarshal != nil {
		return nil, fmt.Errorf("khai tuyến: %w", errMarshal)
	}
	return raw, nil
}

// lookup dựng bảng tra một lần, từ chính Routes.
func (a *App) lookup() map[string]Route {
	a.once.Do(func() {
		table := Routes(a)
		a.table = make(map[string]Route, len(table))
		for _, r := range table {
			a.table[r.Method+" "+r.Path] = r
		}
	})
	return a.table
}

// Dispatch tra bảng tuyến và trả lời, đã bọc envelope.
//
// path nhận cả dạng có chuỗi truy vấn: máy chủ gửi đường dẫn thô, và tham số
// của mọi tuyến GET/DELETE nằm ở đó.
func (a *App) Dispatch(method, path string, body []byte) ([]byte, error) {
	if a == nil || a.DB == nil {
		// Chưa mở được tệp dữ liệu thì mọi tuyến đều vô nghĩa. Nói thẳng một
		// lần ở đây thay vì để từng hàm xử lý vấp phải con trỏ rỗng.
		return ErrStatus("not_booted", "plugin chưa khởi động xong",
			http.StatusServiceUnavailable), nil
	}
	raw := path
	query := url.Values{}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		parsed, errParse := url.ParseQuery(raw[i+1:])
		if errParse == nil {
			query = parsed
		}
		raw = raw[:i]
	}
	clean := stripPrefix(raw)
	if len(clean) > 1 {
		clean = strings.TrimRight(clean, "/")
	}
	if clean == "" {
		clean = "/"
	}
	method = strings.ToUpper(method)

	// Trang quản trị xin câu trả lời bằng thứ tiếng của chính nó; không nói thì là tiếng gốc.
	ngữ := ngonngu.Việt
	if xin := query.Get("lang"); xin != "" {
		ngữ = ngonngu.ChuẩnHoá(xin)
	}
	dịch := func(thân []byte) []byte { return ngonngu.JSON(ngữ, thân) }
	route, found := a.lookup()[method+" "+clean]
	if !found {
		return reply(http.StatusNotFound, "application/json",
			dịch(mustJSON(map[string]string{"error": "không có tuyến " + method + " " + clean})))
	}

	// Mọi tuyến khác giữ một chỗ của màn hình. Xem store.ScreenSlots.
	if !khôngChờMànHình[method+" "+clean] {
		release, errHold := a.DB.HoldScreen(screenWait)
		if errHold != nil {
			return reply(http.StatusServiceUnavailable, "application/json",
				dịch(mustJSON(map[string]string{"error": errHold.Error(), "code": "busy"})))
		}
		defer release()
	}

	ctx := &Ctx{Method: method, Path: clean, Query: query, Body: body}
	result, errHandle := route.Handler(ctx)
	if errHandle != nil {
		status, code := statusOf(errHandle)
		return reply(status, "application/json",
			dịch(mustJSON(map[string]string{"error": errHandle.Error(), "code": code})))
	}
	if route.Audit != "" {
		a.audit(route.Audit, ctx)
	}
	if res, ok := result.(Response); ok {
		return replyWith(res)
	}
	payload, errMarshal := json.Marshal(result)
	if errMarshal != nil {
		// Trả vỏ lỗi chứ không trả lỗi Go: máy chủ đọc được vỏ lỗi và nói lại
		// cho người vận hành, còn một lỗi Go tới đó chỉ còn là im lặng.
		return Err("encode_failed",
			fmt.Sprintf("đóng gói trả lời %s %s: %v", method, clean, errMarshal)), nil
	}
	return reply(http.StatusOK, "application/json", dịch(payload))
}

// hostResponse là hình dạng trả lời máy chủ đọc.
type hostResponse struct {
	StatusCode int                 `json:"StatusCode"`
	Headers    map[string][]string `json:"Headers"`
	Body       []byte              `json:"Body"`
}

// reply bọc một câu trả lời HTTP vào envelope.
// cacheableTypes là các kiểu nội dung được phép nằm trong bộ nhớ đệm công
// khai. Đây là danh sách CHO PHÉP chứ không phải danh sách cấm, và sự khác
// biệt đó là một lỗi bảo mật đã suýt lọt: luật cũ viết là "mọi thứ không phải
// JSON và không phải HTML thì đệm công khai một ngày", nên bản sao cơ sở dữ
// liệu tải qua tuyến sao lưu cũng đi ra kèm lệnh cho mọi proxy trên đường giữ
// lại một ngày. Với danh sách cho phép, một kiểu nội dung mới mặc định là
// không đệm, và đó là chiều an toàn.
var cacheableTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true,
	"image/webp": true, "image/svg+xml": true, "image/x-icon": true,
	"font/woff2": true, "font/woff": true,
}

func reply(status int, contentType string, body []byte) ([]byte, error) {
	return replyWith(Response{Status: status, ContentType: contentType, Body: body})
}

// replyWith dựng câu trả lời không phải JSON.
//
// Ảnh thương hiệu là bất biến nên đệm được lâu; thiếu điều đó thì bảng điều
// khiển tải lại ảnh ở mọi lần chuyển trang. Mọi thứ khác không đệm.
func replyWith(r Response) ([]byte, error) {
	cache := "no-store"
	if !r.NoStore && cacheableTypes[r.ContentType] {
		cache = "public, max-age=86400"
	}
	headers := map[string][]string{
		"Content-Type":  {r.ContentType},
		"Cache-Control": {cache},
	}
	for k, v := range r.Headers {
		headers[k] = []string{v}
	}
	status := r.Status
	if status == 0 {
		status = 200
	}
	return OK(hostResponse{StatusCode: status, Headers: headers, Body: r.Body})
}

// statusOf đổi lỗi thành mã HTTP và mã lỗi ngắn.
//
// Chỉ những lỗi người gọi được phép rẽ nhánh theo mới có mã riêng; phần còn lại
// là 500, vì nói "yêu cầu sai" cho một sự cố của hệ là đẩy việc sang cho người
// không sửa được.
func statusOf(err error) (int, string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, account.ErrDuplicate), errors.Is(err, plans.ErrSourceCapExists):
		return http.StatusConflict, "duplicate"
	case errors.Is(err, account.ErrHasHistory):
		return http.StatusConflict, "has_history"
	case errors.Is(err, plans.ErrNoRoom):
		return http.StatusConflict, "no_room"
	case errors.Is(err, plans.ErrTotalBelowUsed):
		return http.StatusConflict, "below_used"
	case errors.Is(err, account.ErrInvalidValue),
		errors.Is(err, account.ErrInsufficientBalance),
		errors.Is(err, plans.ErrUnlimitedTopup),
		errors.Is(err, plans.ErrZeroDelta),
		errors.Is(err, pricing.ErrInvalidValue),
		errors.Is(err, errBadRequest):
		return http.StatusBadRequest, "invalid"
	case errors.Is(err, errUnavailable):
		return http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, crypto.ErrSecret), errors.Is(err, crypto.ErrSecretMismatch):
		// Thiếu cấu hình, không phải sự cố: thông điệp nói phải đặt gì ở đâu.
		return http.StatusServiceUnavailable, "secret_fault"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

// audit ghi một dòng nhật ký kiểm toán.
//
// Cổng quản trị đã được máy chủ xác thực trước khi gọi xuống và nó KHÔNG
// chuyển danh tính người gọi, nên actor chỉ nói được tới mức "qua cổng quản
// trị". Ghi một tên bịa ra sẽ tệ hơn.
func (a *App) audit(action string, c *Ctx) {
	if a == nil || a.DB == nil {
		return
	}
	userID, keyID := c.Str("user_id"), c.Str("key_id")
	if id := c.Str("id"); id != "" {
		if userID == "" && strings.HasPrefix(action, "user.") {
			userID = id
		}
		if keyID == "" && strings.HasPrefix(action, "key.") {
			keyID = id
		}
	}
	if c.auditUserID != "" {
		userID = c.auditUserID
	}
	if c.auditKeyID != "" {
		keyID = c.auditKeyID
	}
	detail := c.Method + " " + c.Path
	if c.auditDetail != "" {
		detail += ": " + c.auditDetail
	}
	_, _ = a.DB.SQL().Exec(`
		INSERT INTO audit_log (user_id, key_id, actor, action, detail, created_at)
		VALUES (?, ?, 'management', ?, ?, ?)`,
		userID, keyID, action, detail, store.Now())
}

// ------------------------------------------------------------------ tham số

// values đọc thân yêu cầu thành map một lần.
func (c *Ctx) values() map[string]any {
	if !c.parsed {
		c.parsed = true
		if len(c.Body) > 0 {
			var obj map[string]any
			if json.Unmarshal(c.Body, &obj) == nil {
				c.fields = obj
			}
		}
	}
	return c.fields
}

// Str đọc một tham số: chuỗi truy vấn trước, rồi tới thân yêu cầu.
//
// Hai chỗ chứ không một, vì máy chủ chỉ định tuyến tĩnh: GET và DELETE mang mã
// đối tượng ở chuỗi truy vấn, POST mang ở thân.
func (c *Ctx) Str(name string) string {
	if vals := c.Query[name]; len(vals) > 0 {
		return strings.TrimSpace(vals[0])
	}
	switch v := c.values()[name].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// Require đọc một tham số bắt buộc.
func (c *Ctx) Require(name string) (string, error) {
	v := c.Str(name)
	if v == "" {
		return "", fmt.Errorf("%w: thiếu %s", errBadRequest, name)
	}
	return v, nil
}

// Int đọc một tham số số nguyên, trả def khi vắng hoặc không đọc được.
func (c *Ctx) Int(name string, def int64) int64 {
	raw := c.Str(name)
	if raw == "" {
		return def
	}
	n, errParse := strconv.ParseInt(raw, 10, 64)
	if errParse != nil {
		return def
	}
	return n
}

// Bool đọc một tham số luận lý.
func (c *Ctx) Bool(name string) bool {
	switch c.Str(name) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// Bind đọc trọn thân yêu cầu vào một cấu trúc.
func (c *Ctx) Bind(v any) error {
	if len(c.Body) == 0 {
		return fmt.Errorf("%w: thân yêu cầu rỗng", errBadRequest)
	}
	if errUnmarshal := json.Unmarshal(c.Body, v); errUnmarshal != nil {
		return fmt.Errorf("%w: %v", errBadRequest, errUnmarshal)
	}
	return nil
}

// limit đọc cặp limit/offset của các màn hình danh sách.
//
// Số không đọc được hay số âm rơi về mặc định chứ KHÔNG rơi về trần: một ô lọc
// gõ sai không được biến thành lệnh đọc cả bảng.
func (c *Ctx) limit(def, max int64) (int64, int64) {
	n := c.Int("limit", def)
	if n <= 0 {
		n = def
	}
	if n > max {
		n = max
	}
	offset := c.Int("offset", 0)
	if offset < 0 {
		offset = 0
	}
	return n, offset
}

// mustJSON dùng cho những giá trị chắc chắn đóng gói được: map chuỗi sang
// chuỗi. Lỗi ở đây là lỗi lập trình, không phải lỗi dữ liệu.
func mustJSON(v any) []byte {
	raw, errMarshal := json.Marshal(v)
	if errMarshal != nil {
		return []byte(`{"error":"không đóng gói được trả lời"}`)
	}
	return raw
}
