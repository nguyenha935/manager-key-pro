package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/brand"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/history"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/web"
)

// Khoá cài đặt của hoa hồng giới thiệu. Gói account nhận cấu hình từ ngoài chứ
// không tự đọc bảng settings, nên tên khoá được khai đúng một lần ở đây.
const (
	settingReferralMode = "referral.mode"
	// settingReferralTiers giữ danh sách phần trăm từng tầng, dạng JSON.
	settingReferralTiers   = "referral.tiers"
	settingReferralFixed   = "referral.fixed_credit"
	settingReferralQualify = "referral.qualify_recharge"
)

func health(a *App, c *Ctx) (any, error) {
	inflight := 0
	if a.InFlight != nil {
		inflight = a.InFlight()
	}
	return map[string]any{
		"schema_version": store.SchemaVersion,
		"in_flight":      inflight,
		"started_at":     a.StartedAt,
		"now":            store.Now(),
		"language":       ngônNgữĐãChọn(a.DB),
		"secret_fault":   a.SecretFault,
	}, nil
}

// ---------------------------------------------------------------- cài đặt

func readSettings(a *App) (map[string]string, error) {
	rows, errQuery := a.DB.SQL().Query(`SELECT key, value FROM settings ORDER BY key`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc cài đặt: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if errScan := rows.Scan(&key, &value); errScan != nil {
			return nil, fmt.Errorf("đọc hàng cài đặt: %w", errScan)
		}
		out[key] = value
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt cài đặt: %w", errRows)
	}
	return out, nil
}

// settingFullLogHours là khoá số giờ giữ nội dung, trùng khoá gói core đọc.
const settingFullLogHours = "full_log_retention_hours"

// effectiveSettings là bảng cài đặt như máy chủ đang dùng: khoá chưa đặt hoặc để
// trống mang giá trị mặc định thật, lấy từ chính nơi dùng nó.
func effectiveSettings(a *App) (map[string]string, error) {
	values, errRead := readSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	defaults := portal.SettingDefaults()
	defaults[settingFullLogHours] = strconv.Itoa(request.DefaultFullLogHours)
	defaults[history.Setting] = strconv.Itoa(history.DefaultDays)
	for key, value := range defaults {
		if strings.TrimSpace(values[key]) == "" {
			values[key] = value
		}
	}
	return values, nil
}

func settingsGet(a *App, c *Ctx) (any, error) {
	values, errRead := effectiveSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	return map[string]any{"settings": values}, nil
}

func settingsSet(a *App, c *Ctx) (any, error) {
	var in map[string]string
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if len(in) == 0 {
		return nil, fmt.Errorf("%w: không có khoá nào để ghi", errBadRequest)
	}
	// Con số này quyết định dữ liệu nào bị xoá, nên giá trị sai dừng ở đây.
	if _, errDays := history.ParseDays(in[history.Setting]); errDays != nil {
		return nil, fmt.Errorf("%w: %w", errBadRequest, errDays)
	}
	// Một giao dịch cho cả lô: ghi được nửa số khoá rồi hỏng sẽ để lại một cấu
	// hình chưa từng ai đặt. Giá trị cũ đọc trong CÙNG giao dịch, nên sổ nói
	// đúng cái mà lần ghi này đã đổi.
	var đổi []string
	errTx := a.DB.Tx(func(tx *sql.Tx) error {
		for key, value := range in {
			var cũ sql.NullString
			if errOld := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).
				Scan(&cũ); errOld != nil && !errors.Is(errOld, sql.ErrNoRows) {
				return fmt.Errorf("đọc cài đặt %q: %w", key, errOld)
			}
			if _, errExec := tx.Exec(`
				INSERT INTO settings (key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
				key, value); errExec != nil {
				return fmt.Errorf("ghi cài đặt %q: %w", key, errExec)
			}
			if !cũ.Valid || cũ.String != value {
				đổi = append(đổi, settingChange(key, cũ, value))
			}
		}
		return nil
	})
	if errTx != nil {
		return nil, errTx
	}
	// Trang Cài đặt gửi cả lô khoá ở mỗi lần Lưu, nên sổ chỉ ghi khoá có giá
	// trị khác đi. Bản trước ghi mỗi "POST /settings": đo ngày 2026-10-06 thì
	// sáu dòng sổ không dòng nào nói được cờ mã giới thiệu bật lúc nào.
	sort.Strings(đổi)
	c.auditDetail = "không khoá nào đổi giá trị"
	if len(đổi) > 0 {
		c.auditDetail = strings.Join(đổi, "; ")
	}
	// Token, tên bot và địa chỉ công khai quyết định webhook của bot Telegram.
	// Soát ngay thay vì để người vận hành chờ tới lượt soát định kỳ: chạy nền
	// vì nó gọi ra Telegram, và lưu cài đặt không được chờ một máy chủ ngoài.
	go portal.Current().SoátBot()
	if ngữ := in[ngonngu.CàiĐặt]; ngữ != "" {
		ngonngu.Đặt(ngữ)
	}
	values, errRead := effectiveSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	return map[string]any{"settings": values}, nil
}

// settingAuditValues là các khoá được ghi GIÁ TRỊ vào sổ kiểm toán: cờ bật
// tắt, con số, đường dẫn và tên công khai. Đây là danh sách CHO PHÉP chứ không
// phải danh sách cấm: khoá bí mật (token bot, bí mật webhook, bí mật đăng nhập)
// và mọi khoá chưa khai ở đây chỉ được ghi tên kèm "(đã đổi)" hoặc "(đã xoá)". Khoá mới mặc
// định không lộ giá trị, đó là chiều an toàn.
var settingAuditValues = map[string]bool{
	ngonngu.CàiĐặt: true, portal.CàiĐặtNgữTheoMáy: true,
	"registration_open": true, "require_approval": true, "registration_require_invite": true,
	"min_password_len": true, "login_lock_after": true, "session_ttl_days": true,
	"public_auth_rpm": true, "trusted_ip_header": true, "skip_exhausted_credentials": true,
	"telegram_bot_username": true, "portal_public_url": true, "portal_path": true,
	"user_log_columns": true, settingFullLogHours: true, history.Setting: true, "hold_multiplier_default": true,
	"log_mode_global": true, "tunnel_mode": true, "fx_mode": true, "fx_usd_vnd": true,
	settingReferralMode: true, settingReferralTiers: true,
	settingReferralFixed: true, settingReferralQualify: true,
}

// auditTextMax là số ký tự tối đa của một tên khoá hay một giá trị trong sổ.
const auditTextMax = 120

// settingChange viết một khoá đã đổi cho sổ kiểm toán.
func settingChange(key string, cũ sql.NullString, mới string) string {
	tên := auditText(key)
	if !settingAuditValues[key] {
		if mới == "" {
			return tên + " (đã xoá)"
		}
		return tên + " (đã đổi)"
	}
	if !cũ.Valid {
		return tên + " (chưa có) → " + auditText(mới)
	}
	return tên + " " + cũMới(cũ.String, mới)
}

// auditText cắt một chuỗi về auditTextMax ký tự và gọi tên chuỗi rỗng.
func auditText(s string) string {
	if s == "" {
		return "(trống)"
	}
	if r := []rune(s); len(r) > auditTextMax {
		return string(r[:auditTextMax]) + "…"
	}
	return s
}

// referralConfig đọc cấu hình hoa hồng từ bảng cài đặt.
//
// Giá trị không đọc được coi như tắt hoa hồng chứ không phải lỗi: một khoản nạp
// tiền thật không được hỏng vì một ô cấu hình gõ sai.
func referralConfig(a *App) (account.ReferralConfig, error) {
	values, errRead := readSettings(a)
	if errRead != nil {
		return account.ReferralConfig{}, errRead
	}
	cfg := account.ReferralConfig{Mode: values[settingReferralMode]}
	if raw := values[settingReferralTiers]; raw != "" {
		var tiers []int
		if json.Unmarshal([]byte(raw), &tiers) == nil {
			cfg.Tiers = tiers
		}
	}
	if raw := values[settingReferralFixed]; raw != "" {
		if n, errParse := strconv.ParseInt(raw, 10, 64); errParse == nil {
			cfg.FixedCredit = n
		}
	}
	if raw := values[settingReferralQualify]; raw != "" {
		if n, errParse := strconv.ParseInt(raw, 10, 64); errParse == nil {
			cfg.QualifyRecharge = n
		}
	}
	return cfg, nil
}

// ---------------------------------------------------------------- thống kê

// stats dựng số liệu của ô đầu trang Tổng quan.
//
// Đọc TOÀN BỘ lịch sử, không cắt theo khoảng: ô đầu trang trả lời "hệ này đã
// làm được gì", còn "trong khoảng nào" là việc của khối Lượng dùng ngay dưới
// nó, và khối đó có bộ chọn khoảng riêng. Hai chỗ cùng nhận một khoảng là hai
// con số lệch nhau chờ sẵn.
//
// Mọi con số tiền và token đọc từ request_view — bề mặt đọc DUY NHẤT — nên
// không cách nào cho ra hai kết quả cho cùng một câu hỏi.
func stats(a *App, c *Ctx) (any, error) {
	var (
		served, billed, failedRequests int64
		okRequests, canceledRequests   int64
		totalTokens, cachedTokens      int64
		totalCost, lastRequestAt       int64
		cacheAsked                     int64
	)
	// "Đã phục vụ" là request CÓ token, không phải mọi request: một lượt bị chặn
	// ngay ở cổng vào không phục vụ gì cả, và gộp nó vào đây sẽ thổi mẫu số của
	// mọi tỷ lệ trên màn hình.
	//
	// Mỗi câu dưới đây cộng thêm bảng purged_* tương ứng: phần cộng dồn của chi tiết đã
	// xoá vì quá hạn giữ lịch sử, xem gói history.
	errRow := a.DB.SQL().QueryRow(`
		SELECT COALESCE(SUM(served), 0), COALESCE(SUM(charged), 0), COALESCE(SUM(ok), 0),
			COALESCE(SUM(failed), 0), COALESCE(SUM(canceled), 0), COALESCE(SUM(tokens), 0),
			COALESCE(SUM(cached_tokens), 0), COALESCE(SUM(cost_micro), 0),
			COALESCE(MAX(last_at), 0), COALESCE(SUM(cache_asked), 0)
		  FROM (SELECT total_tokens > 0 AS served, charged_micro > 0 AS charged, outcome = 'ok' AS ok,
		               outcome = 'failed' AS failed, outcome = 'canceled' AS canceled, total_tokens AS tokens,
		               cache_read + cache_write AS cached_tokens, cost_micro, started_at AS last_at,
		               has_cache_control = 1 AS cache_asked
		          FROM request_view
		        UNION ALL
		        SELECT served, charged, ok, failed, canceled, tokens, cached_tokens, cost_micro, last_at, cache_asked
		          FROM purged_request_totals)`).
		Scan(&served, &billed, &okRequests, &failedRequests, &canceledRequests, &totalTokens, &cachedTokens, &totalCost,
			&lastRequestAt, &cacheAsked)
	if errRow != nil {
		return nil, fmt.Errorf("đọc thống kê: %w", errRow)
	}

	// Chi phí chia theo NƠI nó bị trừ. Ba con số cộng lại đúng bằng tổng, nên
	// nhìn một cái là biết tiền chảy đường nào và bao nhiêu chưa thu được.
	var costQuota, costWallet, costUnbilled int64
	errSplit := a.DB.SQL().QueryRow(`
		SELECT COALESCE(SUM(charged_quota_micro_equiv), 0),
			COALESCE(SUM(charged_wallet_micro), 0),
			COALESCE(SUM(uncovered_micro), 0)
		  FROM (SELECT charged_quota_micro_equiv, charged_wallet_micro, uncovered_micro FROM settlements
		        UNION ALL
		        SELECT charged_quota_micro_equiv, charged_wallet_micro, uncovered_micro FROM purged_settlement_totals)`).
		Scan(&costQuota, &costWallet, &costUnbilled)
	if errSplit != nil {
		return nil, fmt.Errorf("đọc thống kê theo đường thu: %w", errSplit)
	}

	unbilled, errUnbilled := unbilledReasons(a)
	if errUnbilled != nil {
		return nil, errUnbilled
	}
	upstreamReady, upstreamTotal, upstreamByStatus, errUp := upstreamHealth(a)
	if errUp != nil {
		return nil, errUp
	}

	var activeKeys, totalKeys, totalUsers, pendingUsers, revenue, paidOrders int64
	for _, q := range []struct {
		sql  string
		into *int64
	}{
		{`SELECT COUNT(1) FROM keys WHERE status = 'active'`, &activeKeys},
		// Tổng key đếm ở ĐÂY chứ không lấy độ dài danh sách /keys: danh sách đó
		// bị chặn số hàng, nên quá ngưỡng là mẫu số đứng yên trong khi tử số vẫn
		// tăng, và dòng đó đọc thành "137 / 100".
		{`SELECT COUNT(1) FROM keys`, &totalKeys},
		{`SELECT COUNT(1) FROM users`, &totalUsers},
		{`SELECT COUNT(1) FROM users WHERE status = 'pending'`, &pendingUsers},
		// Cộng theo từng người và không để ai âm: sổ cũ ghi mọi lần trừ ví là recharge, kể cả
		// khi tiền trong ví là số dư nhập từ hệ khác hay tiền thưởng.
		{`SELECT COALESCE(SUM(MAX(nap, 0)), 0) FROM (
			SELECT SUM(delta) AS nap FROM credit_ledger WHERE reason = 'recharge' GROUP BY user_id)`, &revenue},
		{`SELECT COUNT(1) FROM orders WHERE status = 'paid'`, &paidOrders},
	} {
		if err := a.DB.SQL().QueryRow(q.sql).Scan(q.into); err != nil {
			return nil, fmt.Errorf("đọc thống kê: %w", err)
		}
	}

	return map[string]any{
		"total_cost_micro": totalCost,
		"total_requests":   served,
		"billed_requests":  billed,
		// ok_requests là số request KẾT QUẢ thành công, khác total_requests là
		// số request có token: stream canceled cũng có token.
		"ok_requests":       okRequests,
		"failed_requests":   failedRequests,
		"canceled_requests": canceledRequests,
		"last_request_at":   lastRequestAt,
		"active_keys":       activeKeys,
		"total_keys":        totalKeys,
		"total_users":       totalUsers,
		"pending_users":     pendingUsers,
		"revenue_micro":     revenue,
		"paid_orders":       paidOrders,
		"total_tokens":      totalTokens,

		"cost_quota_micro":    costQuota,
		"cost_wallet_micro":   costWallet,
		"cost_unbilled_micro": costUnbilled,
		"cached_tokens":       cachedTokens,
		// Bao nhiêu request ĐÃ HỎI bộ nhớ đệm nhắc. Con số này đi cùng
		// cached_tokens vì thiếu nó thì một số 0 không phân biệt được hai chuyện
		// hoàn toàn khác nhau: không ai dùng đệm, và ai cũng dùng đệm mà nhà cung
		// cấp không trả một lượt đọc lại nào. Chuyện thứ hai đắt tiền — phần lẽ
		// ra tính giá đọc đệm đang bị tính giá token vào đầy đủ.
		"cache_control_requests": cacheAsked,
		"unbilled_reasons":       unbilled,

		"upstream_ready": upstreamReady,
		"upstream_total": upstreamTotal,
		// Chỉ những trạng thái KHÔNG sẵn sàng; số sẵn sàng đã là upstream_ready.
		"upstream_by_status": upstreamByStatus,
	}, nil
}

// unbilledReason là một nhóm "đã phục vụ mà không thu được tiền".
//
// Kèm lần gần nhất, vì thiếu mốc thời gian thì người vận hành không phân biệt
// được "đang tiếp diễn" với "dữ liệu cũ đã sửa xong nguyên nhân", và sẽ nhìn
// mãi một con số mà tưởng chưa ai làm gì.
type unbilledReason struct {
	Count    int64 `json:"count"`
	LatestAt int64 `json:"latest_at"`
}

// unbilledReasons gom những dòng chốt tiền còn phần chưa thu được, theo lý do.
//
// Lý do đọc thẳng cột settlements.uncovered_reason — chỗ DUY NHẤT ghi nó, ngay
// lúc chốt. Bản trước suy lại lý do bằng cách nối ba bảng và ghép mã lỗi với
// trạng thái giữ chỗ, nên cùng một dòng cho ra lý do khác nhau tuỳ bảng nào còn
// hàng.
func unbilledReasons(a *App) (map[string]*unbilledReason, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT COALESCE(NULLIF(uncovered_reason, ''), 'không ghi lý do'),
			SUM(n), MAX(t)
		  FROM (SELECT uncovered_reason, 1 AS n, settled_at AS t FROM settlements WHERE uncovered_micro > 0
		        UNION ALL
		        SELECT uncovered_reason, uncovered_lines, uncovered_last_at FROM purged_settlement_totals
		         WHERE uncovered_lines > 0)
		 GROUP BY 1`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc lý do chưa thu: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]*unbilledReason{}
	for rows.Next() {
		var reason string
		var entry unbilledReason
		if errScan := rows.Scan(&reason, &entry.Count, &entry.LatestAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng lý do chưa thu: %w", errScan)
		}
		out[reason] = &entry
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt lý do chưa thu: %w", errRows)
	}
	return out, nil
}

// upstreamHealth đếm credential sẵn sàng trên tổng, và phân tích phần còn lại
// theo trạng thái.
//
// Phần phân tích là cần thiết chứ không thừa: ô này từng chỉ có hai con số và
// một câu tự suy ra nguyên nhân, và câu đó sai với bảy hàng trên chín khi đo
// trên dữ liệu thật. Trạng thái thật là thứ duy nhất trả lời được "số còn lại
// sao rồi".
// upstreamHealth đếm credential CÒN TRÊN MÁY CHỦ. Hàng đã gỡ (status gone)
// chỉ giữ để nhật ký cũ còn gọi tên được, không phải một credential đang có,
// nên không vào mẫu số. "Sẵn sàng" theo đúng catalog.Ready: đang hoạt động,
// không tắt, không đang tạm nghỉ.
func upstreamHealth(a *App) (int64, int64, map[string]int64, error) {
	var ready, total int64
	if err := a.DB.SQL().QueryRow(`SELECT COUNT(1) FROM upstream_accounts WHERE ` + catalog.LiveSQL).Scan(&total); err != nil {
		return 0, 0, nil, fmt.Errorf("đếm credential: %w", err)
	}
	if err := a.DB.SQL().QueryRow(
		`SELECT COUNT(1) FROM upstream_accounts WHERE status = 'active' AND disabled = 0 AND unavailable = 0`).
		Scan(&ready); err != nil {
		return 0, 0, nil, fmt.Errorf("đếm credential sẵn sàng: %w", err)
	}

	rows, errQuery := a.DB.SQL().Query(`
		SELECT CASE WHEN disabled = 1 THEN 'disabled'
			WHEN unavailable = 1 THEN 'cooldown'
			ELSE COALESCE(NULLIF(status, ''), 'unknown') END,
			COUNT(1)
		  FROM upstream_accounts
		 WHERE ` + catalog.LiveSQL + `
		   AND (disabled = 1 OR unavailable = 1 OR status IS NULL OR status <> 'active')
		 GROUP BY 1`)
	if errQuery != nil {
		return 0, 0, nil, fmt.Errorf("đọc trạng thái credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	byStatus := map[string]int64{}
	for rows.Next() {
		var status string
		var count int64
		if errScan := rows.Scan(&status, &count); errScan != nil {
			return 0, 0, nil, fmt.Errorf("đọc hàng trạng thái credential: %w", errScan)
		}
		byStatus[status] = count
	}
	if errRows := rows.Err(); errRows != nil {
		return 0, 0, nil, fmt.Errorf("duyệt trạng thái credential: %w", errRows)
	}
	return ready, total, byStatus, nil
}

// ------------------------------------------------------------- danh mục CPA

// authRow là một credential trong danh mục.
type authRow struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	BaseURL  string `json:"base_url"`
	Status   string `json:"status"`
	Disabled bool   `json:"disabled"`
	// Ba trường trạng thái sống máy chủ khai, và kết luận Ready tính từ đúng
	// một hàm để màn hình không tự suy diễn.
	StatusMessage string `json:"status_message"`
	Unavailable   bool   `json:"unavailable"`
	RetryAfter    int64  `json:"retry_after"`
	Ready         bool   `json:"ready"`
	Sources       int64  `json:"sources"`
	FirstSeen     int64  `json:"first_seen"`
	LastSeen      int64  `json:"last_seen"`
	HostSeenAt    int64  `json:"host_seen_at"`
	ConfigSeenAt  int64  `json:"config_seen_at"`

	// Số lượt gọi upstream đếm từ chính bảng lượt gọi của plugin, không lấy số
	// máy chủ tự đếm trong bộ nhớ: số đó về 0 ở mỗi lần máy chủ khởi động, nên
	// nó không trả lời được "credential này hỏng bao nhiêu lần hôm nay".
	LogSuccess int64 `json:"log_success"`
	LogFailed  int64 `json:"log_failed"`
}

// providerRow tóm tắt một nhà cung cấp: bao nhiêu credential của nhà đó.
//
// Màn hình đặt hệ số giá cần danh sách này để dựng ô chọn. Thiếu nó, ô chọn
// rỗng và không ai đặt được hệ số theo nhà cung cấp.
type providerRow struct {
	Provider string `json:"provider"`
	Accounts int64  `json:"accounts"`
	Ready    int64  `json:"ready"`
}

// cpaAuths trả danh mục credential ĐANG CÓ trên máy chủ, theo đúng một định
// nghĩa (catalog.LiveSQL). Hàng đã gỡ chỉ trả khi hỏi status=gone, và khi đó
// CHỈ trả hàng đã gỡ: chúng còn trong bảng để nhật ký cũ gọi tên được, nhưng
// không bao giờ lẫn vào danh sách để chọn.
//
// Bản trước có all=1 trả cả hai loại lẫn vào nhau, và trang Bảng giá dùng nó
// để dựng ô chọn credential của hệ số: 206 hàng, 136 trong đó đã gỡ.
func cpaAuths(a *App, c *Ctx) (any, error) {
	where := catalog.LiveSQL
	if c.Str("status") == catalog.StatusGone {
		where = `status = '` + catalog.StatusGone + `'`
	}
	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, provider, kind, label, base_url, status, disabled,
			status_message, unavailable, retry_after, sources,
			first_seen, last_seen, host_seen_at, config_seen_at
		  FROM upstream_accounts
		 WHERE ` + where + `
		 ORDER BY provider, id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh mục credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]authRow, 0, 32)
	for rows.Next() {
		var (
			r                     authRow
			disabled, unavailable int
		)
		if errScan := rows.Scan(&r.ID, &r.Provider, &r.Kind, &r.Label, &r.BaseURL,
			&r.Status, &disabled, &r.StatusMessage, &unavailable, &r.RetryAfter,
			&r.Sources, &r.FirstSeen, &r.LastSeen,
			&r.HostSeenAt, &r.ConfigSeenAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng credential: %w", errScan)
		}
		r.Disabled = disabled != 0
		r.Unavailable = unavailable != 0
		r.Ready = catalog.Ready(r.Status, r.Disabled, r.Unavailable)
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh mục credential: %w", errRows)
	}

	counts, errCounts := attemptCountsByAuth(a)
	if errCounts != nil {
		return nil, errCounts
	}
	providers := map[string]*providerRow{}
	for i := range out {
		if c := counts[out[i].ID]; c != nil {
			out[i].LogSuccess, out[i].LogFailed = c.ok, c.failed
		}
		if out[i].Status == catalog.StatusGone {
			continue
		}
		pr := providers[out[i].Provider]
		if pr == nil {
			pr = &providerRow{Provider: out[i].Provider}
			providers[out[i].Provider] = pr
		}
		pr.Accounts++
		if out[i].Ready {
			pr.Ready++
		}
	}
	var gone int64
	if err := a.DB.SQL().QueryRow(`SELECT COUNT(1) FROM upstream_accounts WHERE status = '` + catalog.StatusGone + `'`).Scan(&gone); err != nil {
		return nil, fmt.Errorf("đếm credential đã gỡ: %w", err)
	}
	providerList := make([]providerRow, 0, len(providers))
	for _, pr := range providers {
		providerList = append(providerList, *pr)
	}
	sort.Slice(providerList, func(i, j int) bool {
		return providerList[i].Provider < providerList[j].Provider
	})

	provLabels := map[string]string{}
	if lRows, errL := a.DB.SQL().Query(`
		SELECT provider, COALESCE(label, ''), COALESCE(status, '')
		  FROM upstream_accounts
		 WHERE provider LIKE 'mkp-%'
		 ORDER BY id`); errL == nil {
		for lRows.Next() {
			var prov, lbl, st string
			if lRows.Scan(&prov, &lbl, &st) == nil {
				prov = strings.TrimSpace(prov)
				lbl = strings.TrimSpace(lbl)
				if prov == "" || lbl == "" {
					continue
				}
				if st == catalog.StatusGone {
					if _, exists := provLabels[prov]; !exists {
						provLabels[prov] = lbl + " · đã gỡ"
					}
				} else {
					provLabels[prov] = lbl
				}
			}
		}
		_ = lRows.Close()
	}
	if sRows, errS := a.DB.SQL().Query(`
		SELECT provider, COALESCE(name, '')
		  FROM extra_sources`); errS == nil {
		for sRows.Next() {
			var prov, name string
			if sRows.Scan(&prov, &name) == nil {
				prov = strings.TrimSpace(prov)
				name = strings.TrimSpace(name)
				if prov != "" && name != "" {
					provLabels[prov] = name
				}
			}
		}
		_ = sRows.Close()
	}

	return map[string]any{
		"auths":           out,
		"providers":       providerList,
		"gone":            gone,
		"provider_labels": provLabels,
	}, nil
}

type authCount struct{ ok, failed int64 }

// attemptCountsByAuth đếm lượt gọi upstream theo credential.
//
// Đếm theo LƯỢT chứ không theo request: một request được gọi lại và phục vụ
// thành công vẫn phải ghi lần hỏng của credential đầu chuỗi, nếu không thì một
// credential hỏng liên tục vẫn hiện sạch sẽ chừng nào còn credential khác đỡ
// cho nó.
func attemptCountsByAuth(a *App) (map[string]*authCount, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT auth_id, SUM(ok), SUM(failed)
		  FROM (SELECT auth_id, failed = 0 AS ok, failed = 1 AS failed FROM attempts WHERE auth_id <> ''
		        UNION ALL
		        SELECT auth_id, ok, failed FROM purged_attempt_totals)
		 GROUP BY auth_id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đếm lượt gọi theo credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]*authCount{}
	for rows.Next() {
		var id string
		var c authCount
		if errScan := rows.Scan(&id, &c.ok, &c.failed); errScan != nil {
			return nil, fmt.Errorf("đọc hàng đếm lượt gọi: %w", errScan)
		}
		out[id] = &c
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt đếm lượt gọi: %w", errRows)
	}
	return out, nil
}

func cpaModels(a *App, c *Ctx) (any, error) {
	models, errModels := catalog.ServedModels(a.DB)
	if errModels != nil {
		return nil, errModels
	}
	if own, errOwn := store.OwnServedModels(a.DB); errOwn == nil && len(own) > 0 {
		seen := make(map[string]bool, len(models))
		for _, m := range models {
			seen[strings.ToLower(strings.TrimSpace(m.Model))] = true
		}
		for _, om := range own {
			k := strings.ToLower(strings.TrimSpace(om.Model))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			models = append(models, catalog.Model{
				Model: om.Model, OwnedBy: om.Provider, ProviderHint: om.Provider, SeenAt: om.SeenAt,
			})
		}
	}
	return map[string]any{"models": a.phânLoạiModel(models)}, nil
}

// modelView là một model trong danh sách chọn. Kind rỗng là model CPA chạy được, "combo" là combo
// của MKP hay của model-router, "plugin" là model chỉ có ở trang API bổ sung.
type modelView struct {
	catalog.Model
	Kind string
}

func (a *App) phânLoạiModel(models []catalog.Model) []modelView {
	out := make([]modelView, 0, len(models))
	seen := map[string]bool{}
	for _, m := range models {
		row := modelView{Model: m}
		_, own := a.Combo.Book().Find(m.Model)
		switch {
		case own || m.OwnedBy == ownerRouter:
			row.Kind = "combo"
		case m.OwnedBy == ownerSelf:
			// Combo đã xoá mà CPA chưa hỏi lại danh sách.
			continue
		case strings.HasPrefix(m.OwnedBy, "mkp-"):
			row.Kind = "plugin"
		}
		seen[strings.ToLower(m.Model)] = true
		out = append(out, row)
	}
	for _, c := range a.Combo.Book().All() {
		if !seen[strings.ToLower(c.Alias)] {
			out = append(out, modelView{Model: catalog.Model{Model: c.Alias, OwnedBy: ownerSelf, SeenAt: c.UpdatedAt}, Kind: "combo"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model.Model < out[j].Model.Model })
	return out
}

func cpaSync(a *App, c *Ctx) (any, error) {
	if a.Sync == nil {
		return nil, fmt.Errorf("%w: chưa gắn đường quét danh mục", errUnavailable)
	}
	// force = true: người vận hành bấm "quét lại" phải thấy kết quả của lần vừa
	// bấm, không phải bản chụp còn trong hạn dùng lại.
	report, errSync := a.Sync(context.Background(), true)
	if errSync != nil {
		return nil, errSync
	}
	return map[string]any{"report": report}, nil
}

// ------------------------------------------------------------- trang và ảnh

// adminPage trả một tệp TĨNH, như nhau ở mọi lượt mở. Đường /v0/resource không có khoá
// quản trị nào đứng trước, nên không số liệu hay cài đặt nào được đi qua nó; trang tự hỏi
// phần ấy sau khi có khoá.
//
// Mỗi thứ tiếng là một tệp riêng: index.html tiếng Anh, vi.html tiếng Việt.
func adminPage(a *App, c *Ctx) (any, error) {
	return Response{
		Status:      http.StatusOK,
		ContentType: "text/html; charset=utf-8",
		Body:        web.AdminHTML(ngônNgữCủaTệp(c.Path)),
	}, nil
}

func brandAsset(a *App, c *Ctx) (any, error) {
	// Tên tệp đi qua tham số truy vấn chứ không qua đường dẫn: máy chủ từ chối
	// mọi tuyến có tham số trên đường dẫn.
	//
	// Thiếu tên thì trả logo đặc nền. Trường Logo trong metadata đăng ký là
	// một đường dẫn trần, và panel có thể bỏ phần truy vấn khi dựng lại địa
	// chỉ, nên tuyến này phải trả lời được cả khi không ai nói tên tệp.
	name := c.Str("name")
	if name == "" {
		name = brand.Logo
	}
	data, contentType, ok := brand.Asset(name)
	if !ok {
		return nil, store.ErrNotFound
	}
	return Response{Status: http.StatusOK, ContentType: contentType, Body: data}, nil
}
