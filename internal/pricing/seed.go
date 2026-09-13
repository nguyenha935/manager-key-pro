package pricing

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedJSON là bảng giá mồi, nhúng thẳng vào tệp thực thi.
//
// Nó KHÔNG phải đáy đỡ lúc chạy. Nó chỉ được nạp một lần, khi bảng giá còn
// trống, để một máy vừa cài có thể phục vụ ngay thay vì từ chối mọi request cho
// tới lần đồng bộ đầu tiên. Sau đó nó không còn được hỏi tới nữa.
//
// Con số trong tệp là giá đã đồng bộ thật từ nguồn nhà phát hành, cho đúng
// những model đang có lưu lượng, chứ không phải giá tự đặt.
//
//go:embed seed_pricing.json
var seedJSON []byte

type seedRow struct {
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

// Seed nạp bảng giá mồi khi bảng pricing chưa có hàng nào.
//
// Có hàng rồi thì không làm gì: người vận hành đã đặt giá, và giá mồi không
// bao giờ được phép đè lên quyết định của họ.
func Seed(db *store.DB) (int, error) {
	var count int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM pricing`).Scan(&count); err != nil {
		return 0, fmt.Errorf("đếm bảng giá: %w", err)
	}
	if count > 0 {
		return 0, nil
	}

	var rows []seedRow
	if err := json.Unmarshal(seedJSON, &rows); err != nil {
		return 0, fmt.Errorf("đọc bảng giá mồi: %w", err)
	}

	now := store.Now()
	inserted := 0
	err := db.Tx(func(tx *sql.Tx) error {
		for _, r := range rows {
			rate := Rate{
				InputPerMtok:      usdToMicro(r.Input),
				OutputPerMtok:     usdToMicro(r.Output),
				ReasoningPerMtok:  usdToMicro(r.Output),
				CacheReadPerMtok:  usdToMicro(r.CacheRead),
				CacheWritePerMtok: usdToMicro(r.CacheWrite),
				HoldMultiplier:    1.5,
			}
			if !Valid(rate) {
				continue
			}
			if _, err := tx.Exec(`
				INSERT INTO pricing (model, input_per_mtok, output_per_mtok,
					reasoning_per_mtok, cache_read_per_mtok, cache_write_per_mtok,
					per_call_credit, hold_multiplier, origin, updated_at)
				VALUES (?,?,?,?,?,?,NULL,?,'seed',?)
				ON CONFLICT(model) DO NOTHING`,
				Canonical(r.Model), rate.InputPerMtok, rate.OutputPerMtok,
				rate.ReasoningPerMtok, rate.CacheReadPerMtok, rate.CacheWritePerMtok,
				rate.HoldMultiplier, now); err != nil {
				return fmt.Errorf("nạp giá mồi %q: %w", r.Model, err)
			}
			inserted++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return inserted, nil
}
