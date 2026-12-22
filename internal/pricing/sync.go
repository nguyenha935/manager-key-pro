package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// SettingSyncState giữ báo cáo lần đồng bộ gần nhất, dạng JSON. Giao diện đọc
// nó để nói được "lần trước chạy lúc nào, vì lý do gì, nguồn nào hỏng vì sao".
const SettingSyncState = "pricing_sync_state"

// maxModelsPerSource chặn một nguồn bị hỏng hoặc bị dựng chuyện làm phình
// bảng giá.
const maxModelsPerSource = 20_000

// minHealthyRows là ngưỡng để coi bảng cũ của một nguồn là "đang khoẻ". Dưới
// ngưỡng này thì không có gì để so, nên phép canh danh mục hụt không chạy.
const minHealthyRows = 100

// syncTimeout là hạn của một lượt đồng bộ. Ba nguồn công khai, mỗi nguồn một
// tệp vài chục megabyte, cộng mỗi nhà cung cấp một lần hỏi /v1/models.
const syncTimeout = 5 * time.Minute

// syncCooldown là khoảng nghỉ giữa hai lượt đồng bộ NỀN. Các sự kiện xin đồng
// bộ có thể dồn dập (một loạt request cùng gặp model chưa có giá), và một
// lượt vừa chạy xong thì lượt kế không có gì mới để tải. Nút bấm của người
// vận hành đi đường SyncAll, không qua khoảng nghỉ này.
const syncCooldown = 10 * time.Minute

// userAgent nhận diện lưu lượng đồng bộ với các danh mục công khai.
const userAgent = "manager-key-pro/1.0 (price sync)"

// httpClient chỉ phục vụ đường đồng bộ. Nó KHÔNG bao giờ nằm trên đường
// request: đồng bộ chạy từ luồng nền hoặc từ nút bấm của người vận hành.
var httpClient = &http.Client{Timeout: 30 * time.Second}

// httpGet là chỗ nối để phép kiểm trỏ vào máy chủ giả.
var httpGet = func(ctx context.Context, url string) ([]byte, error) {
	req, errReq := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if errReq != nil {
		return nil, fmt.Errorf("dựng yêu cầu %s: %w", url, errReq)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, errDo := httpClient.Do(req)
	if errDo != nil {
		return nil, fmt.Errorf("gọi %s: %w", url, errDo)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s trả %d", url, resp.StatusCode)
	}
	body, errRead := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if errRead != nil {
		return nil, fmt.Errorf("đọc thân trả lời %s: %w", url, errRead)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("%s trả thân rỗng", url)
	}
	return body, nil
}

// SourceReport là kết quả của một nguồn.
type SourceReport struct {
	Source string `json:"source"`
	OK     bool   `json:"ok"`
	// State: ok | error | degraded | empty. Cột này để ĐO chứ không để quyết:
	// tỷ lệ degraded cao lên nghĩa là nguồn đang trả trang thiếu chứ không
	// phải danh mục của họ co lại thật. empty là nguồn trả lời được nhưng
	// không công bố giá nào (đa số endpoint nhà cung cấp là vậy), không phải
	// một sự cố.
	State    string `json:"state"`
	Models   int    `json:"models"`
	Rejected int    `json:"rejected,omitempty"`
	Error    string `json:"error,omitempty"`
	SyncedAt int64  `json:"synced_at"`
}

// SyncReport là kết quả cả lượt đồng bộ.
//
// Errors gom lỗi của MỌI nguồn. Một nguồn hỏng không được phép biến mất khỏi
// câu trả lời: người vận hành phải thấy bảng giá đang thiếu nguồn nào.
type SyncReport struct {
	At int64 `json:"at"`
	// Reason ghi lượt này chạy vì sự kiện gì: khởi động, model mới, model chưa
	// có giá, hay người vận hành bấm nút.
	Reason  string         `json:"reason,omitempty"`
	Sources []SourceReport `json:"sources"`
	// AutoMapped và AutoCleared là số hàng tên gọi khác lượt quét vừa ghi và
	// vừa bỏ. FreeModels là các model không tìm được ứng viên nào, tức các
	// model đang được phục vụ không công.
	AutoMapped  int      `json:"auto_mapped,omitempty"`
	AutoCleared int      `json:"auto_cleared,omitempty"`
	FreeModels  []string `json:"free_models,omitempty"`
	Errors      []string `json:"errors,omitempty"`
}

var (
	// syncMu: một lượt đồng bộ một lúc. Nút bấm và lượt nền không được ghi
	// chồng lên nhau trong cùng bảng.
	syncMu sync.Mutex
	// syncPending đúng khi một lượt nền đang chờ hoặc đang chạy.
	syncPending atomic.Bool
	// lastSyncAt là mốc lượt gần nhất (ms), để khoảng nghỉ tính được. Bằng 0
	// khi tiến trình vừa lên; lúc đó đọc lại từ báo cáo đã lưu.
	lastSyncAt atomic.Int64
)

// SyncAll chạy mọi nguồn NGAY và trả báo cáo. Đây là đường của nút bấm.
func SyncAll(ctx context.Context, db *store.DB) (SyncReport, error) {
	return syncAll(ctx, db, "người vận hành bấm đồng bộ")
}

// RequestSync xin một lượt đồng bộ NỀN vì một sự kiện vừa xảy ra.
//
// Không có vòng định kỳ nào trong plugin: bảng giá chỉ được hỏi lại khi có lý
// do, và lý do đi vào báo cáo. Trả về true khi một lượt thật sự được bắt đầu;
// false khi còn trong khoảng nghỉ, khi đã có lượt nền đang chạy, hoặc khi
// plugin chưa gắn vào máy chủ (chưa có đường dẫn cấu hình, tức là phép kiểm
// hoặc công cụ dựng tạm, không phải bản đang phục vụ).
func RequestSync(db *store.DB, reason string) bool {
	if db == nil || configPath() == "" {
		return false
	}
	now := store.Now()
	if lastSyncAt.Load() == 0 {
		lastSyncAt.CompareAndSwap(0, savedSyncAt(db))
	}
	if last := lastSyncAt.Load(); last > 0 && now-last < syncCooldown.Milliseconds() {
		return false
	}
	if !syncPending.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer syncPending.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
		defer cancel()
		report, errSync := syncAll(ctx, db, reason)
		if errSync != nil {
			log.Printf("[mkp] đồng bộ giá nền (%s): %v", reason, errSync)
			return
		}
		for _, result := range report.Sources {
			if result.OK {
				log.Printf("[mkp] đồng bộ giá (%s) %s: %d model", reason, result.Source, result.Models)
			}
		}
	}()
	return true
}

// SyncPending cho biết có lượt đồng bộ nền đang chạy không.
func SyncPending() bool { return syncPending.Load() }

// savedSyncAt đọc mốc của lượt gần nhất từ báo cáo đã lưu, để một lần khởi
// động lại không kéo theo một lượt tải ba danh mục nếu vừa mới tải xong.
func savedSyncAt(db *store.DB) int64 {
	var raw string
	if err := db.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingSyncState).Scan(&raw); err != nil {
		return 0
	}
	var report SyncReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		return 0
	}
	return report.At
}

// syncAll chạy cả các nguồn rồi ghi lại trạng thái lần chạy.
//
// CÁCH LY LỖI TỪNG NGUỒN: một nguồn chết không chặn nguồn khác, và cũng không
// xoá các hàng cũ của chính nó. Bảng của một nguồn chỉ được thay khi lần tải
// và lần đọc của nguồn ấy đều trót lọt, vì một câu trả lời rỗng là sự cố chứ
// không phải một sự thật mới.
func syncAll(ctx context.Context, db *store.DB, reason string) (SyncReport, error) {
	if db == nil {
		return SyncReport{}, fmt.Errorf("đồng bộ giá: chưa có kết nối cơ sở dữ liệu")
	}
	syncMu.Lock()
	defer syncMu.Unlock()

	all := append([]Source{}, sources...)
	// Nguồn chính nhà cung cấp đọc từ config.yaml ở MỖI lần đồng bộ, không giữ
	// lại: người vận hành thêm một endpoint là lần đồng bộ kế đã hỏi nó.
	extra, errProvider := providerSources(configPath())
	if errProvider != nil {
		log.Printf("[mkp] nguồn giá nhà cung cấp: %v", errProvider)
	}
	all = append(all, extra...)
	report := SyncReport{At: store.Now(), Reason: reason, Sources: make([]SourceReport, 0, len(all))}
	if errProvider != nil {
		report.Errors = append(report.Errors, "nhà cung cấp: "+errProvider.Error())
	}
	for _, src := range all {
		result := syncSource(ctx, db, src)
		if result.Error != "" && result.State != "empty" {
			report.Errors = append(report.Errors, src.ID+": "+result.Error)
			log.Printf("[mkp] đồng bộ giá %s: %s", src.ID, result.Error)
		}
		report.Sources = append(report.Sources, result)
	}
	lastSyncAt.Store(report.At)
	// Hồ ứng viên vừa đổi, nên đây là thời điểm duy nhất một phép tự map có thể
	// trở nên khả thi hoặc trở nên sai. Lượt quét đi cùng lượt đồng bộ chứ
	// không có nhịp riêng, và tuyệt đối không nằm trên đường request.
	if sweep, errSweep := SweepAutoAlias(db); errSweep != nil {
		report.Errors = append(report.Errors, "tự map giá: "+errSweep.Error())
		log.Printf("[mkp] tự map giá: %v", errSweep)
	} else {
		report.AutoMapped = len(sweep.Added)
		report.AutoCleared = len(sweep.Cleared)
		report.FreeModels = sweep.Skipped
		for _, m := range sweep.Added {
			log.Printf("[mkp] tự map giá: %s dùng giá của %s (%s)", m.Model, m.Target, m.Reason())
		}
	}
	if errState := saveSyncState(db, report); errState != nil {
		report.Errors = append(report.Errors, errState.Error())
		return report, errState
	}
	return report, nil
}

// syncSource chạy đúng một nguồn. Nó KHÔNG trả lỗi: mọi hỏng hóc thành một
// hàng báo cáo, vì người gọi phải đi tiếp tới nguồn kế.
func syncSource(ctx context.Context, db *store.DB, src Source) SourceReport {
	fail := func(state, format string, args ...any) SourceReport {
		return SourceReport{
			Source: src.ID, State: state,
			Error: fmt.Sprintf(format, args...), SyncedAt: store.Now(),
		}
	}

	fetch := func() ([]byte, error) { return httpGet(ctx, src.URL) }
	if src.Fetch != nil {
		fetch = func() ([]byte, error) { return src.Fetch(ctx) }
	}
	raw, errFetch := fetch()
	if errFetch != nil {
		return fail("error", "%v", errFetch)
	}
	parsed, errParse := src.Parse(raw)
	if errParse != nil {
		return fail("error", "%v", errParse)
	}
	rows, rejected := normalizeRows(parsed)
	if len(rows) == 0 {
		if rejected == 0 && isProviderSource(src.ID) {
			// Endpoint trả lời được nhưng không kèm giá nào: đa số nhà cung cấp
			// bên thứ ba là vậy. Đó là "không có bảng giá ở đây", không phải sự
			// cố, và không được làm đỏ cả lượt đồng bộ.
			return fail("empty", "endpoint không công bố giá")
		}
		return fail("error", "không có hàng giá dùng được (%d hàng bị loại), giữ nguyên bảng cũ", rejected)
	}

	// Không thay một bản chụp đang khoẻ bằng một tệp hụt. Danh mục công khai
	// thỉnh thoảng trả một trang thiếu mà vẫn kèm mã 200; giữ bản chụp tốt
	// gần nhất an toàn hơn là lặng lẽ làm hàng trăm model mất giá.
	if previous, errCount := countSource(db, src.ID); errCount == nil && previous >= minHealthyRows {
		floor := previous / 2
		if floor < minHealthyRows {
			floor = minHealthyRows
		}
		if len(rows) < floor {
			result := fail("degraded", "danh mục hụt: %d hàng, lần trước %d, giữ nguyên bảng cũ", len(rows), previous)
			result.Rejected = rejected
			return result
		}
	}
	if len(rows) > maxModelsPerSource {
		rows = rows[:maxModelsPerSource]
	}
	if errWrite := replaceSource(db, src.ID, rows); errWrite != nil {
		return fail("error", "%v", errWrite)
	}
	return SourceReport{
		Source: src.ID, OK: true, State: "ok",
		Models: len(rows), Rejected: rejected, SyncedAt: store.Now(),
	}
}

// normalizeRows đưa tên model về dạng lưu và loại các hàng không dùng được.
//
// Một hàng hỏng KHÔNG được làm hỏng cả nguồn: lỗi mức nguồn dành cho tài liệu
// không đọc nổi, còn một bản ghi méo chỉ mất chính nó.
func normalizeRows(rows []BaseRow) ([]BaseRow, int) {
	out := make([]BaseRow, 0, len(rows))
	rejected := 0
	for _, row := range rows {
		row.Model = Canonical(row.Model)
		if row.Model == "" || len(row.Model) > 200 || !rowComplete(row) {
			rejected++
			continue
		}
		out = append(out, row)
	}
	return dedupeRows(out), rejected
}

func countSource(db *store.DB, source string) (int, error) {
	var n int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM pricing_base WHERE source = ?`, source).Scan(&n); err != nil {
		return 0, fmt.Errorf("đếm hàng giá của nguồn %s: %w", source, err)
	}
	return n, nil
}

// replaceSource thay trọn bảng của một nguồn trong MỘT giao dịch.
//
// Xoá rồi ghi nửa chừng sẽ để lại một nguồn cụt, và phép canh danh mục hụt ở
// lần sau sẽ đọc chính con số cụt đó làm mốc so sánh.
func replaceSource(db *store.DB, source string, rows []BaseRow) error {
	now := store.Now()
	err := db.Tx(func(tx *sql.Tx) error {
		if _, errDel := tx.Exec(`DELETE FROM pricing_base WHERE source = ?`, source); errDel != nil {
			return fmt.Errorf("xoá bảng giá cũ: %w", errDel)
		}
		stmt, errPrepare := tx.Prepare(`
			INSERT INTO pricing_base
				(source, model, input_per_mtok, output_per_mtok,
				 cached_per_mtok, cache_creation_per_mtok, per_call_credit, is_publisher, synced_at)
			VALUES (?,?,?,?,?,?,?,?,?)`)
		if errPrepare != nil {
			return fmt.Errorf("dựng câu ghi giá: %w", errPrepare)
		}
		defer func() { _ = stmt.Close() }()
		// Bậc giá của các hàng vừa xoá đã mất theo khoá ngoại.
		for _, row := range rows {
			publisher := 0
			if row.IsPublisher {
				publisher = 1
			}
			if _, errExec := stmt.Exec(source, row.Model,
				nullable(row.InputPerMtok), nullable(row.OutputPerMtok),
				nullable(row.CachedPerMtok), nullable(row.CacheCreationPerMtok),
				nullable(row.PerCallCredit),
				publisher, now); errExec != nil {
				return fmt.Errorf("ghi giá %s: %w", row.Model, errExec)
			}
			for _, tier := range row.Tiers {
				if _, errExec := tx.Exec(`
					INSERT INTO pricing_base_tiers
						(source, model, above_tokens, input_per_mtok, output_per_mtok,
						 cached_per_mtok, cache_creation_per_mtok)
					VALUES (?,?,?,?,?,?,?)`, source, row.Model, tier.Above,
					nullable(tier.InputPerMtok), nullable(tier.OutputPerMtok),
					nullable(tier.CachedPerMtok), nullable(tier.CacheCreationPerMtok)); errExec != nil {
					return fmt.Errorf("ghi bậc giá %s: %w", row.Model, errExec)
				}
			}
		}
		// Loại model đi CÙNG giao dịch với bảng giá của nguồn ấy: một nguồn
		// thay xong nửa chừng không được để lại loại model của lần đồng bộ cũ.
		if _, errDel := tx.Exec(`DELETE FROM model_modes WHERE source = ?`, source); errDel != nil {
			return fmt.Errorf("xoá loại model cũ: %w", errDel)
		}
		for _, row := range rows {
			if row.Mode == "" {
				continue
			}
			if _, errExec := tx.Exec(
				`INSERT INTO model_modes (source, model, mode) VALUES (?,?,?)`,
				source, row.Model, row.Mode); errExec != nil {
				return fmt.Errorf("ghi loại model %s: %w", row.Model, errExec)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("thay bảng giá nguồn %s: %w", source, err)
	}
	return nil
}

// nullable giữ nguyên nghĩa "nguồn không nêu" khi đi xuống SQL.
func nullable(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func saveSyncState(db *store.DB, report SyncReport) error {
	raw, errMarshal := json.Marshal(report)
	if errMarshal != nil {
		return fmt.Errorf("đóng gói trạng thái đồng bộ giá: %w", errMarshal)
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SettingSyncState, string(raw)); errExec != nil {
		return fmt.Errorf("ghi trạng thái đồng bộ giá: %w", errExec)
	}
	return nil
}
