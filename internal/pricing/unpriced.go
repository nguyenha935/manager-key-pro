package pricing

import (
	"errors"
	"fmt"
	"sort"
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
	// Served nói model này có nằm trong danh mục máy chủ đang phục vụ không.
	//
	// Served kèm Hits = 0 là trường hợp đáng chú ý nhất: danh mục có nó, giá
	// thì chưa, và chưa ai gọi nên không lời cảnh báo nào từng phát ra. Đó đúng
	// là hàng người vận hành cần thấy TRƯỚC khi có người gọi.
	Served bool `json:"served"`
	// FreeRequests và FreeTokens là phần ĐÃ phục vụ không công, đọc từ ảnh chụp
	// đơn giá của các dòng đã chốt.
	//
	// Hits chỉ đếm số lần cổng vào gặp cái tên này; hai con số dưới mới nói
	// được cái giá của việc chưa đặt giá, và đó là con số làm người vận hành
	// hành động.
	FreeRequests int64 `json:"free_requests"`
	FreeTokens   int64 `json:"free_tokens"`
}

// Unpriced liệt kê mọi model chưa có giá, không chỉ những model đã bị hỏi tới.
//
// Bản trước đọc mỗi bảng unpriced_models, mà bảng đó chỉ có hàng khi cổng vào
// gặp một cái tên. Hệ quả: một model máy chủ đang phục vụ nhưng chưa ai gọi thì
// KHÔNG BAO GIỜ hiện, và người vận hành chỉ biết nó thiếu giá sau khi đã phục
// vụ nó không công. Danh mục máy chủ được hợp vào đây để câu trả lời là "những
// model nào đang thiếu giá", chứ không phải "những model nào đã kịp thiếu giá".
//
// Phép hợp dùng lại unresolvedModels: nó đã hợp hai nguồn, đã chuẩn hoá tên và
// đã lọc bằng phép giải hiện tại. Hai nơi cùng trả lời một câu hỏi thì phải
// dùng chung một hàm, nếu không màn hình và lượt tự map sẽ nói khác nhau.
//
// Hàng đã có giá được xoá luôn tại đây, nên bảng tự co lại: người vận hành vừa
// đặt giá hoặc vừa khai một tên gọi khác thì hàng đó biến ngay.
func Unpriced(db *store.DB) ([]UnpricedRow, error) {
	noted, errNoted := notedUnpriced(db)
	if errNoted != nil {
		return nil, errNoted
	}
	served, errServed := servedSeenAt(db)
	if errServed != nil {
		return nil, errServed
	}
	wanted, errWanted := unresolvedModels(db)
	if errWanted != nil {
		return nil, errWanted
	}
	free := freeServed(db, wanted)

	out := make([]UnpricedRow, 0, len(wanted))
	for _, model := range wanted {
		row, hit := noted[model]
		if !hit {
			// Chưa ai gọi, nên chưa có hàng nào ghi lại các tên đã tra. Dựng
			// đúng danh sách mà phép giải sẽ thử, vì câu hỏi tiếp theo của
			// người vận hành luôn là "nó đã tìm dưới những tên nào".
			row = UnpricedRow{Model: model, LookupNames: strings.Join(Candidates(model), ",")}
		}
		if seenAt, inCatalog := served[model]; inCatalog {
			row.Served = true
			if row.FirstSeen == 0 {
				row.FirstSeen = seenAt
			}
			if row.LastSeen == 0 {
				row.LastSeen = seenAt
			}
		}
		row.FreeRequests, row.FreeTokens = free[model].requests, free[model].tokens
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastSeen != out[j].LastSeen {
			return out[i].LastSeen > out[j].LastSeen
		}
		return out[i].Model < out[j].Model
	})

	// Hàng nào còn trong bảng mà không còn trong danh sách chưa giải được thì
	// nay đã có giá. Xoá theo thứ tự tên để hai lần chạy cùng một cơ sở dữ liệu
	// báo cùng một lỗi nếu có lỗi.
	stale := make([]string, 0, 4)
	for model := range noted {
		if !containsModel(wanted, model) {
			stale = append(stale, model)
		}
	}
	sort.Strings(stale)
	for _, model := range stale {
		if _, errDel := db.SQL().Exec(`DELETE FROM unpriced_models WHERE model = ?`, model); errDel != nil {
			return out, fmt.Errorf("xoá model đã có giá %q: %w", model, errDel)
		}
	}
	return out, nil
}

// notedUnpriced đọc các hàng đã ghi nhận, theo tên đã chuẩn hoá.
func notedUnpriced(db *store.DB) (map[string]UnpricedRow, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT model, lookup_names, first_seen, last_seen, hits
		  FROM unpriced_models`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc model chưa có giá: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]UnpricedRow, 16)
	for rows.Next() {
		var r UnpricedRow
		if errScan := rows.Scan(&r.Model, &r.LookupNames, &r.FirstSeen, &r.LastSeen, &r.Hits); errScan != nil {
			return nil, fmt.Errorf("đọc hàng model chưa có giá: %w", errScan)
		}
		if name := Canonical(r.Model); name != "" {
			r.Model = name
			out[name] = r
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt model chưa có giá: %w", errRows)
	}
	return out, nil
}

// servedSeenAt là danh mục máy chủ đang phục vụ, theo tên đã chuẩn hoá.
func servedSeenAt(db *store.DB) (map[string]int64, error) {
	rows, errQuery := db.SQL().Query(`SELECT model, seen_at FROM host_models`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh mục máy chủ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]int64, 32)
	for rows.Next() {
		var (
			model  string
			seenAt int64
		)
		if errScan := rows.Scan(&model, &seenAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng danh mục máy chủ: %w", errScan)
		}
		if name := Canonical(model); name != "" {
			out[name] = seenAt
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh mục máy chủ: %w", errRows)
	}
	_ = rows.Close()
	if own, errOwn := store.OwnServedModels(db); errOwn == nil {
		for _, om := range own {
			if name := Canonical(om.Model); name != "" {
				if old, ok := out[name]; !ok || om.SeenAt > old {
					out[name] = om.SeenAt
				}
			}
		}
	}
	return out, nil
}

// containsModel tra một tên trong danh sách đã sắp của unresolvedModels.
func containsModel(sorted []string, model string) bool {
	i := sort.SearchStrings(sorted, model)
	return i < len(sorted) && sorted[i] == model
}

// SetAlias khai một tên gọi khác trỏ về model đã có giá.
//
// Luôn ghi xuất xứ 'admin', kể cả khi đang đè lên một hàng tự map hay một bia
// mộ. Người vận hành chạm vào một hàng là nâng nó thành quyết định của người,
// và từ đó lượt quét không được đụng vào nữa.
func SetAlias(db *store.DB, alias, target, note string) error {
	a, t := Canonical(alias), Canonical(target)
	if a == "" || t == "" {
		return fmt.Errorf("%w: tên gọi khác và tên đích đều không được rỗng", ErrInvalidValue)
	}
	if a == t {
		return fmt.Errorf("%w: tên gọi khác không được trỏ về chính nó", ErrInvalidValue)
	}
	// Đích phải giải được giá. Phép tra không lùi về tên gốc khi đích hỏng, nên
	// một tên gọi khác trỏ vào model chưa có giá làm model ấy phục vụ miễn phí,
	// trong khi màn hình vẫn báo đã lưu.
	if _, errGiá := Resolve(db, t); errGiá != nil {
		if errors.Is(errGiá, ErrUnpriced) {
			return fmt.Errorf("%w: model đích %s chưa có giá, trỏ về đó là phục vụ %s miễn phí", ErrInvalidValue, t, a)
		}
		return fmt.Errorf("giải giá model đích %q: %w", t, errGiá)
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

// freeCount là phần đã phục vụ không công của một model.
type freeCount struct{ requests, tokens int64 }

// freeServed đếm phần đã phục vụ không công, theo model.
//
// Nhận ra bằng XUẤT XỨ trong ảnh chụp đơn giá chứ không bằng cost_micro = 0:
// một lượt gọi hỏng cũng chốt 0 đồng, và một model admin cố ý đặt giá 0 cũng
// vậy. Chỉ xuất xứ nói được nguyên nhân.
//
// MỘT câu cho cả danh sách chứ không một câu cho mỗi model: settlements không
// có chỉ mục theo model nên mỗi câu là một lượt quét cả bảng. Đo 2026-12-18
// trên bản sao 318.323 hàng: ~0,09 giây mỗi lượt, cộng lại ~1,9 giây cho mỗi
// lần mở trang Bảng giá. Lọc model trước LIKE: gộp mà không lọc thì LIKE chạy
// trên rate_json của mọi hàng, đo được ~0,9 giây.
//
// Lỗi đọc trả về bảng rỗng chứ không nổi lên: đây là một con số phụ trên màn
// hình, nó không đáng làm cả danh sách hỏng.
func freeServed(db *store.DB, models []string) map[string]freeCount {
	out := make(map[string]freeCount, len(models))
	if len(models) == 0 {
		return out
	}
	args := make([]any, 0, len(models))
	for _, m := range models {
		args = append(args, m)
	}
	in := `model IN (?` + strings.Repeat(",?", len(models)-1) + `)`
	rows, errQuery := db.SQL().Query(`
		SELECT model, SUM(n), SUM(t) FROM (
			SELECT model, 1 AS n, total_tokens AS t FROM settlements WHERE `+in+` AND rate_json LIKE ?
			UNION ALL
			SELECT model, free_lines, free_tokens FROM purged_settlement_totals WHERE `+in+` AND free_lines > 0)
		 GROUP BY model`,
		append(append(args, "%\"origin\":\""+OriginUnpricedFree+"\"%"), args...)...)
	if errQuery != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			model string
			c     freeCount
		)
		if rows.Scan(&model, &c.requests, &c.tokens) == nil {
			out[model] = c
		}
	}
	return out
}
