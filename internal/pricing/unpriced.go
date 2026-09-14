package pricing

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// NoteUnpriced ghi lại một model vừa bị từ chối vì chưa có giá.
//
// Ghi NGAY tại chỗ từ chối, trong cùng luồng, nên màn hình "chưa có giá" nói
// đúng cái vừa xảy ra. Bản trước dựng danh sách đó bằng cách quét lại toàn bộ
// tên model đã thấy rồi giải giá từng cái lúc mở trang, nên nó vừa chậm vừa
// không bao giờ khớp với thứ đang thật sự bị chặn.
//
// Danh sách tên đã tra được cất cùng, vì câu hỏi tiếp theo của người vận hành
// luôn là "nó đã tìm dưới những tên nào".
func NoteUnpriced(db *store.DB, model string) error {
	canonical := Canonical(model)
	if canonical == "" {
		return nil
	}
	now := store.Now()
	names := strings.Join(Candidates(canonical), ",")
	_, err := db.SQL().Exec(`
		INSERT INTO unpriced_models (model, lookup_names, first_seen, last_seen, hits)
		VALUES (?,?,?,?,1)
		ON CONFLICT(model) DO UPDATE
		   SET last_seen    = excluded.last_seen,
		       lookup_names = excluded.lookup_names,
		       hits         = unpriced_models.hits + 1`,
		canonical, names, now, now)
	if err != nil {
		return fmt.Errorf("ghi model chưa có giá %q: %w", canonical, err)
	}
	return nil
}

// UnpricedRow là một hàng của màn hình chưa có giá.
type UnpricedRow struct {
	Model       string `json:"model"`
	LookupNames string `json:"lookup_names"`
	FirstSeen   int64  `json:"first_seen"`
	LastSeen    int64  `json:"last_seen"`
	Hits        int64  `json:"hits"`
	// FreeRequests và FreeTokens là phần ĐÃ phục vụ không công, đọc từ ảnh chụp
	// đơn giá của các dòng đã chốt.
	//
	// Hits chỉ đếm số lần cổng vào gặp cái tên này; hai con số dưới mới nói
	// được cái giá của việc chưa đặt giá, và đó là con số làm người vận hành
	// hành động.
	FreeRequests int64 `json:"free_requests"`
	FreeTokens   int64 `json:"free_tokens"`
}

// Unpriced đọc danh sách model chưa có giá, và lọc lại bằng phép giải hiện tại.
//
// Lọc lại lúc đọc là cần: người vận hành vừa đặt giá hoặc vừa khai một tên gọi
// khác thì hàng đó phải biến khỏi màn hình ngay, không phải chờ ai đó đi dọn.
// Hàng đã có giá cũng được xoá luôn tại đây, nên bảng tự co lại.
func Unpriced(db *store.DB) ([]UnpricedRow, error) {
	rows, err := db.SQL().Query(`
		SELECT model, lookup_names, first_seen, last_seen, hits
		  FROM unpriced_models ORDER BY last_seen DESC`)
	if err != nil {
		return nil, fmt.Errorf("đọc model chưa có giá: %w", err)
	}
	defer rows.Close()

	out := make([]UnpricedRow, 0, 16)
	resolved := make([]string, 0, 4)
	for rows.Next() {
		var r UnpricedRow
		if err := rows.Scan(&r.Model, &r.LookupNames, &r.FirstSeen, &r.LastSeen, &r.Hits); err != nil {
			return nil, fmt.Errorf("đọc hàng model chưa có giá: %w", err)
		}
		if _, err := Resolve(db, r.Model); err == nil {
			resolved = append(resolved, r.Model)
			continue
		}
		r.FreeRequests, r.FreeTokens = freeServed(db, r.Model)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt model chưa có giá: %w", err)
	}
	for _, m := range resolved {
		if _, err := db.SQL().Exec(`DELETE FROM unpriced_models WHERE model = ?`, m); err != nil {
			return out, fmt.Errorf("xoá model đã có giá %q: %w", m, err)
		}
	}
	return out, nil
}

// SetAlias khai một tên gọi khác trỏ về model đã có giá.
//
// Luôn ghi xuất xứ 'admin', kể cả khi đang đè lên một hàng tự map hay một bia
// mộ. Người vận hành chạm vào một hàng là nâng nó thành quyết định của người,
// và từ đó lượt quét không được đụng vào nữa.
func SetAlias(db *store.DB, alias, target, note string) error {
	a, t := Canonical(alias), Canonical(target)
	if a == "" || t == "" {
		return fmt.Errorf("tên gọi khác và tên đích đều không được rỗng")
	}
	if a == t {
		return fmt.Errorf("tên gọi khác không được trỏ về chính nó")
	}
	_, err := db.SQL().Exec(`
		INSERT INTO pricing_alias (alias, target, note, origin, auto_reason, updated_at)
		VALUES (?,?,?,?,'',?)
		ON CONFLICT(alias) DO UPDATE
		   SET target      = excluded.target,
		       note        = excluded.note,
		       origin      = excluded.origin,
		       auto_reason = '',
		       updated_at  = excluded.updated_at`,
		a, t, note, AliasAdmin, store.Now())
	if err != nil {
		return fmt.Errorf("đặt tên gọi khác %q: %w", a, err)
	}
	return nil
}

// freeServed đếm phần đã phục vụ không công của một model.
//
// Nhận ra bằng XUẤT XỨ trong ảnh chụp đơn giá chứ không bằng cost_micro = 0:
// một lượt gọi hỏng cũng chốt 0 đồng, và một model admin cố ý đặt giá 0 cũng
// vậy. Chỉ xuất xứ nói được nguyên nhân.
//
// Lỗi đọc trả về hai số 0 chứ không nổi lên: đây là một con số phụ trên màn
// hình, nó không đáng làm cả danh sách hỏng.
func freeServed(db *store.DB, model string) (requests, tokens int64) {
	var r, t sql.NullInt64
	if err := db.SQL().QueryRow(`
		SELECT count(*), COALESCE(sum(total_tokens), 0)
		  FROM settlements
		 WHERE model = ? AND rate_json LIKE ?`,
		model, "%\"origin\":\""+OriginUnpricedFree+"\"%").Scan(&r, &t); err != nil {
		return 0, 0
	}
	return r.Int64, t.Int64
}
