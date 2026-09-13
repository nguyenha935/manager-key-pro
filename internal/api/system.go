package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/brand"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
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

func settingsGet(a *App, c *Ctx) (any, error) {
	values, errRead := readSettings(a)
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
	// Một giao dịch cho cả lô: ghi được nửa số khoá rồi hỏng sẽ để lại một cấu
	// hình chưa từng ai đặt.
	errTx := a.DB.Tx(func(tx *sql.Tx) error {
		for key, value := range in {
			if _, errExec := tx.Exec(`
				INSERT INTO settings (key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
				key, value); errExec != nil {
				return fmt.Errorf("ghi cài đặt %q: %w", key, errExec)
			}
		}
		return nil
	})
	if errTx != nil {
		return nil, errTx
	}
	values, errRead := readSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	return map[string]any{"settings": values}, nil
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

func stats(a *App, c *Ctx) (any, error) {
	now := store.Now()
	from := c.Int("from", now-24*60*60*1000)
	to := c.Int("to", now)

	var (
		requests, ok, failed             int64
		tokens, cost, charged, uncovered int64
		cacheRead, cacheWrite, lastAt    int64
	)
	// Một câu duy nhất, đọc từ request_view: mọi con số tiền của một request
	// chỉ có một nguồn, và đây là chỗ cộng nó.
	errRow := a.DB.SQL().QueryRow(`
		SELECT COUNT(*),
			COALESCE(SUM(CASE WHEN outcome = 'ok' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(SUM(charged_micro), 0),
			COALESCE(SUM(uncovered_micro), 0),
			COALESCE(SUM(cache_read), 0),
			COALESCE(SUM(cache_write), 0),
			COALESCE(MAX(started_at), 0)
		  FROM request_view
		 WHERE started_at BETWEEN ? AND ?`, from, to).
		Scan(&requests, &ok, &failed, &tokens, &cost, &charged, &uncovered,
			&cacheRead, &cacheWrite, &lastAt)
	if errRow != nil {
		return nil, fmt.Errorf("đọc thống kê: %w", errRow)
	}

	// Tiền đã thu tách làm hai đường: trừ vào hạn mức của gói, và trừ vào ví.
	// request_view cộng chúng lại thành một số vì màn hình log chỉ cần tổng, còn
	// ở đây hai đường là hai câu chuyện khác nhau — gói hết chỗ thì tiền chảy
	// sang ví, và người vận hành phải thấy được lúc nó bắt đầu chảy.
	var chargedQuota, chargedWallet int64
	errSplit := a.DB.SQL().QueryRow(`
		SELECT COALESCE(SUM(s.charged_quota_micro_equiv), 0),
			COALESCE(SUM(s.charged_wallet_micro), 0)
		  FROM settlements s
		  JOIN requests r ON r.request_id = s.request_id
		 WHERE r.started_at BETWEEN ? AND ?`, from, to).
		Scan(&chargedQuota, &chargedWallet)
	if errSplit != nil {
		return nil, fmt.Errorf("đọc thống kê theo đường thu: %w", errSplit)
	}

	rows, errQuery := a.DB.SQL().Query(`
		SELECT error_code, COUNT(*) AS hits
		  FROM request_view
		 WHERE started_at BETWEEN ? AND ? AND outcome = 'failed' AND error_code <> ''
		 GROUP BY error_code
		 ORDER BY hits DESC
		 LIMIT 20`, from, to)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc thống kê lỗi: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	type errorCount struct {
		Code string `json:"code"`
		Hits int64  `json:"hits"`
	}
	errorCounts := make([]errorCount, 0, 20)
	for rows.Next() {
		var e errorCount
		if errScan := rows.Scan(&e.Code, &e.Hits); errScan != nil {
			return nil, fmt.Errorf("đọc hàng thống kê lỗi: %w", errScan)
		}
		errorCounts = append(errorCounts, e)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt thống kê lỗi: %w", errRows)
	}

	return map[string]any{
		"from":                 from,
		"to":                   to,
		"requests":             requests,
		"ok":                   ok,
		"failed":               failed,
		"total_tokens":         tokens,
		"cost_micro":           cost,
		"charged_micro":        charged,
		"uncovered_micro":      uncovered,
		"charged_quota_micro":  chargedQuota,
		"charged_wallet_micro": chargedWallet,
		"cache_read_tokens":    cacheRead,
		"cache_write_tokens":   cacheWrite,
		"last_request_at":      lastAt,
		"errors":               errorCounts,
	}, nil
}

// ------------------------------------------------------------- danh mục CPA

// authRow là một credential trong danh mục.
type authRow struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"`
	Kind         string `json:"kind"`
	Label        string `json:"label"`
	BaseURL      string `json:"base_url"`
	Status       string `json:"status"`
	Disabled     bool   `json:"disabled"`
	Sources      int64  `json:"sources"`
	FirstSeen    int64  `json:"first_seen"`
	LastSeen     int64  `json:"last_seen"`
	HostSeenAt   int64  `json:"host_seen_at"`
	ConfigSeenAt int64  `json:"config_seen_at"`
}

func cpaAuths(a *App, c *Ctx) (any, error) {
	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, provider, kind, label, base_url, status, disabled, sources,
			first_seen, last_seen, host_seen_at, config_seen_at
		  FROM upstream_accounts
		 ORDER BY provider, id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh mục credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]authRow, 0, 32)
	for rows.Next() {
		var (
			r        authRow
			disabled int
		)
		if errScan := rows.Scan(&r.ID, &r.Provider, &r.Kind, &r.Label, &r.BaseURL,
			&r.Status, &disabled, &r.Sources, &r.FirstSeen, &r.LastSeen,
			&r.HostSeenAt, &r.ConfigSeenAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng credential: %w", errScan)
		}
		r.Disabled = disabled != 0
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh mục credential: %w", errRows)
	}
	return map[string]any{"auths": out}, nil
}

func cpaModels(a *App, c *Ctx) (any, error) {
	models, errModels := catalog.ServedModels(a.DB)
	if errModels != nil {
		return nil, errModels
	}
	return map[string]any{"models": models}, nil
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

func adminPage(a *App, c *Ctx) (any, error) {
	return Response{
		Status:      http.StatusOK,
		ContentType: "text/html; charset=utf-8",
		Body:        web.AdminHTML(),
	}, nil
}

func brandAsset(a *App, c *Ctx) (any, error) {
	// Tên tệp đi qua tham số truy vấn chứ không qua đường dẫn: máy chủ từ chối
	// mọi tuyến có tham số trên đường dẫn.
	name, errName := c.Require("name")
	if errName != nil {
		return nil, errName
	}
	data, contentType, ok := brand.Asset(name)
	if !ok {
		return nil, store.ErrNotFound
	}
	return Response{Status: http.StatusOK, ContentType: contentType, Body: data}, nil
}
