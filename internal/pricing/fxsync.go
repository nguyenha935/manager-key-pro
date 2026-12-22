package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TỰ ĐỘNG LẤY TỶ GIÁ, chỉ khi người vận hành KHÔNG tự đặt.
//
// Bản trước hệ này có đúng cơ chế đó rồi bị xoá khi viết lại, và lần viết lại
// không có bước di trú, nên production còn hai khoá mồ côi (vnd_per_usd,
// fx_mode) mà mã mới không đọc, còn khoá mã mới đọc thì không tồn tại: tỷ giá
// đứng ở 0 trong khi cơ sở dữ liệu vẫn giữ một con số đúng.

const (
	// SettingFXMode: manual | auto. Mặc định auto.
	SettingFXMode = "fx_mode"
	// SettingFXState giữ bản đo gần nhất, kèm nguồn, mốc của chính dữ liệu và
	// lỗi lần cuối. Một khoá JSON thay vì ba khoá phẳng, đúng khuôn mà bảng giá
	// đang dùng: bảng settings không có cột thời gian, nên mốc phải nằm trong
	// giá trị.
	SettingFXState = "fx_state"

	// Khoá của bản trước, còn nằm lại trên hệ đang chạy.
	settingFXLegacyRate = "vnd_per_usd"
)

// FXMode đọc chế độ tỷ giá. Mặc định là tự động.
func FXMode(db *store.DB) string {
	if db == nil {
		return "auto"
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingFXMode).Scan(&raw); err != nil {
		return "auto"
	}
	if strings.EqualFold(strings.TrimSpace(raw), "manual") {
		return "manual"
	}
	return "auto"
}

// FXState là bản ghi của lần lấy tỷ giá gần nhất.
type FXState struct {
	Rate   float64 `json:"rate"`
	Source string  `json:"source,omitempty"`
	OK     bool    `json:"ok"`
	Error  string  `json:"error,omitempty"`
	// AsOf là mốc của CHÍNH DỮ LIỆU, do nguồn công bố. Khác FetchedAt: một lượt
	// gọi vừa xong vẫn có thể mang tỷ giá của hôm qua, và người vận hành cần
	// biết con số già bao nhiêu chứ không phải biết ta vừa hỏi lúc nào.
	AsOf      int64 `json:"as_of,omitempty"`
	FetchedAt int64 `json:"fetched_at"`
	// NextAt là mốc nguồn tự báo sẽ có số mới. 0 nghĩa nguồn không nói.
	NextAt int64 `json:"next_at,omitempty"`
}

// fxSource là một nguồn tỷ giá.
type fxSource struct {
	name  string
	url   string
	parse func([]byte) (rate float64, asOf, nextAt int64, err error)
}

// fxSources là sổ nguồn, thử theo thứ tự, nguồn đầu tiên trả lời được thì thắng.
//
// Nguồn lùi đi qua một CDN khác hẳn nguồn chính: một nguồn lùi dùng chung hạ
// tầng với nguồn chính thì không phải nguồn lùi.
//
// Hai nguồn của bản trước đã bỏ, và đây là lý do đo được ngày 2026-09-15:
// exchangerate.host nay trả HTTP 200 kèm thân báo thiếu khoá API (nên chỉ kiểm
// mã HTTP là không đủ, phải đọc thân), còn frankfurter chỉ phục vụ 30 đồng tiền
// tham chiếu ECB và VND không nằm trong đó.
var fxSources = []fxSource{
	{name: "open.er-api.com", url: "https://open.er-api.com/v6/latest/USD", parse: parseErAPI},
	{name: "currency-api", parse: parseCurrencyAPI,
		url: "https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api@latest/v1/currencies/usd.json"},
}

// parseErAPI đọc khuôn của open.er-api.com.
func parseErAPI(body []byte) (float64, int64, int64, error) {
	var doc struct {
		Result string             `json:"result"`
		Rates  map[string]float64 `json:"rates"`
		AsOf   int64              `json:"time_last_update_unix"`
		NextAt int64              `json:"time_next_update_unix"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, 0, 0, fmt.Errorf("giải mã: %w", err)
	}
	// Trường result PHẢI được kiểm: một trang lỗi vẫn có thể trả HTTP 200.
	if !strings.EqualFold(doc.Result, "success") {
		return 0, 0, 0, fmt.Errorf("nguồn báo result=%q", doc.Result)
	}
	rate, ok := doc.Rates["VND"]
	if !ok {
		return 0, 0, 0, fmt.Errorf("không có tỷ giá VND")
	}
	return rate, doc.AsOf * 1000, doc.NextAt * 1000, nil
}

// parseCurrencyAPI đọc khuôn của bộ tỷ giá mở phục vụ qua jsDelivr.
func parseCurrencyAPI(body []byte) (float64, int64, int64, error) {
	var doc struct {
		Date string             `json:"date"`
		USD  map[string]float64 `json:"usd"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, 0, 0, fmt.Errorf("giải mã: %w", err)
	}
	rate, ok := doc.USD["vnd"]
	if !ok {
		return 0, 0, 0, fmt.Errorf("không có tỷ giá vnd")
	}
	return rate, dayToMillis(doc.Date), 0, nil
}

// dayToMillis đổi "2026-09-13" sang mili giây. Không đọc được thì trả 0, tức
// "nguồn không nói mốc", chứ không phải lỗi.
func dayToMillis(day string) int64 {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(day))
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// SyncFX lấy tỷ giá từ nguồn đầu tiên trả lời được, rồi lưu.
//
// Chỉ chạy khi chế độ là auto: người vận hành tự đặt thì con số của họ là quyết
// định, và một lượt tự động ghi đè lên đó là lặng lẽ huỷ quyết định ấy.
//
// Hỏng hết mọi nguồn thì GIỮ NGUYÊN tỷ giá cũ và ghi lỗi. Tỷ giá cũ vẫn dùng
// được, còn xoá nó đi thì màn hình mất cả con số lẫn lý do.
func SyncFX(ctx context.Context, db *store.DB) FXState {
	state := FXState{FetchedAt: store.Now()}
	if db == nil {
		state.Error = "chưa có kết nối cơ sở dữ liệu"
		return state
	}
	if FXMode(db) != "auto" {
		state.Error = "chế độ thủ công, không tự lấy"
		return state
	}

	problems := make([]string, 0, len(fxSources))
	for _, src := range fxSources {
		raw, errFetch := httpGet(ctx, src.url)
		if errFetch != nil {
			problems = append(problems, src.name+": "+errFetch.Error())
			continue
		}
		rate, asOf, nextAt, errParse := src.parse(raw)
		if errParse != nil {
			problems = append(problems, src.name+": "+errParse.Error())
			continue
		}
		if !validRate(rate) {
			problems = append(problems, fmt.Sprintf("%s: tỷ giá %v ngoài khoảng tin được", src.name, rate))
			continue
		}
		state.Rate, state.Source, state.OK = rate, src.name, true
		state.AsOf, state.NextAt = asOf, nextAt
		if errSet := SetFXRate(db, rate); errSet != nil {
			state.OK = false
			state.Error = errSet.Error()
		}
		saveFXState(db, state)
		return state
	}

	state.Error = strings.Join(problems, "; ")
	if state.Error == "" {
		state.Error = "không nguồn nào trả lời"
	}
	// Giữ lại tỷ giá đang dùng để màn hình vẫn nói được con số nào đang áp.
	state.Rate = FXRate(db)
	saveFXState(db, state)
	return state
}

// LoadFXState đọc bản ghi lần tự lấy gần nhất. Đang đặt tay thì nguồn, mốc và lỗi
// của lần ấy nói về một con số không còn dùng, nên không trả chúng.
func LoadFXState(db *store.DB) FXState {
	var out FXState
	if db == nil {
		return out
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingFXState).Scan(&raw); err != nil {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return FXState{}
	}
	if FXMode(db) == "manual" {
		out.Source, out.Error, out.AsOf, out.NextAt = "", "", 0, 0
	}
	return out
}

func saveFXState(db *store.DB, state FXState) {
	raw, err := json.Marshal(state)
	if err != nil {
		log.Printf("[mkp] đóng gói trạng thái tỷ giá: %v", err)
		return
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SettingFXState, string(raw)); errExec != nil {
		log.Printf("[mkp] lưu trạng thái tỷ giá: %v", errExec)
	}
}

// MigrateFXLegacy chuyển con số của bản trước sang khoá mã này đọc.
//
// Chạy mỗi lần khởi động và tự im khi không có gì để làm. Nó không đè lên một
// tỷ giá đã có: chỉ lấp chỗ trống.
func MigrateFXLegacy(db *store.DB) {
	if db == nil {
		return
	}
	if FXRate(db) > 0 {
		// Khoá mới đã có giá trị, nên khoá cũ chắc chắn hết việc. Phải dọn ở
		// ĐÂY nữa: một hệ đã di trú từ lâu không bao giờ đi qua nhánh dưới, nên
		// nếu chỉ dọn ở đó thì khoá cũ nằm lại vĩnh viễn.
		donKhoaCu(db)
		return
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, settingFXLegacyRate).Scan(&raw); err != nil {
		return
	}
	value, errParse := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if errParse != nil || !validRate(value) {
		return
	}
	if errSet := SetFXRate(db, value); errSet != nil {
		log.Printf("[mkp] di trú tỷ giá cũ: %v", errSet)
		return
	}
	donKhoaCu(db)
	log.Printf("[mkp] di trú tỷ giá của bản trước: %v", value)
}

// donKhoaCu xoá khoá tỷ giá của bản trước.
//
// Nó nằm ở đây chứ không ở bậc nâng lược đồ vì thứ tự: bậc nâng chạy TRƯỚC
// phép di trú, nên xoá ở đó sẽ làm một bản sao chưa di trú mất luôn tỷ giá cũ.
// Chỉ gọi hàm này khi giá trị đã chắc chắn nằm ở khoá mới.
func donKhoaCu(db *store.DB) {
	if _, err := db.SQL().Exec(
		`DELETE FROM settings WHERE key = ?`, settingFXLegacyRate); err != nil {
		log.Printf("[mkp] dọn khoá tỷ giá cũ: %v", err)
	}
}
