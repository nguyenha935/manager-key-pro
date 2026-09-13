package pricing

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TỶ GIÁ CHỈ ĐỂ HIỂN THỊ, KHÔNG BAO GIỜ NHÂN VÀO ĐƯỜNG TIỀN.
//
// Đường tiền chạy trọn bằng micro-credit, kiểu số nguyên, và một credit bằng
// một đô. Nhân tỷ giá vào đó là thêm một số thực thay đổi theo ngày vào giữa
// phép tính tiền: cùng một lượt gọi sẽ ra hai con số khác nhau tuỳ lúc chốt,
// và không ai dựng lại được phép tính cũ. Con số ở đây chỉ dùng để đổi ra tiền
// Việt khi VẼ ra màn hình.

// SettingFXRate là khoá lưu tỷ giá một đô đổi bao nhiêu đồng.
const SettingFXRate = "fx_usd_vnd"

// Khoảng tỷ giá chấp nhận được. Đây là phép canh lỗi gõ: một số ngoài khoảng
// này chắc chắn là gõ nhầm đơn vị chứ không phải một tỷ giá thật.
const (
	fxRateMin = 1_000.0
	fxRateMax = 100_000.0
)

// FXRate đọc tỷ giá đang đặt.
//
// TRẢ 0 NGHĨA LÀ CHƯA ĐẶT, và nơi hiển thị phải nói đúng như vậy thay vì vẽ ra
// một con số bịa. Một tỷ giá mặc định ship cứng trong mã sẽ già đi lặng lẽ và
// không ai biết màn hình đang quy đổi theo giá của năm nào.
func FXRate(db *store.DB) float64 {
	if db == nil {
		return 0
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingFXRate).Scan(&raw); err != nil {
		return 0
	}
	value, errParse := strconv.ParseFloat(raw, 64)
	if errParse != nil || !validRate(value) {
		return 0
	}
	return value
}

// SetFXRate đặt tỷ giá.
func SetFXRate(db *store.DB, value float64) error {
	if db == nil {
		return fmt.Errorf("đặt tỷ giá: chưa có kết nối cơ sở dữ liệu")
	}
	if !validRate(value) {
		return fmt.Errorf("tỷ giá phải nằm trong khoảng %.0f tới %.0f, nhận %v",
			fxRateMin, fxRateMax, value)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SettingFXRate, strconv.FormatFloat(value, 'f', -1, 64)); err != nil {
		return fmt.Errorf("ghi tỷ giá: %w", err)
	}
	return nil
}

func validRate(value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	return value >= fxRateMin && value <= fxRateMax
}
