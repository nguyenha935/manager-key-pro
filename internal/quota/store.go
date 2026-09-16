package quota

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// minRetryMillis là sàn giữa hai lần dò MỘT credential.
//
// Ba mươi giây, đúng con số 9router dùng, và vì cùng một lý do họ ghi rõ: một
// loạt 429 đồng thời không được biến thành một loạt lời gọi API hạn mức. Nhà
// cung cấp đang chặn ta thì việc cuối cùng nên làm là gọi họ dày hơn.
const minRetryMillis = 30_000

// Save ghi một quan sát. Nó ghi cả mốc THỬ, nên một lần dò trót lọt cũng khoá
// cửa ba mươi giây y như một lần dò lỗi.
func Save(db *store.DB, o Observation, now int64) error {
	if db == nil || strings.TrimSpace(o.AuthID) == "" {
		return fmt.Errorf("thiếu cơ sở dữ liệu hoặc định danh credential")
	}
	var pct any
	if o.RemainingPercent != nil {
		pct = *o.RemainingPercent
	}
	_, err := db.SQL().Exec(`
		INSERT INTO credential_quota (
		    auth_id, scope, used, total, remaining_percent, unlimited,
		    dimension, source, reset_at, observed_at, attempted_at,
		    fail_count, fail_note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, '')
		ON CONFLICT (auth_id, scope) DO UPDATE SET
		    used = excluded.used,
		    total = excluded.total,
		    remaining_percent = excluded.remaining_percent,
		    unlimited = excluded.unlimited,
		    dimension = excluded.dimension,
		    source = excluded.source,
		    reset_at = excluded.reset_at,
		    observed_at = excluded.observed_at,
		    attempted_at = excluded.attempted_at,
		    fail_count = 0,
		    fail_note = ''`,
		o.AuthID, o.Scope, o.Used, o.Total, pct, boolInt(o.Unlimited),
		string(o.Dimension), o.Source, o.ResetAt, now, now)
	if err != nil {
		return fmt.Errorf("ghi hạn mức credential: %w", err)
	}
	return nil
}

// MarkAttempt ghi một lần dò THẤT BẠI: mốc thử tiến lên, con số cũ giữ nguyên.
//
// Giữ con số cũ là có chủ ý. Một lần gọi lỗi không nói gì về hạn mức, nên xoá
// con số đọc được lần trước là tự làm mù mình; hạn dùng của nó đã có ResetAt lo.
func MarkAttempt(db *store.DB, authID, scope string, now int64, note string) error {
	if db == nil || strings.TrimSpace(authID) == "" {
		return fmt.Errorf("thiếu cơ sở dữ liệu hoặc định danh credential")
	}
	if len(note) > 200 {
		note = note[:200]
	}
	_, err := db.SQL().Exec(`
		INSERT INTO credential_quota (auth_id, scope, attempted_at, fail_count, fail_note)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT (auth_id, scope) DO UPDATE SET
		    attempted_at = excluded.attempted_at,
		    fail_count = credential_quota.fail_count + 1,
		    fail_note = excluded.fail_note`,
		authID, scope, now, note)
	if err != nil {
		return fmt.Errorf("ghi lần dò hạn mức thất bại: %w", err)
	}
	return nil
}

// Row là một hàng credential_quota đã đọc ra.
type Row struct {
	Observation
	AttemptedAt int64
	FailCount   int64
	FailNote    string
}

// Load đọc mọi bể hạn mức của một credential.
func Load(db *store.DB, authID string) ([]Row, error) {
	if db == nil {
		return nil, fmt.Errorf("thiếu cơ sở dữ liệu")
	}
	rows, errQuery := db.SQL().Query(`
		SELECT scope, used, total, remaining_percent, unlimited, dimension,
		       source, reset_at, observed_at, attempted_at, fail_count, fail_note
		  FROM credential_quota WHERE auth_id = ? ORDER BY scope`, authID)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc hạn mức credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	return scanRows(rows, authID)
}

// LoadAll đọc hạn mức của mọi credential, cho màn hình và cho verify-prod.
func LoadAll(db *store.DB) ([]Row, error) {
	if db == nil {
		return nil, fmt.Errorf("thiếu cơ sở dữ liệu")
	}
	rows, errQuery := db.SQL().Query(`
		SELECT auth_id, scope, used, total, remaining_percent, unlimited, dimension,
		       source, reset_at, observed_at, attempted_at, fail_count, fail_note
		  FROM credential_quota ORDER BY auth_id, scope`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc hạn mức mọi credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	return scanRows(rows, "")
}

// DueForProbe nói đã tới lúc dò lại credential này chưa.
//
// Ba cửa, theo đúng thứ tự:
//
//  1. Sàn ba mươi giây tính từ lần THỬ gần nhất, kể cả lần thử lỗi.
//  2. Chưa có con số nào thì dò.
//  3. Có con số rồi thì chỉ dò lại khi bản chụp đã hết hạn, tức đã qua mốc
//     làm mới của nhà cung cấp. Giữa kỳ thì phép đếm tại chỗ lo.
func DueForProbe(r Row, now int64) bool {
	return dueForProbe(r, now, false)
}

// DueForProbeNow là cửa của người vận hành bấm nút dò.
//
// Nó bỏ qua phần giãn theo số lần thất bại và bỏ qua phép hỏi "bản chụp còn
// tươi không": người bấm nút đang muốn một con số MỚI, thường là vừa sau khi
// họ sửa xong credential. Chỉ sàn ba mươi giây còn áp, để một người bấm liên
// tục không biến thành một loạt lời gọi vào nhà cung cấp.
func DueForProbeNow(r Row, now int64) bool {
	return dueForProbe(r, now, true)
}

func dueForProbe(r Row, now int64, tay bool) bool {
	sàn := sànThửLại(r.FailCount)
	if tay {
		sàn = minRetryMillis
	}
	if r.AttemptedAt > 0 && now-r.AttemptedAt < sàn {
		return false
	}
	if tay || r.ObservedAt <= 0 {
		return true
	}
	return r.Observation.Stale(now)
}

// sànThửLại giãn khoảng nghỉ theo số lần thất bại liên tiếp.
//
// VÌ SAO CẦN. Sàn ba mươi giây một mình đủ để chặn một người bấm làm mới liên
// tục, nhưng KHÔNG đủ cho một credential thất bại mãi: vòng dò định kỳ năm
// phút một lượt sẽ gọi lại nó mọi lượt, tức mười hai lần một giờ, cho một
// đường chắc chắn không trả về gì. Đo trên máy thật: sáu credential codex đang
// mang trạng thái error nằm đúng trong hình ấy.
//
// Đây cũng là chính cái luật em đã ghi vào gói này khi chép cách làm của
// 9router: một lần dò lỗi không được khuếch đại thành một loạt lời gọi vào nhà
// cung cấp đang trả 429. Ghi mọi lần thử vào BẢNG là nửa đầu của luật ấy;
// giãn khoảng nghỉ theo số lần thất bại là nửa còn lại.
//
// Gấp đôi mỗi lần, số mũ chặn ở tám: ba lần lỗi là bốn phút, năm lần là mười
// sáu phút, tám lần trở lên là hai giờ mười phút và không dài hơn nữa. Chính
// cái chặn ấy là cái trần: một credential hỏng hẳn vẫn được thử khoảng mười một
// lần mỗi ngày, đủ để một credential vừa được sửa tự sống lại mà không cần ai
// bấm gì.
//
// Một lần THÀNH CÔNG đặt fail_count về 0, nên một credential vừa qua cơn hỏng
// tạm thời trở lại nhịp bình thường ngay, và nút dò tay không bao giờ bị cái
// sàn này khoá.
func sànThửLại(failCount int64) int64 {
	if failCount <= 0 {
		return minRetryMillis
	}
	if failCount > 8 {
		failCount = 8
	}
	return int64(minRetryMillis) << uint(failCount)
}

func scanRows(rows *sql.Rows, fixedAuthID string) ([]Row, error) {
	out := make([]Row, 0, 8)
	for rows.Next() {
		var (
			r    Row
			pct  sql.NullFloat64
			unl  int64
			dim  string
			auth = fixedAuthID
		)
		var scanErr error
		if fixedAuthID == "" {
			scanErr = rows.Scan(&auth, &r.Scope, &r.Used, &r.Total, &pct, &unl, &dim,
				&r.Source, &r.ResetAt, &r.ObservedAt, &r.AttemptedAt, &r.FailCount, &r.FailNote)
		} else {
			scanErr = rows.Scan(&r.Scope, &r.Used, &r.Total, &pct, &unl, &dim,
				&r.Source, &r.ResetAt, &r.ObservedAt, &r.AttemptedAt, &r.FailCount, &r.FailNote)
		}
		if scanErr != nil {
			return nil, fmt.Errorf("đọc hàng hạn mức: %w", scanErr)
		}
		r.AuthID = auth
		r.Dimension = Dimension(dim)
		r.Unlimited = unl != 0
		// NULL giữ nguyên là nil: đó là "nhà cung cấp không khai", và nó phải
		// đi qua mọi tầng mà không bị một số 0 nào thay chỗ.
		if pct.Valid {
			v := pct.Float64
			r.RemainingPercent = &v
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt hàng hạn mức: %w", err)
	}
	return out, nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
