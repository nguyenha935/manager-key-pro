package request

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// SettingTokenRatio là nơi cất cặp tỷ lệ đã đo, kèm cỡ mẫu và mốc đo.
const SettingTokenRatio = "token_ratio_state"

// Cỡ mẫu tối thiểu để một tỷ lệ đo được thắng mặc định.
//
// Hai ngưỡng chứ không một: số dòng chặn trường hợp vài request bất thường quyết
// định tỷ lệ, còn số token chặn trường hợp hàng nghìn request tí hon cộng lại
// vẫn không nói được gì. Cả hai chọn theo dữ liệu đang có: chiều ra hiện có
// 1.739 dòng và 1,8 triệu token, chiều vào 201 dòng.
const (
	minRatioRows   = 150
	minRatioTokens = 50_000
)

// LoadRatios nạp bản đo đã lưu vào bộ nhớ.
//
// Lỗi đọc không nổi lên: thiếu bản đo chỉ có nghĩa là dùng mặc định, không có
// nghĩa là hệ hỏng.
func LoadRatios(db *store.DB) {
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingTokenRatio).Scan(&raw); err != nil {
		return
	}
	var state tokens.State
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		log.Printf("[mkp] bản đo tỷ lệ token hỏng, dùng mặc định: %v", err)
		return
	}
	tokens.SetState(state)
}

// MeasureRatios đo lại tỷ lệ ký tự trên token từ chính dữ liệu của hệ, rồi lưu.
//
// VÌ SAO ĐO ĐƯỢC MÀ KHÔNG VÒNG TRÒN: chỉ lấy các dòng nhà cung cấp CÓ khai số
// liệu (token_source = 'upstream'). Số ký tự là plugin tự đếm, số token là lời
// khai của nhà cung cấp; hai phép đo độc lập nhau, nên tỷ lệ giữa chúng là một
// số đo thật chứ không phải hệ tự soi gương.
//
// VÌ SAO CHIỀU VÀO BỎ MỌI REQUEST CÓ ĐỆM: thân của một request có đệm mang cả
// phần đã đệm, mà phần ấy không nằm trong token vào chưa đệm. Trộn chúng vào là
// đo một tỷ lệ không tồn tại. Đây cũng đúng là điều kiện mà đường ước lượng
// chiều vào tự áp cho mình.
//
// Dùng tổng chia tổng chứ không lấy trung vị: mục tiêu là TỔNG token ước lượng
// khớp tổng token thật, và tổng chia tổng là phép duy nhất bảo đảm điều đó.
// Trung vị hợp khi muốn sai số từng dòng nhỏ nhất, không hợp khi đang cộng tiền.
func MeasureRatios(db *store.DB) (tokens.State, error) {
	state := tokens.State{
		ByFormat: map[string]tokens.Ratios{},
		Samples:  map[string]int64{},
		At:       store.Now(),
	}

	global, errGlobal := measureOne(db, "")
	if errGlobal != nil {
		return state, errGlobal
	}
	state.Global = global.ratios
	state.Samples["toàn hệ vào"] = global.inRows
	state.Samples["toàn hệ ra"] = global.outRows

	formats, errFormats := knownFormats(db)
	if errFormats != nil {
		return state, errFormats
	}
	for _, format := range formats {
		one, errOne := measureOne(db, format)
		if errOne != nil {
			return state, errOne
		}
		// Chỉ ghi đè khi CẢ HAI chiều đủ mẫu. Một định dạng đủ mẫu chiều ra mà
		// thiếu chiều vào thì lấy chiều vào của toàn hệ, chứ không lấy một con
		// số dựng trên mười dòng.
		merged := one.ratios
		if !one.enoughIn {
			merged.Input = state.Global.Input
		}
		if !one.enoughOut {
			merged.Output = state.Global.Output
		}
		if one.enoughIn || one.enoughOut {
			merged.Source = "đo trên " + format
			state.ByFormat[format] = merged
			state.Samples[format+" vào"] = one.inRows
			state.Samples[format+" ra"] = one.outRows
		}
	}

	raw, errJSON := json.Marshal(state)
	if errJSON != nil {
		return state, fmt.Errorf("đóng gói bản đo tỷ lệ: %w", errJSON)
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SettingTokenRatio, string(raw)); errExec != nil {
		return state, fmt.Errorf("lưu bản đo tỷ lệ: %w", errExec)
	}
	tokens.SetState(state)
	return state, nil
}

type measured struct {
	ratios              tokens.Ratios
	inRows, outRows     int64
	enoughIn, enoughOut bool
}

// measureOne đo một định dạng. Chuỗi rỗng nghĩa là đo toàn hệ.
func measureOne(db *store.DB, format string) (measured, error) {
	out := measured{ratios: tokens.DefaultRatios()}
	out.ratios.Source = "đo toàn hệ"
	if format != "" {
		out.ratios.Source = "đo trên " + format
	}

	filter, args := "", []any{}
	if format != "" {
		filter = " AND r.source_format = ?"
		args = append(args, format)
	}

	var (
		inChars, inTokens   sql.NullInt64
		outChars, outTokens sql.NullInt64
	)
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(sum(r.request_chars), 0), COALESCE(sum(s.uncached_input), 0), count(*)
		  FROM settlements s JOIN requests r ON r.request_id = s.request_id
		 WHERE s.token_source = 'upstream' AND r.has_cache_control = 0
		   AND r.request_chars > 0 AND s.uncached_input > 0`+filter,
		args...).Scan(&inChars, &inTokens, &out.inRows); err != nil {
		return out, fmt.Errorf("đo tỷ lệ chiều vào: %w", err)
	}
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(sum(s.served_chars), 0), COALESCE(sum(s.output), 0), count(*)
		  FROM settlements s JOIN requests r ON r.request_id = s.request_id
		 WHERE s.token_source = 'upstream'
		   AND s.served_chars > 0 AND s.output > 0`+filter,
		args...).Scan(&outChars, &outTokens, &out.outRows); err != nil {
		return out, fmt.Errorf("đo tỷ lệ chiều ra: %w", err)
	}

	if out.inRows >= minRatioRows && inTokens.Int64 >= minRatioTokens && inTokens.Int64 > 0 {
		out.ratios.Input = float64(inChars.Int64) / float64(inTokens.Int64)
		out.enoughIn = true
	}
	if out.outRows >= minRatioRows && outTokens.Int64 >= minRatioTokens && outTokens.Int64 > 0 {
		out.ratios.Output = float64(outChars.Int64) / float64(outTokens.Int64)
		out.enoughOut = true
	}
	out.ratios = out.ratios.Normalized()
	if !out.enoughIn && !out.enoughOut {
		out.ratios.Source = ""
	}
	return out, nil
}

// knownFormats liệt kê các định dạng trình khách đã thấy.
func knownFormats(db *store.DB) ([]string, error) {
	rows, err := db.SQL().Query(`
		SELECT source_format FROM requests
		 WHERE source_format <> '' GROUP BY source_format`)
	if err != nil {
		return nil, fmt.Errorf("đọc danh sách định dạng: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]string, 0, 4)
	for rows.Next() {
		var format string
		if errScan := rows.Scan(&format); errScan != nil {
			return nil, fmt.Errorf("đọc hàng định dạng: %w", errScan)
		}
		out = append(out, format)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt định dạng: %w", errRows)
	}
	return out, nil
}
