package catalog

import (
	"fmt"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// NGUỒN CỦA TỪNG MODEL: model nào chạy được trên credential nào.
//
// Máy chủ KHÔNG nói điều này cho plugin: host.auth.list không mang danh sách
// model, và /v1/models chỉ ghi một nhà cung cấp cho mỗi model. Đo ngày
// 2026-11-26: claude-opus-5-5 ghi "anthropic" trong /v1/models, nhưng ba ngày
// qua chạy thật trên kiro 38 lượt và devin 17 lượt.
//
// Nguồn chính xác duy nhất là chính máy chủ lúc chọn credential: mỗi lượt nó
// đưa cho plugin đúng tập credential phục vụ được model của lượt ấy. Bảng này
// gom hai thứ:
//
//   - tập ứng viên của mỗi lượt chọn credential (NoteModelCandidates), và
//   - credential đã chạy thật cho mỗi model trong sổ request (cả tên model
//     khách hỏi lẫn tên đã giải), đọc tăng dần theo mốc.
//
// Ghi KHÔNG nằm trên đường nóng: lượt chọn credential chỉ ghi vào bộ nhớ, vòng
// nền xả xuống bảng.

// ModelSourceWindow là độ tươi của một cặp model–credential: cặp không thấy lại
// trong khoảng này thì không còn là bằng chứng.
const ModelSourceWindow int64 = 30 * 24 * 3600 * 1000

// maxPendingSources chặn bộ nhớ chờ xả: quá ngưỡng thì bỏ cặp mới tới lượt xả
// sau. Một lượt xả thường chỉ có vài trăm cặp.
const maxPendingSources = 20000

type nguồnChờ struct {
	provider string
	at       int64
}

var (
	nguồnMu       sync.Mutex
	nguồnChờXả    = map[[2]string]nguồnChờ{}
	mốcSổRequest  int64
	đãĐọcSổLầnĐầu bool
)

// NoteModelCandidates ghi vào bộ nhớ tập ứng viên máy chủ đưa cho một lượt gọi
// model. Không chạm cơ sở dữ liệu.
func NoteModelCandidates(model string, candidates []scheduler.Candidate) {
	model = strings.TrimSpace(model)
	if model == "" || len(candidates) == 0 {
		return
	}
	now := store.Now()
	nguồnMu.Lock()
	defer nguồnMu.Unlock()
	for _, c := range candidates {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			continue
		}
		k := [2]string{model, id}
		if _, có := nguồnChờXả[k]; !có && len(nguồnChờXả) >= maxPendingSources {
			continue
		}
		nguồnChờXả[k] = nguồnChờ{provider: strings.TrimSpace(c.Provider), at: now}
	}
}

// FlushModelSources xả phần ứng viên đang chờ và đọc thêm phần mới của sổ
// request. Lần đầu sau khi khởi động đọc lại trọn ModelSourceWindow của sổ.
func FlushModelSources(db *store.DB, now int64) error {
	if db == nil {
		return nil
	}
	nguồnMu.Lock()
	chờ := nguồnChờXả
	nguồnChờXả = map[[2]string]nguồnChờ{}
	từ := mốcSổRequest
	if !đãĐọcSổLầnĐầu {
		từ = now - ModelSourceWindow
	}
	nguồnMu.Unlock()

	if err := flushModelSources(db, chờ, từ, now); err != nil {
		// Xả hỏng thì trả phần chờ lại bộ nhớ cho lượt sau, không đánh rơi.
		nguồnMu.Lock()
		for k, v := range chờ {
			if _, có := nguồnChờXả[k]; !có && len(nguồnChờXả) < maxPendingSources {
				nguồnChờXả[k] = v
			}
		}
		nguồnMu.Unlock()
		return err
	}
	return nil
}

func flushModelSources(db *store.DB, chờ map[[2]string]nguồnChờ, từ, now int64) error {
	const upsert = `INSERT INTO model_sources (model, auth_id, provider, last_seen)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(model, auth_id) DO UPDATE SET
			provider = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE model_sources.provider END,
			last_seen = MAX(model_sources.last_seen, excluded.last_seen)`
	for k, v := range chờ {
		if _, err := db.SQL().Exec(upsert, k[0], k[1], v.provider, v.at); err != nil {
			return fmt.Errorf("ghi nguồn model %s: %w", k[0], err)
		}
	}
	// Sổ request: cả tên model khách hỏi (bí danh như "bao-an") lẫn tên đã
	// giải, vì danh sách model trả cho khách mang tên khách hỏi.
	for _, cột := range []string{"model_requested", "model_resolved"} {
		if _, err := db.SQL().Exec(`
			INSERT INTO model_sources (model, auth_id, provider, last_seen)
			SELECT `+cột+`, selected_auth_id, COALESCE(auth_provider, ''), MAX(started_at)
			  FROM requests
			 WHERE started_at > ? AND started_at <= ? AND selected_auth_id <> '' AND `+cột+` <> ''
			 GROUP BY `+cột+`, selected_auth_id
			ON CONFLICT(model, auth_id) DO UPDATE SET
				provider = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE model_sources.provider END,
				last_seen = MAX(model_sources.last_seen, excluded.last_seen)`, từ, now); err != nil {
			return fmt.Errorf("đọc nguồn model từ sổ request (%s): %w", cột, err)
		}
	}
	nguồnMu.Lock()
	mốcSổRequest = now
	đãĐọcSổLầnĐầu = true
	nguồnMu.Unlock()
	return nil
}

// SourceCred là một credential phục vụ được một model.
type SourceCred struct {
	ID       string
	Provider string
}

// ModelSources đọc bản đồ model → credential còn tươi.
//
// Trả hai thứ: credential DÙNG ĐƯỢC của mỗi model (còn trong danh mục, không bị
// TẮT), và tập model ĐÃ CÓ bằng chứng nguồn. Model có bằng chứng mà không còn
// credential nào dùng được thì chắc chắn không chạy được; model chưa có bằng
// chứng thì chưa biết.
//
// Credential đang tạm không dùng được (cooldown, hết hạn mức ở nhà cung cấp,
// lỗi 503 tạm thời) VẪN tính là dùng được: đó là chuyện tạm, gọi lại là chạy,
// không phải lý do để model biến khỏi danh sách.
func isOwnSourceRow(provider, authID string) bool {
	if _, _, ok := plans.OwnProviderSourceID(provider); ok {
		return true
	}
	if plans.IsLegacyOwnFamily(provider) {
		return true
	}
	_, ok := plans.ProviderFromOwnAuthID(authID)
	return ok
}

func ModelSources(db *store.DB, now int64) (map[string][]SourceCred, map[string]bool, error) {
	return readModelSources(db, now, false)
}

// CPAModelSources giống ModelSources nhưng bỏ qua mọi hàng thuộc nguồn riêng
// của MKP (mkp-*), để nhánh CPA ở danh sách model không bị vết model_sources
// của nguồn riêng che khuất gợi ý host_models trên các model kép.
func CPAModelSources(db *store.DB, now int64) (map[string][]SourceCred, map[string]bool, error) {
	return readModelSources(db, now, true)
}

func readModelSources(db *store.DB, now int64, skipOwn bool) (map[string][]SourceCred, map[string]bool, error) {
	rows, err := db.SQL().Query(`
		SELECT ms.model, ms.auth_id, COALESCE(ua.provider, ms.provider),
		       CASE WHEN ua.id IS NOT NULL AND ua.disabled = 0 AND ua.`+LiveSQL+` THEN 1 ELSE 0 END
		  FROM model_sources ms LEFT JOIN upstream_accounts ua ON ua.id = ms.auth_id
		 WHERE ms.last_seen > ?`, now-ModelSourceWindow)
	if err != nil {
		return nil, nil, fmt.Errorf("đọc nguồn model: %w", err)
	}
	type rowItem struct {
		model string
		cred  SourceCred
		alive bool
		bmSrc string
	}
	var items []rowItem
	bmNeed := map[string]bool{}
	for rows.Next() {
		var it rowItem
		var sống int
		if err := rows.Scan(&it.model, &it.cred.ID, &it.cred.Provider, &sống); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		if skipOwn && isOwnSourceRow(it.cred.Provider, it.cred.ID) {
			continue
		}
		it.alive = sống == 1
		if !it.alive {
			if srcID, ok := plans.VirtualBorrowSourceID(it.cred.ID); ok {
				it.bmSrc = srcID
				bmNeed[srcID] = true
			}
		}
		items = append(items, it)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return nil, nil, errRows
	}
	_ = rows.Close()

	// Khoá mượn ảo ":bm-" không có hàng riêng trong upstream_accounts; đối chiếu
	// trạng thái sống qua hàng đại diện nguồn gốc <sourceID> của nó.
	bmAlive := map[string]string{}
	if len(bmNeed) > 0 {
		args := make([]any, 0, len(bmNeed))
		for id := range bmNeed {
			args = append(args, id)
		}
		ph := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
		bmRows, errBM := db.SQL().Query(`SELECT id, provider FROM upstream_accounts
			WHERE disabled = 0 AND `+LiveSQL+` AND id IN (`+ph+`)`, args...)
		if errBM != nil {
			return nil, nil, fmt.Errorf("đọc nguồn gốc cho khoá mượn ảo: %w", errBM)
		}
		for bmRows.Next() {
			var id, prov string
			if err := bmRows.Scan(&id, &prov); err != nil {
				_ = bmRows.Close()
				return nil, nil, err
			}
			bmAlive[id] = prov
		}
		if errBM := bmRows.Err(); errBM != nil {
			_ = bmRows.Close()
			return nil, nil, errBM
		}
		_ = bmRows.Close()
	}

	dùng := map[string][]SourceCred{}
	biết := map[string]bool{}
	for _, it := range items {
		biết[it.model] = true
		if !it.alive && it.bmSrc != "" {
			if prov, ok := bmAlive[it.bmSrc]; ok {
				it.alive = true
				if prov != "" {
					it.cred.Provider = prov
				}
			}
		}
		if it.alive {
			dùng[it.model] = append(dùng[it.model], it.cred)
		}
	}
	return dùng, biết, nil
}

// LiveCredsOfProviders trả credential còn trong danh mục, không bị tắt, của
// các nhà cung cấp cho trước. Dùng khi một model chưa có bằng chứng nguồn nào.
func LiveCredsOfProviders(db *store.DB, providers []string) ([]SourceCred, error) {
	if len(providers) == 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(providers)), ",")
	args := make([]any, 0, len(providers))
	for _, p := range providers {
		args = append(args, p)
	}
	rows, err := db.SQL().Query(`SELECT id, provider FROM upstream_accounts
		WHERE disabled = 0 AND `+LiveSQL+` AND provider IN (`+ph+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("đọc credential theo nhà cung cấp: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SourceCred
	for rows.Next() {
		var c SourceCred
		if err := rows.Scan(&c.ID, &c.Provider); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
