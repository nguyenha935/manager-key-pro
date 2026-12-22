package request

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Ghi chú hằng của dòng chốt, để đếm được số lần mỗi nhánh đã bắn.
const (
	// NoteComboNoHost: combo đã phục vụ mà chưa có bản ghi nào ghép chắc chắn,
	// nên chưa biết đích nào đã phục vụ.
	NoteComboNoHost = "chưa có bản ghi của máy chủ nên chưa biết đích nào đã phục vụ combo; tính theo đích dùng để giữ chỗ"
	// NoteRealUnpriced mở đầu ghi chú khi model đã phục vụ chưa có giá.
	NoteRealUnpriced = "model đã phục vụ chưa có giá; tính theo đơn giá lúc nhận"
	// NoteHostInput mở đầu ghi chú khi tổng chiều vào lấy theo bản ghi máy chủ.
	NoteHostInput = "khung phản hồi khai tổng vào thấp hơn bản ghi của máy chủ; đã lấy tổng của bản ghi"
)

// originComboPrefix đứng đầu xuất xứ của đơn giá giữ chỗ dựng từ một đích
// combo, theo sau là tên đích.
const originComboPrefix = "combo:"

// attemptModel là tên model của một lượt gọi theo cách hệ này gọi và niêm yết
// giá: tên PHÍA MÁY CHỦ (Alias), không phải tên gửi nhà cung cấp (Model).
//
// Tra giá theo tên gửi nhà cung cấp là tra sai giá. Đo ngày 2026-09-25 trên
// bảng giá đang chạy: "jev-deepseek-v4.1-flash" giải qua tên gọi tự động ra
// jev-1.13.0 với 42.000 vào và 0 ra, "zai-org/glm-5.3-flash" đắt gấp ba
// "glm-5.3-flash", còn "hy4" không có giá trong khi "hy4-preview" có. Alias là
// tên người vận hành khai trong cấu hình máy chủ, là tên /v1/models trả ra, và
// với combo là tên đích đã phục vụ; bảng giá đặt theo đúng tên ấy. Bản ghi
// không có Alias thì lùi về Model.
func attemptModel(in UsagePayload) string {
	if alias := strings.TrimSpace(in.Alias); alias != "" {
		return alias
	}
	return strings.TrimSpace(in.Model)
}

// servedLink là lượt gọi thành công đã ghép CHẮC CHẮN về một request.
type servedLink struct {
	In UsagePayload
	// Key là attempt_key của lượt ấy.
	Key string
	// Unique nói request có đúng MỘT lượt thành công như vậy. Có từ hai thì
	// không biết lượt nào đã trả chữ, nên lời khai token của bản ghi không
	// được đem phân xử.
	Unique bool
}

// ServedOrder xếp các lượt gọi THÀNH CÔNG của một request để lượt đứng đầu là
// lượt đã phục vụ: lượt ghép theo mã request gốc trước, trong đó lượt mở sau
// cùng trước.
//
// Đây là quy tắc DUY NHẤT. Đường chốt tiền (ServedAttemptID) và màn hình log
// cùng đọc nó, nên hai bên không thể chỉ vào hai lượt gọi khác nhau của cùng
// một request.
const ServedOrder = `ORDER BY (match_method = '` + matchTraceID + `') DESC, requested_at DESC, id DESC`

// ServedAttemptID trả lượt gọi thành công mới nhất ghép về request theo mã
// request gốc, và unique nói request có đúng một lượt như vậy.
//
// Lượt ghép bằng các đường đoán KHÔNG được dùng: đo ngày 2026-09-25, chúng đã
// ghép chéo giữa request song song, và tên model hay tổng token của request bên
// cạnh không được phép đi vào dòng chốt của request này.
func ServedAttemptID(db *store.DB, requestID string) (id int64, unique, ok bool, err error) {
	rows, err := db.SQL().Query(`
		SELECT id, match_method FROM attempts
		 WHERE request_id = ? AND failed = 0 `+ServedOrder+` LIMIT 2`, requestID)
	if err != nil {
		return 0, false, false, err
	}
	defer rows.Close()
	var (
		ids     []int64
		methods []string
	)
	for rows.Next() {
		var (
			x      int64
			method string
		)
		if errScan := rows.Scan(&x, &method); errScan != nil {
			return 0, false, false, errScan
		}
		ids = append(ids, x)
		methods = append(methods, method)
	}
	if errRows := rows.Err(); errRows != nil {
		return 0, false, false, errRows
	}
	if len(ids) == 0 || methods[0] != matchTraceID {
		return 0, false, false, nil
	}
	return ids[0], len(ids) == 1 || methods[1] != matchTraceID, true, nil
}

// servedAttempt đọc lượt gọi đã phục vụ, xem ServedAttemptID.
func (e *Engine) servedAttempt(requestID string) (servedLink, bool) {
	id, unique, ok, err := ServedAttemptID(e.DB, requestID)
	if err != nil {
		logf("tìm lượt gọi đã phục vụ %s: %v", requestID, err)
		return servedLink{}, false
	}
	if !ok {
		return servedLink{}, false
	}
	in, key, errLoad := e.loadAttempt(id)
	if errLoad != nil {
		logf("đọc lượt gọi đã phục vụ %d của %s: %v", id, requestID, errLoad)
		return servedLink{}, false
	}
	return servedLink{In: in, Key: key, Unique: unique}, true
}

// realModel chọn tên model của dòng chốt và đơn giá đi cùng nó, kèm một ghi
// chú khi phải lùi.
//
// Tên là tên phía máy chủ của lượt gọi đã phục vụ, không phải tên người gọi
// gửi. Hai tên khác nhau khi người gọi dùng combo của model-router (gọi
// "bao-an", phục vụ "gpt-6-astra") hoặc tên nguỵ trang. Ca combo là ca làm
// tiền sai: combo không có giá nên cả lượt từng miễn phí.
//
// Không có lượt ghép chắc chắn thì giữ tên và đơn giá lúc nhận, như trước. Model
// đã phục vụ chưa có giá thì hiện tên thật nhưng tính theo đơn giá lúc nhận,
// và ghi vào danh sách chưa có giá: tính 0 đồng cho một lượt đã phục vụ vì bảng
// giá thiếu một hàng là đúng điều gói giá cấm.
func (e *Engine) realModel(f *flow, att servedLink, ok bool) (string, pricing.Resolved, string) {
	if !ok {
		if f.ComboTarget != "" {
			return f.ModelResolved, f.Price, NoteComboNoHost
		}
		return f.ModelResolved, f.Price, ""
	}
	name := attemptModel(att.In)
	if name == "" || name == f.ModelResolved {
		return f.ModelResolved, f.Price, ""
	}
	resolved, err := pricing.Resolve(e.DB, name)
	if err == nil {
		return name, resolved, ""
	}
	if errors.Is(err, pricing.ErrUnpriced) {
		if errNote := pricing.NoteUnpriced(e.DB, name); errNote != nil {
			logf("ghi model chưa có giá: %v", errNote)
		}
		pricing.RequestSync(e.DB, "model "+name+" chưa có giá")
	} else {
		logf("giải giá model đã phục vụ %s: %v", name, err)
	}
	return name, f.Price, NoteRealUnpriced + " (" + name + ")"
}

// adoptHostInput lấy TỔNG chiều vào của bản ghi máy chủ khi khung phản hồi khai
// thấp hơn, và dồn phần chênh vào token vào không đệm.
//
// Ca đo được: một nhà cung cấp gửi hai khung usage, khung đầu khai
// prompt_tokens chỉ gồm phần đọc và ghi đệm, khung sau mới có phần vào tươi.
// Máy chủ dịch khung đầu sang định dạng trình khách, còn bản ghi của nó cộng đủ.
// Đo ngày 2026-09-25 trên 437 dòng chốt từ lúc sửa quy ước: chiều ra khớp bản
// ghi 437 trên 437, chiều vào 431 trên 437; cả 6 dòng lệch đều thiếu đúng phần
// vào tươi.
//
// Chỉ khi CẢ HAI phía là lời khai qua được kiểm chéo (nguồn upstream), và chỉ
// theo chiều thêm: bản ghi khai thấp hơn khung thì khung giữ nguyên. Người gọi
// phải bảo đảm lượt gọi ghép chắc chắn và là lượt thành công duy nhất.
func adoptHostInput(frame, host tokens.Result) tokens.Result {
	if !frame.RealOutput || frame.Source != tokens.SourceUpstream || host.Source != tokens.SourceUpstream {
		return frame
	}
	frameIn := frame.Shape.UncachedInput + frame.Shape.CacheRead + frame.Shape.CacheWrite
	hostIn := host.Shape.UncachedInput + host.Shape.CacheRead + host.Shape.CacheWrite
	if hostIn <= frameIn {
		return frame
	}
	diff := hostIn - frameIn
	frame.Shape.UncachedInput += diff
	frame.Shape.Total += diff
	frame.Note = joinNote(frame.Note, fmt.Sprintf("%s (%d so với %d)", NoteHostInput, hostIn, frameIn))
	return frame
}

// comboPrice giải đơn giá GIỮ CHỖ cho một combo: đích có phần giữ chỗ lớn nhất,
// hoà thì đích khai trước.
//
// Combo không có giá của riêng nó, và cổng nhận từng coi nó như mọi tên chưa
// có giá: phục vụ miễn phí, không giữ chỗ. Lúc nhận chưa biết đích nào sẽ phục
// vụ, vì model-router chuyển đích khi đích trước hỏng hoặc đang nghỉ, nên giữ
// theo đích lớn nhất là chiều không bao giờ giữ thiếu. Hoà thì đích khai trước
// thắng: đó là đích model-router thử đầu tiên. Tiền thật tính theo đích đã
// phục vụ, lúc chốt.
func (e *Engine) comboPrice(model string) (pricing.Resolved, string, bool) {
	if e.Combos == nil {
		return pricing.Resolved{}, "", false
	}
	var (
		best   pricing.Resolved
		target string
		found  bool
	)
	targets := e.Combos.Targets(model)
	if base, _, ok := tokens.SplitLevel(model); ok && len(targets) == 0 {
		targets = e.Combos.Targets(base)
	}
	for _, t := range targets {
		resolved, err := pricing.Resolve(e.DB, t)
		if err != nil {
			continue
		}
		if !found || pricing.HoldAmount(resolved.Rate) > pricing.HoldAmount(best.Rate) {
			best, target, found = resolved, t, true
		}
	}
	if !found {
		return pricing.Resolved{}, "", false
	}
	best.Model = model
	best.Origin = originComboPrefix + target
	return best, target, true
}

// joinNote nối hai ghi chú bằng dấu chấm phẩy, như mọi ghi chú token khác.
func joinNote(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}
