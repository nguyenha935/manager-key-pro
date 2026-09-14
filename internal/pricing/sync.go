package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Khoá cài đặt của bậc đồng bộ giá.
const (
	// SettingSyncState giữ báo cáo lần đồng bộ gần nhất, dạng JSON. Giao diện
	// đọc nó để nói được "lần trước chạy lúc nào, nguồn nào hỏng vì sao".
	SettingSyncState = "pricing_sync_state"
	// SettingSyncHours là chu kỳ đồng bộ nền, tính bằng giờ. 0 là TẮT.
	SettingSyncHours = "pricing_sync_hours"
)

// defaultSyncHours là chu kỳ khi chưa ai đặt.
const defaultSyncHours = 24

// maxModelsPerSource chặn một nguồn bị hỏng hoặc bị dựng chuyện làm phình
// bảng giá.
const maxModelsPerSource = 20_000

// minHealthyRows là ngưỡng để coi bảng cũ của một nguồn là "đang khoẻ". Dưới
// ngưỡng này thì không có gì để so, nên phép canh danh mục hụt không chạy.
const minHealthyRows = 100

// syncTimeout là hạn của một lượt đồng bộ nền. Ba nguồn, mỗi nguồn một tệp
// vài chục megabyte.
const syncTimeout = 5 * time.Minute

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
	// State: ok | error | degraded. Cột này để ĐO chứ không để quyết: tỷ lệ
	// degraded cao lên nghĩa là nguồn đang trả trang thiếu chứ không phải
	// danh mục của họ co lại thật.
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
	At      int64          `json:"at"`
	Sources []SourceReport `json:"sources"`
	Errors  []string       `json:"errors,omitempty"`
}

// SyncAll chạy cả ba nguồn rồi ghi lại trạng thái lần chạy.
//
// CÁCH LY LỖI TỪNG NGUỒN: một nguồn chết không chặn nguồn khác, và cũng không
// xoá các hàng cũ của chính nó. Bảng của một nguồn chỉ được thay khi lần tải
// và lần đọc của nguồn ấy đều trót lọt, vì một câu trả lời rỗng là sự cố chứ
// không phải một sự thật mới.
func SyncAll(ctx context.Context, db *store.DB) (SyncReport, error) {
	if db == nil {
		return SyncReport{}, fmt.Errorf("đồng bộ giá: chưa có kết nối cơ sở dữ liệu")
	}
	all := append([]Source{}, sources...)
	// Nguồn chính nhà cung cấp đọc từ config.yaml ở MỖI lần đồng bộ, không giữ
	// lại: người vận hành thêm một endpoint là lần đồng bộ kế đã hỏi nó.
	extra, errProvider := providerSources(configPath())
	if errProvider != nil {
		log.Printf("[mkp] nguồn giá nhà cung cấp: %v", errProvider)
	}
	all = append(all, extra...)
	report := SyncReport{At: store.Now(), Sources: make([]SourceReport, 0, len(all))}
	if errProvider != nil {
		report.Errors = append(report.Errors, "nhà cung cấp: "+errProvider.Error())
	}
	for _, src := range all {
		result := syncSource(ctx, db, src)
		if result.Error != "" {
			report.Errors = append(report.Errors, src.ID+": "+result.Error)
			log.Printf("[mkp] đồng bộ giá %s: %s", src.ID, result.Error)
		}
		report.Sources = append(report.Sources, result)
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
				 cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
			VALUES (?,?,?,?,?,?,?,?)`)
		if errPrepare != nil {
			return fmt.Errorf("dựng câu ghi giá: %w", errPrepare)
		}
		defer func() { _ = stmt.Close() }()
		for _, row := range rows {
			publisher := 0
			if row.IsPublisher {
				publisher = 1
			}
			if _, errExec := stmt.Exec(source, row.Model,
				nullable(row.InputPerMtok), nullable(row.OutputPerMtok),
				nullable(row.CachedPerMtok), nullable(row.CacheCreationPerMtok),
				publisher, now); errExec != nil {
				return fmt.Errorf("ghi giá %s: %w", row.Model, errExec)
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

// SyncHours đọc chu kỳ đồng bộ nền từ bảng cài đặt.
//
// Chưa đặt hoặc đặt sai thì về mặc định, KHÔNG về 0: một ô cấu hình gõ sai
// không được lặng lẽ tắt cả bậc đồng bộ. Muốn tắt thì phải ghi đúng số 0.
func SyncHours(db *store.DB) int {
	if db == nil {
		return 0
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingSyncHours).Scan(&raw); err != nil {
		return defaultSyncHours
	}
	hours, errParse := strconv.Atoi(raw)
	if errParse != nil {
		return defaultSyncHours
	}
	if hours < 0 {
		return 0
	}
	return hours
}

// tickerRunning canh LUỒNG NỀN DUY NHẤT. Xem StartSyncTicker.
var tickerRunning atomic.Bool

// TickerRunning cho biết luồng nền đồng bộ giá có đang chạy không.
func TickerRunning() bool { return tickerRunning.Load() }

// StartSyncTicker bật luồng nền đồng bộ giá và trả về hàm dừng.
//
// ĐÂY LÀ LUỒNG NỀN DUY NHẤT ĐƯỢC PHÉP TỒN TẠI TRONG PLUGIN. Mọi việc định kỳ
// khác đã được dời vào chính giao dịch sinh ra nó: phần giữ chỗ đóng lại ở cửa
// chốt tiền, bản chụp nội dung hết hạn theo mốc của chính nó. Bản trước có
// nhiều vòng quét nền, và một trong số đó chạy trên đường đọc màn hình tổng
// quan ba giây một lần nên nó thường xuyên hoàn tiền ngay trước khi cửa chốt
// kịp trừ. Thêm một vòng nền nữa là mở lại đúng loại lỗi đó.
//
// hours bằng 0 là TẮT: không luồng nào được sinh ra, và hàm dừng trả về là một
// hàm rỗng gọi bao nhiêu lần cũng an toàn.
func StartSyncTicker(db *store.DB, hours int) func() {
	noop := func() {}
	if db == nil || hours <= 0 {
		return noop
	}
	if !tickerRunning.CompareAndSwap(false, true) {
		log.Printf("[mkp] đồng bộ giá: đã có luồng nền chạy, bỏ qua lần bật thêm")
		return noop
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer tickerRunning.Store(false)
		ticker := time.NewTicker(time.Duration(hours) * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				runSync(db)
			}
		}
	}()

	// Hàm dừng CHỜ luồng thoát hẳn rồi mới trả về, để lần bật kế tiếp không
	// vấp phải luồng cũ còn đang dọn dẹp.
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
		})
	}
}

// runSync chạy một lượt đồng bộ của luồng nền.
func runSync(db *store.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	report, errSync := SyncAll(ctx, db)
	if errSync != nil {
		log.Printf("[mkp] đồng bộ giá nền: %v", errSync)
		return
	}
	for _, result := range report.Sources {
		if result.OK {
			log.Printf("[mkp] đồng bộ giá nền %s: %d model", result.Source, result.Models)
		}
	}
}
