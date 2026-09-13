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

// seededFlag đánh dấu giá mồi đã nạp một lần rồi.
const seededFlag = "pricing_seeded"

// Seed nạp bảng giá mồi, đúng MỘT LẦN trong đời một tệp dữ liệu.
//
// Điều kiện dừng là một dấu trong bảng cài đặt, KHÔNG phải "bảng giá còn
// trống". Hai lý do, và lý do thứ hai đã thành sự cố thật:
//
// Thứ nhất, người vận hành có quyền XOÁ một dòng giá, và lần khởi động sau
// không được lặng lẽ dựng nó lại. Dấu trong cài đặt giữ được điều đó, còn phép
// đếm hàng thì không.
//
// Thứ hai, lệnh nhập dữ liệu cũ mang sang một dòng giá duy nhất mà người vận
// hành từng đặt. Bảng vì thế KHÔNG trống, nên phép đếm hàng bỏ qua toàn bộ giá
// mồi, và ngay sau lần chuyển đổi cơ sở dữ liệu thì mọi model đều bị từ chối
// với lý do chưa có giá. Đo ngay tại request thật đầu tiên sau khi triển khai.
//
// Dòng đã có sẵn vẫn được giữ nguyên nhờ mệnh đề bỏ qua khi trùng khoá.
func Seed(db *store.DB) (int, error) {
	var seeded string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, seededFlag).Scan(&seeded); err == nil && seeded != "" {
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
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, '1')
		ON CONFLICT(key) DO UPDATE SET value = '1'`, seededFlag); err != nil {
		return inserted, fmt.Errorf("đánh dấu đã nạp giá mồi: %w", err)
	}
	return inserted, nil
}
