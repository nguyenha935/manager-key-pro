package plans

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TRẦN TRÊN NGUỒN: sức chứa của chính một credential, hoặc của cả một nhà cung
// cấp, tính chung cho MỌI lượt qua MKP, không phân biệt key hay gói.
//
// Đây là lớp thứ hai của mô hình ba lớp mà các hệ lớn dùng (LiteLLM đặt
// max_budget cho deployment và nhà cung cấp): quyền lợi của khách nằm ở gói trên
// key, sức chứa của nguồn nằm ở chính nguồn. Nó thay cho trần "chung cả đợt bán"
// của gói, vốn chỉ đếm lượt của đúng một gói nên không bảo vệ được tài khoản.
//
// Phần đã dùng KHÔNG lưu: mỗi lần xét cộng lại từ sổ chốt trong cửa sổ trượt.
// Không có trạng thái nào phải gia hạn, không có bộ đếm nào lệch được với sổ.

// SourceCap là một trần trên nguồn.
type SourceCap struct {
	Ref         string `json:"ref"`
	Dimension   string `json:"dimension"`
	Amount      int64  `json:"amount"`
	WindowHours int64  `json:"window_hours"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// ListSourceCaps đọc mọi trần trên nguồn.
func ListSourceCaps(db *store.DB) ([]SourceCap, error) {
	rows, err := db.SQL().Query(`SELECT ref, dimension, amount, window_hours, created_at, updated_at
		FROM source_caps ORDER BY ref`)
	if err != nil {
		return nil, fmt.Errorf("liệt kê trần trên nguồn: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]SourceCap, 0, 4)
	for rows.Next() {
		var c SourceCap
		if err := rows.Scan(&c.Ref, &c.Dimension, &c.Amount, &c.WindowHours, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("đọc trần trên nguồn: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ValidateSourceCap canh hình dạng một trần.
func ValidateSourceCap(c SourceCap) error {
	if prov, _ := SplitRef(c.Ref); prov == "" {
		return fmt.Errorf("trần trên nguồn: thiếu nguồn")
	}
	if !ValidDimension(c.Dimension) {
		return fmt.Errorf("trần trên nguồn: đơn vị lạ %q", c.Dimension)
	}
	if c.Amount <= 0 {
		return fmt.Errorf("trần trên nguồn: trần phải lớn hơn 0")
	}
	if c.WindowHours <= 0 || c.WindowHours > MaxWindowHours {
		return fmt.Errorf("trần trên nguồn: cửa sổ phải từ 1 tới %d giờ", MaxWindowHours)
	}
	return nil
}

// ErrSourceCapExists báo nguồn đã có trần: mỗi nguồn giữ đúng một trần.
var ErrSourceCapExists = errors.New("nguồn này đã có trần")

// AddSourceCap thêm trần cho một nguồn CHƯA có. Đã có thì từ chối chứ không thay:
// trần cũ có thể là thứ duy nhất đang canh chi tiêu của tài khoản ấy.
func AddSourceCap(db *store.DB, c SourceCap) error {
	c.Ref = strings.TrimSpace(c.Ref)
	if err := ValidateSourceCap(c); err != nil {
		return err
	}
	now := store.Now()
	res, err := db.SQL().Exec(`
		INSERT INTO source_caps (ref, dimension, amount, window_hours, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(ref) DO NOTHING`,
		c.Ref, c.Dimension, c.Amount, c.WindowHours, now, now)
	if err != nil {
		return fmt.Errorf("ghi trần trên nguồn: %w", err)
	}
	if n, errN := res.RowsAffected(); errN != nil {
		return fmt.Errorf("ghi trần trên nguồn: %w", errN)
	} else if n == 0 {
		return ErrSourceCapExists
	}
	return nil
}

// SetSourceCap đặt trần của một nguồn, thay trần đang có.
func SetSourceCap(db *store.DB, c SourceCap) error {
	c.Ref = strings.TrimSpace(c.Ref)
	if err := ValidateSourceCap(c); err != nil {
		return err
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO source_caps (ref, dimension, amount, window_hours, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(ref) DO UPDATE SET dimension = excluded.dimension, amount = excluded.amount,
			window_hours = excluded.window_hours, updated_at = excluded.updated_at`,
		c.Ref, c.Dimension, c.Amount, c.WindowHours, now, now); err != nil {
		return fmt.Errorf("ghi trần trên nguồn: %w", err)
	}
	return nil
}

// DeleteSourceCap bỏ trần của một nguồn.
func DeleteSourceCap(db *store.DB, ref string) error {
	res, err := db.SQL().Exec(`DELETE FROM source_caps WHERE ref = ?`, strings.TrimSpace(ref))
	if err != nil {
		return fmt.Errorf("bỏ trần trên nguồn: %w", err)
	}
	return requireOneRow(res, "bỏ trần trên nguồn")
}

// SourceCapUsed cộng phần đã dùng của một trần trong cửa sổ trượt kết thúc ở now.
//
// Đơn vị theo đúng nghĩa SỨC CHỨA của nguồn, không theo giá bán: token là tổng
// token thật (total_tokens), tiền là giá gốc trước hệ số của key (cost_micro
// chia multiplier), lượt là số request đã phục vụ.
func SourceCapUsed(db *store.DB, c SourceCap, now int64) (int64, error) {
	prov, id := SplitRef(c.Ref)
	var where string
	var args []any
	if kind, srcID, ok := OwnProviderSourceID(prov); ok {
		legacyFam := "mkp-" + kind
		if id == "" {
			where = `(provider = ? OR (provider = ? AND (auth_id = ? OR auth_id LIKE ?)))`
			args = []any{prov, legacyFam, srcID, srcID + ":%"}
		} else if strings.EqualFold(id, srcID) {
			where = `(auth_id = ? OR auth_id LIKE ?) AND (provider = ? OR provider = ?)`
			args = []any{id, srcID + ":bm-%", prov, legacyFam}
		} else {
			where = `auth_id = ? AND (provider = ? OR provider = ?)`
			args = []any{id, prov, legacyFam}
		}
	} else if IsLegacyOwnFamily(prov) {
		if id == "" {
			where = `(provider = ? OR provider LIKE ?)`
			args = []any{prov, prov + "-%"}
		} else {
			where = `(provider = ? OR provider LIKE ?) AND (auth_id = ? OR auth_id LIKE ?)`
			args = []any{prov, prov + "-%", id, id + ":%"}
		}
	} else if id != "" {
		where = `auth_id = ?`
		args = []any{id}
	} else {
		where = `provider = ?`
		args = []any{prov}
	}
	var expr string
	switch c.Dimension {
	case DimensionToken:
		expr = "COALESCE(SUM(total_tokens), 0)"
	case DimensionRequest:
		expr = "COUNT(DISTINCT request_id)"
	default:
		expr = "COALESCE(SUM(CAST(cost_micro / CASE WHEN multiplier > 0 THEN multiplier ELSE 1 END AS INTEGER)), 0)"
	}
	args = append(args, now-c.WindowHours*3600*1000)
	var used int64
	err := db.SQL().QueryRow(`SELECT `+expr+` FROM settlements
		WHERE `+where+` AND settled_at >= ? AND kind IN ('served', 'interrupted', 'consumed_no_output')`,
		args...).Scan(&used)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("đo trần trên nguồn %s: %w", c.Ref, err)
	}
	return used, nil
}

// CappedSources trả các mục đã chạm trần tại now. Rỗng khi không có trần nào,
// và khi đó không truy vấn sổ chốt lần nào.
func CappedSources(db *store.DB, now int64) ([]string, error) {
	caps, err := ListSourceCaps(db)
	if err != nil || len(caps) == 0 {
		return nil, err
	}
	var out []string
	for _, c := range caps {
		used, err := SourceCapUsed(db, c, now)
		if err != nil {
			return nil, err
		}
		if used >= c.Amount {
			out = append(out, c.Ref)
		}
	}
	return out, nil
}
