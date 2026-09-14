// Package ui giữ phần trang trí mà người vận hành đổi được lúc đang chạy: ảnh
// nền của hai trang.
//
// Nó nằm riêng vì cả trang quản trị lẫn trang người dùng đều cần đúng một câu
// trả lời. Hai bản chép tay là cách hai trang trôi ra hai cái nền khác nhau,
// đúng như bảng dịch mã lỗi đã từng trôi.
package ui

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// SettingBackground là khoá cài đặt giữ TÊN bộ nền đang dùng.
//
// Chỉ cái tên nằm trong bảng cài đặt. Ảnh thì không: bảng ấy được đọc TRỌN mỗi
// lần mở một màn hình, nên nhét vài trăm kilobyte vào đó là bắt mọi màn hình
// kéo theo ảnh nền.
const SettingBackground = "ui_background"

// Tên các bộ nền. "upload" là ảnh người vận hành tự tải lên.
const (
	BackgroundGrid   = "grid"
	BackgroundDots   = "dots"
	BackgroundPlain  = "plain"
	BackgroundAurora = "aurora"
	BackgroundPaper  = "paper"
	BackgroundUpload = "upload"
)

// DefaultBackground là lưới ô vuông, tức đúng cái nền bản trước vẽ cứng.
const DefaultBackground = BackgroundGrid

// Preset là một bộ nền dựng sẵn.
//
// CSS chỉ đặt lại các biến, không đụng tới quy tắc của body: nhờ vậy một bộ
// nền mới không cách nào phá vỡ bố cục, nó chỉ đổi được đúng phần nền.
type Preset struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Note  string `json:"note"`
	CSS   string `json:"css"`
}

// presets xếp theo thứ tự hiện trên màn hình, bộ đang dùng mặc định đứng đầu.
var presets = []Preset{
	{
		Name:  BackgroundGrid,
		Label: "Lưới ô vuông",
		Note:  "Nền mặc định, kẻ ô 24px",
		CSS: "--bg-pattern:linear-gradient(var(--grid-line) 1px,transparent 1px)," +
			"linear-gradient(90deg,var(--grid-line) 1px,transparent 1px);" +
			"--bg-pattern-size:24px 24px",
	},
	{
		Name:  BackgroundDots,
		Label: "Chấm bi",
		Note:  "Lưới chấm thưa, nhẹ hơn kẻ ô",
		CSS: "--bg-pattern:radial-gradient(var(--grid-line) 1.2px,transparent 1.2px);" +
			"--bg-pattern-size:22px 22px",
	},
	{
		Name:  BackgroundPlain,
		Label: "Nền phẳng",
		Note:  "Không hoa văn, để nội dung tự nói",
		CSS:   "--bg-pattern:none;--bg-pattern-size:auto",
	},
	{
		Name:  BackgroundAurora,
		Label: "Dốc màu nhẹ",
		Note:  "Hai vầng sáng mờ ở hai góc trên",
		CSS: "--bg-pattern:radial-gradient(60rem 40rem at 12% -10%,var(--aurora-a),transparent 60%)," +
			"radial-gradient(52rem 36rem at 88% -6%,var(--aurora-b),transparent 60%);" +
			"--bg-pattern-size:cover;--bg-pattern-attach:fixed",
	},
	{
		Name:  BackgroundPaper,
		Label: "Vân giấy",
		Note:  "Sợi chéo rất mảnh, cảm giác giấy in",
		CSS: "--bg-pattern:repeating-linear-gradient(45deg,var(--grid-line) 0 1px,transparent 1px 7px)," +
			"repeating-linear-gradient(-45deg,var(--grid-line) 0 1px,transparent 1px 7px);" +
			"--bg-pattern-size:auto",
	},
}

// Presets trả bản sao danh sách bộ nền dựng sẵn.
func Presets() []Preset {
	out := make([]Preset, len(presets))
	copy(out, presets)
	return out
}

// Known cho biết một tên bộ nền có hợp lệ không.
func Known(name string) bool {
	if name == BackgroundUpload {
		return true
	}
	for _, p := range presets {
		if p.Name == name {
			return true
		}
	}
	return false
}

// StyleFor dựng khối CSS thay vào trang lúc phục vụ.
//
// Thay lúc phục vụ chứ không để trang tự hỏi rồi tự đặt: một lượt hỏi thêm
// nghĩa là trang hiện nền cũ trong vài trăm mili giây rồi mới nhảy sang nền
// mới, và cú nhảy ấy nhìn như một lỗi.
//
// base là tiền tố đường dẫn của trang đang phục vụ. Đường dẫn ảnh phải TUYỆT
// ĐỐI: trang người dùng gắn ở một đường dẫn không có gạch chéo cuối, nên một
// đường dẫn tương đối sẽ giải về gốc máy chủ.
func StyleFor(name, base string, version int64) string {
	if name == BackgroundUpload && version > 0 {
		return fmt.Sprintf(
			":root{--bg-pattern:url(%q);--bg-pattern-size:cover;--bg-pattern-attach:fixed}",
			strings.TrimRight(base, "/")+BackgroundPath+fmt.Sprintf("?v=%d", version))
	}
	for _, p := range presets {
		if p.Name == name {
			return ":root{" + p.CSS + "}"
		}
	}
	return ":root{" + presets[0].CSS + "}"
}

// BackgroundPath là đường dẫn phục vụ ảnh đã tải lên, giống nhau ở cả hai
// trang để StyleFor chỉ cần biết tiền tố.
const BackgroundPath = "/ui/background/file"

// ---------------------------------------------------------------- kho ảnh

// backgroundID là khoá của hàng ảnh nền. Mỗi lúc chỉ có MỘT ảnh nền, nên bảng
// không bao giờ phình ra và không có gì để liệt kê.
const backgroundID = "background"

// MaxBytes là trần kích thước ảnh nền.
//
// Ảnh nền đi kèm MỌI lần mở trang, nên trần ở đây không phải chuyện dung lượng
// đĩa mà là chuyện thời gian tải trang.
const MaxBytes = 2 << 20

// Asset là ảnh đã lưu.
type Asset struct {
	ContentType string
	Bytes       []byte
	UploadedAt  int64
}

// sniffType đọc KIỂU THẬT từ vài byte đầu tệp.
//
// Không tin kiểu client khai: lời khai của client không phải bằng chứng, và
// một tệp khai là png nhưng thật ra là thứ khác sẽ được trình duyệt đoán lại
// theo cách riêng của nó.
func sniffType(data []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", true
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg", true
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp", true
	}
	return "", false
}

// SaveBackground lưu ảnh nền, thay hẳn ảnh cũ nếu có.
func SaveBackground(db *store.DB, data []byte) (Asset, error) {
	if len(data) == 0 {
		return Asset{}, fmt.Errorf("ảnh nền rỗng")
	}
	if len(data) > MaxBytes {
		return Asset{}, fmt.Errorf("ảnh nền %d byte, vượt trần %d byte", len(data), MaxBytes)
	}
	contentType, ok := sniffType(data)
	if !ok {
		return Asset{}, fmt.Errorf("chỉ nhận ảnh png, jpeg hoặc webp")
	}
	at := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO ui_assets (id, content_type, bytes, size, uploaded_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE
		   SET content_type = excluded.content_type,
		       bytes        = excluded.bytes,
		       size         = excluded.size,
		       uploaded_at  = excluded.uploaded_at`,
		backgroundID, contentType, data, len(data), at); err != nil {
		return Asset{}, fmt.Errorf("lưu ảnh nền: %w", err)
	}
	return Asset{ContentType: contentType, Bytes: data, UploadedAt: at}, nil
}

// LoadBackground đọc ảnh nền. found bằng false nghĩa là chưa ai tải lên.
func LoadBackground(db *store.DB) (Asset, bool, error) {
	var a Asset
	err := db.SQL().QueryRow(
		`SELECT content_type, bytes, uploaded_at FROM ui_assets WHERE id = ?`, backgroundID).
		Scan(&a.ContentType, &a.Bytes, &a.UploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, false, nil
	}
	if err != nil {
		return Asset{}, false, fmt.Errorf("đọc ảnh nền: %w", err)
	}
	return a, true, nil
}

// BackgroundVersion trả mốc tải lên, dùng làm số hiệu bản trong địa chỉ ảnh.
//
// Thiếu số hiệu này thì trình duyệt giữ ảnh cũ trong bộ đệm và người vận hành
// tải ảnh mới lên mà màn hình không đổi gì.
//
// Trả 0 khi chưa có ảnh, và KHÔNG báo lỗi: một lượt đọc hỏng không được làm
// trắng cả trang, nó chỉ làm trang rơi về nền dựng sẵn.
func BackgroundVersion(db *store.DB) int64 {
	var at int64
	if err := db.SQL().QueryRow(
		`SELECT uploaded_at FROM ui_assets WHERE id = ?`, backgroundID).Scan(&at); err != nil {
		return 0
	}
	return at
}

// DeleteBackground bỏ ảnh nền. Trả false khi không có gì để bỏ.
func DeleteBackground(db *store.DB) (bool, error) {
	result, err := db.SQL().Exec(`DELETE FROM ui_assets WHERE id = ?`, backgroundID)
	if err != nil {
		return false, fmt.Errorf("bỏ ảnh nền: %w", err)
	}
	n, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("đếm hàng ảnh nền đã bỏ: %w", errRows)
	}
	return n > 0, nil
}
